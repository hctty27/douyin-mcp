package mcpserver

import (
	"github.com/hctty27/douyin-mcp/internal/testui"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/hctty27/douyin-mcp/internal/oauth"
)

func TestPortalOwnerCanManageAccountPolicyConnectionsAndTokens(t *testing.T) {
	app, _ := newAvatarTest(t)
	authServer, clientID, access := issueAuditTestToken(t, app)
	mux := http.NewServeMux()
	app.RegisterPortal(mux, authServer)
	post := func(path string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		r.Header.Set("Origin", app.BaseURL)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	login := post("/admin/login", url.Values{"password": {app.OwnerPassword}}, nil)
	if login.Code != http.StatusSeeOther {
		t.Fatalf("owner login failed: %d %s", login.Code, login.Body.String())
	}
	var session *http.Cookie
	for _, c := range login.Result().Cookies() {
		if c.Name == adminCookie {
			session = c
		}
	}
	if session == nil || !session.Secure || !session.HttpOnly {
		t.Fatal("secure owner session cookie missing")
	}

	if w := post("/admin/account/permissions", url.Values{"permission": {"read", "avatar"}}, nil); w.Code != http.StatusUnauthorized {
		t.Fatal("anonymous account permission update accepted")
	}
	if w := post("/admin/account/permissions", url.Values{"permission": {"read", "avatar"}}, session); w.Code != http.StatusSeeOther {
		t.Fatalf("account permission update failed: %d %s", w.Code, w.Body.String())
	}
	policy, err := authServer.GetAccountPolicy(oauth.DefaultAccountID)
	if err != nil || !hasPermission(policy.Permissions, "avatar") || hasPermission(policy.Permissions, "write") {
		t.Fatalf("account policy incorrect: %+v %v", policy, err)
	}
	info, err := authServer.ClientForAccessToken(access)
	if err != nil || info.AccountID != oauth.DefaultAccountID {
		t.Fatalf("OAuth connection lost account binding: %+v %v", info, err)
	}

	created := post("/admin/tokens/create", url.Values{"name": {"QwenWork"}, "days": {"30"}}, session)
	if created.Code != http.StatusOK {
		t.Fatalf("static token creation failed: %d %s", created.Code, created.Body.String())
	}
	match := regexp.MustCompile("<code class=\\\"token-value\\\">([^<]+)</code>").FindStringSubmatch(created.Body.String())
	if len(match) != 2 {
		if value := testui.Field(created.Body.String(), "NewToken"); value != "" {
			match = []string{"", value}
		}
	}
	if len(match) != 2 {
		t.Fatal("new bearer token was not displayed once in the owner console")
	}
	token := match[1]
	patInfo, err := authServer.ClientForAccessToken(token)
	if err != nil || patInfo.Name != "QwenWork" || patInfo.AuthType != "bearer" {
		t.Fatalf("created bearer token not valid: %+v %v", patInfo, err)
	}
	tokens, err := authServer.ListAPITokens()
	if err != nil || len(tokens) != 1 || tokens[0].Name != "QwenWork" {
		t.Fatalf("token metadata list incorrect: %+v %v", tokens, err)
	}
	if w := post("/admin/tokens/revoke", url.Values{"token_id": {tokens[0].ID}}, session); w.Code != http.StatusBadRequest {
		t.Fatal("token revocation without explicit confirmation accepted")
	}
	if w := post("/admin/tokens/revoke", url.Values{"token_id": {tokens[0].ID}, "confirm": {"yes"}}, session); w.Code != http.StatusSeeOther {
		t.Fatalf("token revocation failed: %d %s", w.Code, w.Body.String())
	}
	if _, err := authServer.ClientForAccessToken(token); err == nil {
		t.Fatal("revoked static token remains valid")
	}

	if w := post("/admin/clients/revoke", url.Values{"client_id": {clientID}}, session); w.Code != http.StatusBadRequest {
		t.Fatal("OAuth revocation without explicit confirmation accepted")
	}
	if w := post("/admin/clients/revoke", url.Values{"client_id": {clientID}, "confirm": {"yes"}}, session); w.Code != http.StatusSeeOther {
		t.Fatalf("OAuth revoke failed: %d %s", w.Code, w.Body.String())
	}
	if _, err := authServer.ClientForAccessToken(access); err == nil {
		t.Fatal("revoked OAuth client token remains valid")
	}

	r := httptest.NewRequest(http.MethodGet, "/admin/audit", nil)
	r.AddCookie(session)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "调用审计") ||
		!strings.Contains(w.Body.String(), "admin.account.permissions.update") ||
		!strings.Contains(w.Body.String(), "admin.account.token.revoke") {
		t.Fatalf("audit page missing account actions: %d %s", w.Code, w.Body.String())
	}
}

func TestPortalRejectsCrossOriginMutation(t *testing.T) {
	app, _ := newAvatarTest(t)
	authServer, _, _ := issueAuditTestToken(t, app)
	mux := http.NewServeMux()
	app.RegisterPortal(mux, authServer)
	r := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader("password="+url.QueryEscape(app.OwnerPassword)))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://evil.example")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin mutation accepted: %d", w.Code)
	}
}
