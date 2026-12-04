package mcpserver

import (
	"encoding/json"
	"github.com/hctty27/douyin-mcp/internal/testui"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hctty27/douyin-mcp/internal/accounts"
	"github.com/hctty27/douyin-mcp/internal/store"
)

func TestApprovalIsBoundToTheOwningEmailSession(t *testing.T) {
	globalDB, err := store.Open(t.TempDir() + "/global.db")
	if err != nil {
		t.Fatal(err)
	}
	defer globalDB.Close()
	userManager := accounts.New(globalDB, "https://mcp.example.com")
	alice, err := userManager.Register("alice@example.com", "correct-horse-battery-staple")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := userManager.Register("bob@example.com", "another-correct-password")
	if err != nil {
		t.Fatal(err)
	}

	aliceDB, err := store.Open(t.TempDir() + "/alice.db")
	if err != nil {
		t.Fatal(err)
	}
	defer aliceDB.Close()
	app := &Server{DB: aliceDB, BaseURL: "https://mcp.example.com", UserID: alice.ID, Accounts: userManager}
	code, err := confirmationCode()
	if err != nil {
		t.Fatal(err)
	}
	pending := pendingWrite{
		Code: code, UserID: alice.ID, Operation: "comment.create",
		Summary: "Comment on Alice's own account", Status: "pending",
		CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().Add(time.Minute),
	}
	raw, err := json.Marshal(pending)
	if err != nil {
		t.Fatal(err)
	}
	if err := aliceDB.Put("pending_writes", []byte(code), raw); err != nil {
		t.Fatal(err)
	}
	handler := app.ApprovalHandler()

	anonymous := httptest.NewRecorder()
	handler.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, "https://mcp.example.com/approve/"+code, nil))
	if anonymous.Code != http.StatusSeeOther || !strings.Contains(anonymous.Header().Get("Location"), "/login?return_to=") {
		t.Fatalf("anonymous approval did not require login: %d %s", anonymous.Code, anonymous.Header().Get("Location"))
	}

	bobSession := httptest.NewRecorder()
	if err := userManager.CreateSession(bobSession, bob.ID); err != nil {
		t.Fatal(err)
	}
	wrongUser := httptest.NewRequest(http.MethodGet, "https://mcp.example.com/approve/"+code, nil)
	wrongUser.AddCookie(bobSession.Result().Cookies()[0])
	wrongUserRec := httptest.NewRecorder()
	handler.ServeHTTP(wrongUserRec, wrongUser)
	if wrongUserRec.Code != http.StatusForbidden {
		t.Fatalf("another user could view approval: %d", wrongUserRec.Code)
	}

	aliceSession := httptest.NewRecorder()
	if err := userManager.CreateSession(aliceSession, alice.ID); err != nil {
		t.Fatal(err)
	}
	aliceCookie := aliceSession.Result().Cookies()[0]
	get := httptest.NewRequest(http.MethodGet, "https://mcp.example.com/approve/"+code, nil)
	get.AddCookie(aliceCookie)
	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, get)
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), alice.Email) || strings.Contains(getRec.Body.String(), "管理密码") {
		t.Fatalf("approval page did not use the user's session: %d %s", getRec.Code, getRec.Body.String())
	}
	csrf := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(getRec.Body.String())
	if len(csrf) != 2 {
		if value := testui.Field(getRec.Body.String(), "CSRF"); value != "" {
			csrf = []string{"", value}
		}
	}
	if len(csrf) != 2 {
		t.Fatal("approval page omitted CSRF token")
	}

	form := url.Values{"csrf": {csrf[1]}, "decision": {"approve"}}
	post := httptest.NewRequest(http.MethodPost, "https://mcp.example.com/approve/"+code, strings.NewReader(form.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.Header.Set("Origin", "https://mcp.example.com")
	post.AddCookie(aliceCookie)
	postRec := httptest.NewRecorder()
	handler.ServeHTTP(postRec, post)
	if postRec.Code != http.StatusOK {
		t.Fatalf("own account approval failed: %d %s", postRec.Code, postRec.Body.String())
	}

	storedRaw, err := aliceDB.Get("pending_writes", []byte(code))
	if err != nil {
		t.Fatal(err)
	}
	var stored pendingWrite
	if err := json.Unmarshal(storedRaw, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Status != "approved" || stored.UserID != alice.ID {
		t.Fatalf("approval state was not stored for the correct user: %+v", stored)
	}
}
