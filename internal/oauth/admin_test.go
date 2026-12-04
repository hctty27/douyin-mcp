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

func TestAccountPolicyAndOAuthConnectionRevocation(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, "https://mcp.example.com", strings.Repeat("owner-secret-", 3))
	now := time.Now().UTC()
	c := client{ID: "client-id-for-revocation-test", Name: "ChatGPT", AuthMethod: "none", CreatedAt: now}
	if err := putJSON(db, "oauth_clients", c.ID, c); err != nil {
		t.Fatal(err)
	}
	access, refresh := "test-access-token", "test-refresh-token"
	tr := tokenRecord{ClientID: c.ID, UserID: "owner", AccountID: DefaultAccountID, Scopes: []string{"mcp"}, ExpiresAt: now.Add(time.Hour)}
	if err := putJSON(db, "access_tokens", hashToken(access), tr); err != nil {
		t.Fatal(err)
	}
	if err := putJSON(db, "refresh_tokens", hashToken(refresh), tr); err != nil {
		t.Fatal(err)
	}

	info, err := s.ClientForAccessToken(access)
	if err != nil || info.AuthType != "oauth" || info.AccountID != DefaultAccountID {
		t.Fatalf("OAuth connection was not bound to the Douyin account: %+v %v", info, err)
	}
	policy, err := s.GetAccountPolicy(DefaultAccountID)
	if err != nil || len(policy.Permissions) != 1 || policy.Permissions[0] != "read" {
		t.Fatalf("missing account policy must default to read-only: %+v %v", policy, err)
	}
	if err := s.SetAccountPermissions(DefaultAccountID, []string{"read", "avatar"}); err != nil {
		t.Fatal(err)
	}
	policy, err = s.GetAccountPolicy(DefaultAccountID)
	if err != nil || len(policy.Permissions) != 2 || policy.Permissions[1] != "avatar" {
		t.Fatalf("account policy was not saved: %+v %v", policy, err)
	}
	if err := s.SetAccountPermissions(DefaultAccountID, []string{"write"}); err == nil {
		t.Fatal("read permission must be mandatory")
	}

	if err := s.RevokeClient(c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClientForAccessToken(access); err == nil {
		t.Fatal("revoked OAuth token accepted")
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
		t.Fatalf("revoked connection state incorrect: %+v %v", clients, err)
	}
}

func TestStaticBearerTokenUsesAccountPolicyAndCanBeRevoked(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, "https://mcp.example.com", strings.Repeat("owner-secret-", 3))
	token, info, err := s.CreateAPIToken("QwenWork", 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "QwenWork" || !info.Active || info.AccountID != DefaultAccountID {
		t.Fatalf("unexpected token metadata: %+v", info)
	}
	resolved, err := s.ClientForAccessToken(token)
	if err != nil || resolved.AuthType != "bearer" || resolved.Name != "QwenWork" || resolved.AccountID != DefaultAccountID {
		t.Fatalf("static bearer did not resolve to the account: %+v %v", resolved, err)
	}
	if _, err := s.VerifyBearerToken(context.Background(), token, httptest.NewRequest(http.MethodPost, "/mcp", nil)); err != nil {
		t.Fatalf("valid static bearer rejected: %v", err)
	}
	list, err := s.ListAPITokens()
	if err != nil || len(list) != 1 || list[0].ID != info.ID {
		t.Fatalf("token metadata listing failed: %+v %v", list, err)
	}
	if err := s.RevokeAPIToken(info.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.VerifyBearerToken(context.Background(), token, httptest.NewRequest(http.MethodPost, "/mcp", nil)); err == nil {
		t.Fatal("revoked static bearer accepted")
	}
}

func TestNewOAuthClientsDoNotCreatePerClientPermissions(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, "https://mcp.example.com", strings.Repeat("owner-secret-", 3))
	mux := http.NewServeMux()
	s.Register(mux)
	body := "{\"client_name\":\"New AI client\",\"redirect_uris\":[\"https://chatgpt.com/oauth/callback\"],\"token_endpoint_auth_method\":\"none\"}"
	req := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("registration failed: %d %s", w.Code, w.Body.String())
	}
	clients, err := s.ListClients()
	if err != nil || len(clients) != 1 || clients[0].AuthType != "oauth" {
		t.Fatalf("OAuth connection was not registered: %+v %v", clients, err)
	}
	policy, err := s.GetAccountPolicy(DefaultAccountID)
	if err != nil || len(policy.Permissions) != 1 || policy.Permissions[0] != "read" {
		t.Fatalf("new account policy should be read-only: %+v %v", policy, err)
	}
}
