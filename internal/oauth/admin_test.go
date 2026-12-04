package oauth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hctty27/douyin-mcp/internal/store"
)

func TestClientPermissionsAndRevocation(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, "https://mcp.example.com", strings.Repeat("owner-secret-", 3))
	now := time.Now().UTC()
	c := client{ID: "client-id-for-revocation-test", Name: "Gemini", AuthMethod: "none", CreatedAt: now}
	if err := putJSON(db, "oauth_clients", c.ID, c); err != nil {
		t.Fatal(err)
	}
	access, refresh := "test-access-token", "test-refresh-token"
	tr := tokenRecord{ClientID: c.ID, UserID: "owner", Scopes: []string{"mcp"}, ExpiresAt: now.Add(time.Hour)}
	if err := putJSON(db, "access_tokens", hashToken(access), tr); err != nil {
		t.Fatal(err)
	}
	if err := putJSON(db, "refresh_tokens", hashToken(refresh), tr); err != nil {
		t.Fatal(err)
	}
	info, err := s.ClientForAccessToken(access)
	if err != nil || !info.LegacyAll {
		t.Fatalf("existing client must retain legacy access: %+v %v", info, err)
	}
	if err := s.SetClientPermissions(c.ID, []string{"read", "avatar"}); err != nil {
		t.Fatal(err)
	}
	info, err = s.ClientForAccessToken(access)
	if err != nil || info.LegacyAll || len(info.Permissions) != 2 {
		t.Fatalf("permissions not updated: %+v %v", info, err)
	}
	if err := s.SetClientPermissions(c.ID, []string{"write"}); err == nil {
		t.Fatal("read permission must be mandatory")
	}
	if err := s.RevokeClient(c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClientForAccessToken(access); err == nil {
		t.Fatal("revoked access token accepted")
	}
	if _, err = s.VerifyBearerToken(context.Background(), access, httptest.NewRequest(http.MethodPost, "/mcp", nil)); err == nil {
		t.Fatal("revoked bearer accepted")
	}
	if _, err = db.Get("refresh_tokens", []byte(hashToken(refresh))); err == nil {
		t.Fatal("refresh token survived revocation")
	}
	if _, err = db.Get("access_tokens", []byte(hashToken(access))); err == nil {
		t.Fatal("access token survived revocation")
	}
	clients, err := s.ListClients()
	if err != nil || len(clients) != 1 || !clients[0].Revoked || clients[0].Active {
		t.Fatalf("revoked client state incorrect: %+v %v", clients, err)
	}
}

func TestNewOAuthClientsDefaultToReadOnly(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, "https://mcp.example.com", strings.Repeat("owner-secret-", 3))
	mux := http.NewServeMux()
	s.Register(mux)
	body := "{\"client_name\":\"New AI client\",\"redirect_uris\":[\"https://oauth-redirect.googleusercontent.com/r/test\"],\"token_endpoint_auth_method\":\"none\"}"
	req := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("registration failed: %d %s", w.Code, w.Body.String())
	}
	clients, err := s.ListClients()
	if err != nil || len(clients) != 1 {
		t.Fatalf("list clients: %+v %v", clients, err)
	}
	if clients[0].LegacyAll || len(clients[0].Permissions) != 1 || clients[0].Permissions[0] != "read" {
		t.Fatalf("new client not read-only: %+v", clients[0])
	}
}
