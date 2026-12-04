package accounts

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hctty27/douyin-mcp/internal/store"
)

func TestRegisterAuthenticateAndSessionIsolation(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	manager := New(db, "https://mcp.example.com")

	user, err := manager.Register(" Alice@Example.com ", "correct-horse-battery-staple")
	if err != nil {
		t.Fatal(err)
	}
	if user.Email != "alice@example.com" || user.ID == "" || user.Role != "user" {
		t.Fatalf("unexpected user: %+v", user)
	}
	if _, err := manager.Register("alice@example.com", "another-correct-password"); err != ErrEmailTaken {
		t.Fatalf("duplicate email accepted: %v", err)
	}
	if _, err := manager.Authenticate("alice@example.com", "incorrect-password"); err == nil {
		t.Fatal("incorrect password accepted")
	}
	authenticated, err := manager.Authenticate("ALICE@example.com", "correct-horse-battery-staple")
	if err != nil || authenticated.ID != user.ID {
		t.Fatalf("login failed: user=%+v err=%v", authenticated, err)
	}

	recorder := httptest.NewRecorder()
	if err := manager.CreateSession(recorder, user.ID); err != nil {
		t.Fatal(err)
	}
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected one session cookie, got %d", len(cookies))
	}
	cookie := cookies[0]
	if cookie.Name != UserCookie || !cookie.Secure || !cookie.HttpOnly || cookie.Path != "/" || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unsafe session cookie: %+v", cookie)
	}

	req := httptest.NewRequest(http.MethodGet, "https://mcp.example.com/account", nil)
	req.AddCookie(cookie)
	current, err := manager.CurrentUser(req)
	if err != nil || current.ID != user.ID {
		t.Fatalf("session lookup failed: user=%+v err=%v", current, err)
	}
	csrf := manager.CSRFToken(req)
	if csrf == "" || !manager.ValidateCSRF(req, csrf) || manager.ValidateCSRF(req, "invalid") {
		t.Fatal("CSRF token validation failed")
	}
}

func TestRegistrationValidationAndLogout(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	manager := New(db, "https://mcp.example.com")

	if _, err := manager.Register("not-an-email", "correct-horse-battery-staple"); err != ErrInvalidEmail {
		t.Fatalf("invalid email accepted: %v", err)
	}
	if _, err := manager.Register("a@example.com", "short"); err != ErrInvalidPassword {
		t.Fatalf("short password accepted: %v", err)
	}
	user, err := manager.Register("a@example.com", "correct-horse-battery-staple")
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	if err := manager.CreateSession(recorder, user.ID); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/logout", nil)
	req.AddCookie(recorder.Result().Cookies()[0])
	manager.Logout(httptest.NewRecorder(), req)
	if _, err := manager.CurrentUser(req); err == nil {
		t.Fatal("logout did not invalidate the session")
	}
}
