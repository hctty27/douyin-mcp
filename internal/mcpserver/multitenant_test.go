package mcpserver

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/hctty27/douyin-mcp/internal/accounts"
	"github.com/hctty27/douyin-mcp/internal/oauth"
	"github.com/hctty27/douyin-mcp/internal/store"
)

func TestTenantApprovalAndAtomicPermissionIsolation(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/accounts.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	manager := accounts.New(db, "https://example.com")
	alice, err := manager.Register("alice@example.com", "correct-horse-battery-staple")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := manager.Register("bob@example.com", "another-correct-password")
	if err != nil {
		t.Fatal(err)
	}
	app, _ := newAvatarTest(t)
	app.SetUserContext(alice.ID, manager)
	policy := oauth.New(app.DB, app.BaseURL, "")
	if err := policy.SetAccountPermissions(alice.ID, []string{"read", "write"}); err != nil {
		t.Fatal(err)
	}
	code, err := confirmationCode()
	if err != nil {
		t.Fatal(err)
	}
	p := pendingWrite{Code: code, UserID: alice.ID, Operation: "comment.create", Status: "pending", Summary: "private Alice operation", ExpiresAt: time.Now().Add(time.Minute)}
	if err := savePending(app.DB, code, p); err != nil {
		t.Fatal(err)
	}
	session := func(user accounts.User) *http.Cookie {
		t.Helper()
		rec := httptest.NewRecorder()
		if err := manager.CreateSession(rec, user.ID); err != nil {
			t.Fatal(err)
		}
		return rec.Result().Cookies()[0]
	}
	aliceCookie, bobCookie := session(alice), session(bob)
	h := app.ApprovalHandler()
	approve := func(cookie *http.Cookie, validCSRF bool) int {
		t.Helper()
		path := "/approve/" + code
		probe := httptest.NewRequest("GET", path, nil)
		probe.AddCookie(cookie)
		csrf := "invalid"
		if validCSRF {
			csrf = manager.CSRFToken(probe)
		}
		form := url.Values{"csrf": {csrf}, "decision": {"approve"}}
		req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
		req.AddCookie(cookie)
		req.Header.Set("Origin", app.BaseURL)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if approve(bobCookie, true) == http.StatusOK {
		t.Fatal("foreign user approved operation")
	}
	if approve(aliceCookie, false) == http.StatusOK {
		t.Fatal("invalid CSRF approved operation")
	}
	if _, err := claimPendingForUser(app.DB, code, alice.ID); err == nil {
		t.Fatal("unapproved operation claimed")
	}
	if approve(aliceCookie, true) != http.StatusOK {
		t.Fatal("owner approval failed")
	}
	if _, err := claimPendingForUser(app.DB, code, bob.ID); err == nil {
		t.Fatal("foreign user claimed operation")
	}
	if err := policy.SetAccountPermissions(alice.ID, []string{"read"}); err != nil {
		t.Fatal(err)
	}
	if _, err := claimPendingForUser(app.DB, code, alice.ID); err == nil {
		t.Fatal("revoked permission bypassed at execution")
	}
	if err := policy.SetAccountPermissions(alice.ID, []string{"read", "write"}); err != nil {
		t.Fatal(err)
	}
	if _, err := claimPendingForUser(app.DB, code, alice.ID); err != nil {
		t.Fatalf("approved operation could not be claimed: %v", err)
	}
	if _, err := claimPendingForUser(app.DB, code, alice.ID); err == nil {
		t.Fatal("operation replay accepted")
	}
}
