package mcpserver

import (
	"encoding/json"
	"github.com/hctty27/douyin-mcp/internal/oauth"
	"github.com/hctty27/douyin-mcp/internal/store"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBrowserApprovalAndAtomicClaim(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app := &Server{DB: db, BaseURL: "https://example.com", OwnerPassword: strings.Repeat("a", 32)}
	code, err := confirmationCode()
	if err != nil {
		t.Fatal(err)
	}
	p := pendingWrite{Code: code, Operation: "comment.create", Summary: "<script>alert(1)</script>", Status: "pending", ExpiresAt: time.Now().Add(time.Minute)}
	b, _ := json.Marshal(p)
	if err = db.Put("pending_writes", []byte(code), b); err != nil {
		t.Fatal(err)
	}
	if _, err = claimPending(db, code); err == nil {
		t.Fatal("unapproved claim accepted")
	}
	h := app.ApprovalHandler()
	get := httptest.NewRecorder()
	h.ServeHTTP(get, httptest.NewRequest("GET", "/approve/"+code, nil))
	if get.Code != 200 || strings.Contains(get.Body.String(), "<script>alert(1)</script>") {
		t.Fatal("unsafe preview")
	}
	if get.Header().Get("Referrer-Policy") != "strict-origin" {
		t.Fatal("approval form referrer policy must preserve same-origin POST")
	}
	post := func(password, origin string) int {
		form := url.Values{"password": {password}, "decision": {"approve"}}
		req := httptest.NewRequest("POST", "/approve/"+code, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if post("wrong", app.BaseURL) != 403 {
		t.Fatal("wrong password accepted")
	}
	if post(app.OwnerPassword, "https://evil.example") != 403 {
		t.Fatal("cross-origin accepted")
	}
	if post(app.OwnerPassword, "null") != 403 || post(app.OwnerPassword, "") != 403 {
		t.Fatal("null or missing origin accepted")
	}
	if post(app.OwnerPassword, app.BaseURL) != 200 {
		t.Fatal("valid approval rejected")
	}
	// A browser-approved operation must still fail if its account group is disabled.
	if _, err := claimPending(db, code); err == nil {
		t.Fatal("approved write bypassed the account policy")
	}
	authServer := oauth.New(db, app.BaseURL, app.OwnerPassword)
	if err := authServer.SetAccountPermissions(oauth.DefaultAccountID, []string{"read", "write"}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var n atomic.Int32
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := claimPending(db, code); e == nil {
				n.Add(1)
			}
		}()
	}
	wg.Wait()
	if n.Load() != 1 {
		t.Fatalf("expected one claim, got %d", n.Load())
	}
}

func TestLoginInvalidatesPending(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app := &Server{DB: db}
	for _, status := range []string{"pending", "approved", "completed"} {
		p := pendingWrite{Code: status, Status: status, ExpiresAt: time.Now().Add(time.Minute)}
		raw, _ := json.Marshal(p)
		if err := db.Put("pending_writes", []byte(status), raw); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.invalidatePending(); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"pending", "approved"} {
		if _, err := db.Get("pending_writes", []byte(status)); err == nil {
			t.Fatal("stale approval retained")
		}
	}
	if _, err := db.Get("pending_writes", []byte("completed")); err != nil {
		t.Fatal("completed result removed")
	}
}
