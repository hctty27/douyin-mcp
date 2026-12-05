package mcpserver

import (
	"context"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hctty27/douyin-mcp/internal/cli"
	"github.com/hctty27/douyin-mcp/internal/oauth"
	"github.com/hctty27/douyin-mcp/internal/store"
	"github.com/hctty27/douyin-mcp/internal/upload"
)

func newAvatarTest(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	db, e := store.Open(filepath.Join(dir, "state.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	up, e := upload.New(db, filepath.Join(dir, "uploads"), "https://example.com")
	if e != nil {
		t.Fatal(e)
	}
	marker := filepath.Join(dir, "calls")
	fake := filepath.Join(dir, "cli")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> '" + marker + "'\nprintf '%s\\n' '{\"ok\":true,\"data\":{\"status_code\":0}}'\n"
	if e = os.WriteFile(fake, []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	return New(&cli.Runner{Binary: fake, AuthDir: filepath.Join(dir, "auth"), Home: filepath.Join(dir, "home")}, db, up, "https://example.com", strings.Repeat("a", 32)), marker
}
func avatarApprove(t *testing.T, s *Server, code string, agreement bool) int {
	t.Helper()
	f := url.Values{"password": {s.OwnerPassword}, "decision": {"approve"}}
	if agreement {
		f.Set("agreement_read", "yes")
	}
	r := httptest.NewRequest("POST", "/approve/"+code, strings.NewReader(f.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", s.BaseURL)
	w := httptest.NewRecorder()
	s.ApprovalHandler().ServeHTTP(w, r)
	return w.Code
}
func TestAvatarApprovedWriteAndReplay(t *testing.T) {
	s, marker := newAvatarTest(t)
	for _, a := range []AvatarWriteArgs{
		{Operation: "avatar.comment.create", VideoID: "123", CommentID: "456", Level: 0, Text: "test"},
		{Operation: "avatar.message.send", UserID: "123", ParamsJSON: `{"avatar_uid":123,"content":"test"}`},
		{Operation: "avatar.biz.activate", BizID: "unrecognized"},
		{Operation: "avatar.agreement.confirm"},
		{Operation: "high-code-avatar.publish.start"},
	} {
		if _, _, e := s.prepareAvatarWrite(a); e == nil {
			t.Fatalf("accepted unsafe arguments: %v", a.Operation)
		}
	}
	_, p, e := s.prepareAvatarWrite(AvatarWriteArgs{Operation: "avatar.profile.update", Profile: "test --debug-unsafe"})
	if e != nil {
		t.Fatal(e)
	}
	code := p["confirmation_code"].(string)
	if _, _, e = s.confirmWrite(context.Background(), ConfirmWriteArgs{ConfirmationCode: code}); e == nil {
		t.Fatal("unapproved operation executed")
	}
	if _, e = os.Stat(marker); !os.IsNotExist(e) {
		t.Fatal("CLI invoked before approval")
	}
	if avatarApprove(t, s, code, false) != 200 {
		t.Fatal("approval failed")
	}
	authServer := oauth.New(s.DB, s.BaseURL, s.OwnerPassword)
	if err := authServer.SetAccountPermissions(oauth.DefaultAccountID, []string{"read", "avatar"}); err != nil {
		t.Fatal(err)
	}
	_, result, e := s.confirmWrite(context.Background(), ConfirmWriteArgs{ConfirmationCode: code})
	if e != nil || result["status"] != "completed" {
		t.Fatalf("mock execution failed: %v %v", e, result)
	}
	raw, e := os.ReadFile(marker)
	if e != nil {
		t.Fatal(e)
	}
	if string(raw) != "avatar\nprofile\nupdate\n--profile=test --debug-unsafe\n--yes\n--output\njson\n" {
		t.Fatalf("unexpected argv: %q", raw)
	}
	if _, _, e = s.confirmWrite(context.Background(), ConfirmWriteArgs{ConfirmationCode: code}); e == nil {
		t.Fatal("replayed write")
	}
}
func TestAvatarAgreementAndSessionBoundReceipts(t *testing.T) {
	s, _ := newAvatarTest(t)
	code, _ := confirmationCode()
	prior := pendingWrite{Code: code, Operation: "avatar.create", Arguments: map[string]any{"avatar_epoch": s.avatarEpoch}, Status: "outcome_unknown", ExpiresAt: time.Now().Add(time.Minute), Result: map[string]any{"error": map[string]any{"code": "AGREEMENT_REQUIRED"}, "data": map[string]any{"agreement_url": "https://example.com/agreement"}}}
	if e := savePending(s.DB, code, prior); e != nil {
		t.Fatal(e)
	}
	a := AvatarWriteArgs{Operation: "avatar.agreement.confirm", PreviousCode: code}
	_, p, e := s.prepareAvatarWrite(a)
	if e != nil {
		t.Fatal(e)
	}
	c := p["confirmation_code"].(string)
	if avatarApprove(t, s, c, false) != 400 {
		t.Fatal("agreement implicitly approved")
	}
	if avatarApprove(t, s, c, true) != 200 {
		t.Fatal("explicit agreement rejected")
	}
	if e = s.invalidatePending(); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.prepareAvatarWrite(a); e == nil {
		t.Fatal("old account receipt reused")
	}
	if _, _, e = s.confirmWrite(context.Background(), ConfirmWriteArgs{ConfirmationCode: c}); e == nil {
		t.Fatal("old approval reused")
	}
}
