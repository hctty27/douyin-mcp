package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hctty27/douyin-mcp/internal/accounts"
	"github.com/hctty27/douyin-mcp/internal/oauth"
	"github.com/hctty27/douyin-mcp/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type tenantTestTransport struct {
	token string
}

func (b tenantTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	req := r.Clone(r.Context())
	req.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(req)
}

func TestTenantMCPTransportsAndStorageIsolation(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "users.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fake := filepath.Join(dir, "cli")
	script := "#!/bin/sh\nprintf '%s\\n' called >> \"$DOUYIN_OPEN_CLI_AUTH_DIR/calls\"\nprintf '%s\\n' '{\"ok\":true,\"data\":{\"status_code\":0}}'\n"
	if err := os.WriteFile(fake, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := config{PublicBaseURL: "https://example.com", DataDir: filepath.Join(dir, "data"), CLIAuthDir: filepath.Join(dir, "auth"), CLIHome: filepath.Join(dir, "home"), UploadDir: filepath.Join(dir, "uploads"), CLIPath: fake}
	manager := accounts.New(db, cfg.PublicBaseURL)
	alice, err := manager.Register("alice@example.com", "correct-horse-battery-staple")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := manager.Register("bob@example.com", "another-correct-password")
	if err != nil {
		t.Fatal(err)
	}
	registry := newTenantRegistry(cfg, nil, manager)
	defer registry.Close()
	a, err := registry.Get(alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	b, err := registry.Get(bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if a.DB == b.DB || a.CLI.AuthDir == b.CLI.AuthDir || a.CLI.Home == b.CLI.Home {
		t.Fatal("tenant storage or CLI environment is shared")
	}
	ticket, link, err := a.Upload.Create("image")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Upload.Get(ticket.ID); err == nil {
		t.Fatal("foreign upload ticket was accessible")
	}
	if link == "" {
		t.Fatal("upload link missing")
	}
	authServer := oauth.New(db, cfg.PublicBaseURL, "")
	authServer.SetAccountManager(manager)
	tokenA, _, err := authServer.CreateAPITokenForUser(alice.ID, "Alice", time.Hour*24)
	if err != nil {
		t.Fatal(err)
	}
	tokenB, _, err := authServer.CreateAPITokenForUser(bob.ID, "Bob", time.Hour*24)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(tenantMCPHandler(registry, authServer, cfg))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, token := range []string{tokenA, tokenB} {
		httpClient := &http.Client{Transport: tenantTestTransport{token: token}}
		var transport mcp.Transport = &mcp.StreamableClientTransport{Endpoint: server.URL, HTTPClient: httpClient}
		client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
		session, err := client.Connect(ctx, transport, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close()
		if _, err := session.ListTools(ctx, nil); err != nil {
			t.Fatal(err)
		}
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "douyin_user_profile", Arguments: map[string]any{}})
		if err != nil || result == nil || result.IsError {
			t.Fatalf("tenant mock read failed: %v", err)
		}
	}
	for _, authDir := range []string{a.CLI.AuthDir, b.CLI.AuthDir} {
		raw, err := os.ReadFile(filepath.Join(authDir, "calls"))
		if err != nil || string(raw) != "called\n" {
			t.Fatalf("expected one mock read per tenant, got %q: %v", raw, err)
		}
	}
}

func TestOnlyStreamableMCPRoutes(t *testing.T) {
	mux := http.NewServeMux()
	registerMCPRoutes(mux, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		for _, path := range []string{"/sse", "/sse/", "/sse/message", "/messages"} {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(method, path, nil))
			if w.Code != http.StatusNotFound {
				t.Errorf("%s %s: got %d, want 404", method, path, w.Code)
			}
		}
		for _, path := range []string{"/mcp", "/mcp/"} {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(method, path, nil))
			if w.Code != http.StatusNoContent {
				t.Errorf("%s %s: got %d, want 204", method, path, w.Code)
			}
		}
	}
}
