package mcpserver

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hctty27/douyin-mcp/internal/oauth"
	"github.com/hctty27/douyin-mcp/internal/store"
)

func TestNativeApprovalAtomicGate(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	authServer := oauth.New(db, "https://example.com", "")
	if err := authServer.SetAccountPermissions(oauth.DefaultAccountID, []string{"read", "write"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	prepare := func(t *testing.T) nativePendingWrite {
		t.Helper()
		code, err := confirmationCode()
		if err != nil {
			t.Fatal(err)
		}
		p := pendingWrite{Code: code, UserID: "owner", Operation: "comment.create", Summary: "mock comment", Status: "pending", ExpiresAt: now.Add(time.Minute)}
		if err := savePending(db, code, p); err != nil {
			t.Fatal(err)
		}
		n, err := beginNativeApproval(db, code, "owner", "client-a", now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := claimPending(db, code); err == nil {
			t.Fatal("legacy claim bypassed native approval")
		}
		return n
	}
	p := prepare(t)
	if _, err := resolveNativeApproval(db, p.Code, "other", "client-a", p.Native.Challenge, "accept", now); err == nil {
		t.Fatal("foreign owner accepted")
	}
	if _, err := resolveNativeApproval(db, p.Code, "owner", "client-b", p.Native.Challenge, "accept", now); err == nil {
		t.Fatal("foreign client accepted")
	}
	if _, err := resolveNativeApproval(db, p.Code, "owner", "client-a", "forged", "accept", now); err == nil {
		t.Fatal("invalid challenge accepted")
	}
	if _, err := resolveNativeApproval(db, p.Code, "owner", "client-a", p.Native.Challenge, "accept", now.Add(time.Minute)); err == nil {
		t.Fatal("expired challenge accepted")
	}
	var wg sync.WaitGroup
	var claims atomic.Int32
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r, err := resolveNativeApproval(db, p.Code, "owner", "client-a", p.Native.Challenge, "accept", now); err == nil && r.Status == "executing" {
				claims.Add(1)
			}
		}()
	}
	wg.Wait()
	if claims.Load() != 1 {
		t.Fatalf("expected exactly one claim, got %d", claims.Load())
	}
	for _, decision := range []string{"decline", "cancel"} {
		p := prepare(t)
		r, err := resolveNativeApproval(db, p.Code, "owner", "client-a", p.Native.Challenge, decision, now)
		if err != nil || r.Status != "denied" {
			t.Fatalf("%s failed to terminate: %v", decision, err)
		}
		if _, err := resolveNativeApproval(db, p.Code, "owner", "client-a", p.Native.Challenge, "accept", now); err == nil {
			t.Fatal("denied approval replayed")
		}
	}
	p = prepare(t)
	if err := authServer.SetAccountPermissions(oauth.DefaultAccountID, []string{"read"}); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveNativeApproval(db, p.Code, "owner", "client-a", p.Native.Challenge, "accept", now); err != nil {
		t.Fatalf("legacy account permission must not block native business tools: %v", err)
	}
	if fixedToolAccess("ordinary-user", "maintenance") || fixedToolAccess("ordinary-user", "unknown") || !fixedToolAccess("ordinary-user", "avatar") || !fixedToolAccess("owner", "maintenance") {
		t.Fatal("incorrect fixed tool access")
	}
	p = prepare(t)
	app := &Server{DB: db}
	if err := app.invalidatePending(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Get("pending_writes", []byte(p.Code)); err == nil {
		t.Fatal("native approval survived login change")
	}
}
