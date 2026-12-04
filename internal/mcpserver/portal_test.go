package mcpserver

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestPortalOwnerCanManageClientAndReviewAudit(t *testing.T) {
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
	if w := post("/admin/clients/permissions", url.Values{"client_id": {clientID}, "permission": {"read", "avatar"}}, nil); w.Code != http.StatusUnauthorized {
		t.Fatal("anonymous permission update accepted")
	}
	if w := post("/admin/clients/permissions", url.Values{"client_id": {clientID}, "permission": {"read", "avatar"}}, session); w.Code != http.StatusSeeOther {
		t.Fatalf("permission update failed: %d %s", w.Code, w.Body.String())
	}
	info, err := authServer.ClientForAccessToken(access)
	if err != nil || !hasPermission(info.Permissions, "avatar") || hasPermission(info.Permissions, "write") {
		t.Fatalf("per-client permissions incorrect: %+v %v", info, err)
	}
	if w := post("/admin/clients/revoke", url.Values{"client_id": {clientID}}, session); w.Code != http.StatusBadRequest {
		t.Fatal("revocation without explicit confirmation accepted")
	}
	if w := post("/admin/clients/revoke", url.Values{"client_id": {clientID}, "confirm": {"yes"}}, session); w.Code != http.StatusSeeOther {
		t.Fatalf("revoke failed: %d %s", w.Code, w.Body.String())
	}
	if _, err := authServer.ClientForAccessToken(access); err == nil {
		t.Fatal("revoked client token remains valid")
	}
	r := httptest.NewRequest(http.MethodGet, "/admin/audit", nil)
	r.AddCookie(session)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "调用审计") || !strings.Contains(w.Body.String(), "admin.client.revoke") {
		t.Fatalf("audit page missing owner actions: %d %s", w.Code, w.Body.String())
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
