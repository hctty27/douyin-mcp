package mcpserver

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hctty27/douyin-mcp/internal/oauth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNativeOnlyAuditGate(t *testing.T) {
	app, _ := newAvatarTest(t)
	authServer, clientID, access := issueAuditTestToken(t, app)
	_, _, other := issueAuditTestToken(t, app)
	if err := authServer.SetAccountPermissions(oauth.DefaultAccountID, []string{"read", "write"}); err != nil {
		t.Fatal(err)
	}
	pat, _, err := authServer.CreateAPIToken("Audit test client", 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	app.EnableNativeApproval()
		handler := app.AuditHandler(authServer, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(nativeClientID(r.Context())))
	}))
	call := func(token, protocol, tool string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":{},"_meta":{"io.modelcontextprotocol/protocolVersion":%q,"io.modelcontextprotocol/clientCapabilities":{"elicitation":{"form":{}}}}}}`, tool, protocol)
		r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("MCP-Protocol-Version", protocol)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	// With no verified provider adapter, OAuth and declared capabilities are not enough.
	if w := call(access, "2026-07-28", "douyin_prepare_write"); w.Code != http.StatusForbidden {
		t.Fatalf("unverified host passed default gate: %d", w.Code)
	}
	app.nativeHostVerifier = func(_ *http.Request, info oauth.ClientInfo) bool { return info.ID == clientID }
	for _, tc := range []struct {
		token, protocol string
	}{
		{other, "2026-07-28"},
		{pat, "2026-07-28"},
		{access, "2025-11-25"},
		{access, ""},
	} {
		if w := call(tc.token, tc.protocol, "douyin_prepare_write"); w.Code != http.StatusForbidden {
			t.Fatalf("untrusted write accepted: %d", w.Code)
		}
		if w := call(tc.token, tc.protocol, "douyin_user_profile"); w.Code != http.StatusOK {
			t.Fatalf("read unexpectedly rejected: %d", w.Code)
		}
	}
	if w := call(access, "2026-07-28", "douyin_prepare_write"); w.Code != http.StatusOK || w.Body.String() != clientID {
		t.Fatalf("trusted client identity missing: %d %q", w.Code, w.Body.String())
	}
}

func TestNativeOnlyPreparationAndLegacyDenial(t *testing.T) {
	app, marker := newAvatarTest(t)
	authServer := oauth.New(app.DB, app.BaseURL, app.OwnerPassword)
	if err := authServer.SetAccountPermissions(oauth.DefaultAccountID, []string{"read", "write"}); err != nil {
		t.Fatal(err)
	}
	app.EnableNativeApproval()
	ctx := context.WithValue(context.Background(), nativeClientKey{}, "client-a")
	r, d, e := app.prepareWrite(PrepareWriteArgs{Operation: "comment.reply", VideoID: "123", CommentID: "456", Text: "mock comment"})
	_, prepared, err := app.finalizePreparation(ctx, r, d, e)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := prepared["approval_url"]; ok || prepared["status"] != "native_approval_required" {
		t.Fatalf("legacy approval URL exposed: %v", prepared)
	}
	a := ConfirmWriteArgs{ConfirmationCode: prepared["confirmation_code"].(string)}
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}
	if _, _, err := app.nativeConfirmWrite(ctx, req, a, "client-b"); err == nil {
		t.Fatal("another client claimed the operation")
	}
	if _, _, err := app.confirmWrite(ctx, a); err == nil {
		t.Fatal("legacy confirmation allowed")
	}
	w := httptest.NewRecorder()
	app.ApprovalHandler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/approve/"+a.ConfirmationCode, nil))
	if w.Code != http.StatusGone {
		t.Fatalf("legacy browser handler enabled: %d", w.Code)
	}
	form, _, err := app.nativeConfirmWrite(ctx, req, a, "client-a")
	if err != nil || form == nil || form.RequestState == "" {
		t.Fatalf("native form missing: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("CLI invoked before approval")
	}
	req.Params.RequestState = form.RequestState
	req.Params.InputResponses = mcp.InputResponseMap{"approval": &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirmed": true}}}
	_, result, err := app.nativeConfirmWrite(ctx, req, a, "client-a")
	if err != nil || result["status"] != "completed" {
		t.Fatalf("mock confirmation failed: %v %v", result, err)
	}
	if _, _, err := app.nativeConfirmWrite(ctx, req, a, "client-a"); err == nil {
		t.Fatal("native approval replay accepted")
	}
}
