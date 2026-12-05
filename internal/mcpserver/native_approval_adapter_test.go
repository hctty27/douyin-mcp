package mcpserver

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/hctty27/douyin-mcp/internal/oauth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNativeConfirmWriteAdapter(t *testing.T) {
	for _, tc := range []struct {
		name      string
		action    string
		confirmed bool
		wantWrite bool
	}{
		{name: "accept", action: "accept", confirmed: true, wantWrite: true},
		{name: "false", action: "accept"},
		{name: "decline", action: "decline"},
		{name: "cancel", action: "cancel"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, marker := newAvatarTest(t)
			authServer := oauth.New(s.DB, s.BaseURL, s.OwnerPassword)
			if err := authServer.SetAccountPermissions(oauth.DefaultAccountID, []string{"read", "write"}); err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			_, prepared, err := s.prepareWrite(PrepareWriteArgs{Operation: "comment.reply", VideoID: "123", CommentID: "456", Text: "mock comment"})
			if err != nil {
				t.Fatal(err)
			}
			a := ConfirmWriteArgs{ConfirmationCode: prepared["confirmation_code"].(string)}
			req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}
			if _, _, err := s.nativeConfirmWrite(ctx, req, a, ""); err == nil {
				t.Fatal("unverified host accepted")
			}
			form, _, err := s.nativeConfirmWrite(ctx, req, a, "test-host")
			if err != nil || form == nil || form.RequestState == "" {
				t.Fatalf("approval request failed: %v", err)
			}
			input, ok := form.InputRequests["approval"].(*mcp.ElicitParams)
			if !ok || !strings.Contains(input.Message, "mock comment") || !strings.Contains(input.Message, "456") {
				t.Fatal("operation details missing from approval")
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("CLI executed before approval")
			}
			req.Params.RequestState = form.RequestState
			req.Params.InputResponses = mcp.InputResponseMap{"approval": &mcp.ElicitResult{Action: tc.action, Content: map[string]any{"confirmed": tc.confirmed}}}
			if _, _, err := s.nativeConfirmWrite(ctx, req, a, "other-host"); err == nil {
				t.Fatal("foreign host approved")
			}
			_, result, err := s.nativeConfirmWrite(ctx, req, a, "test-host")
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantWrite {
				if result["status"] != "completed" {
					t.Fatalf("expected completed, got %v", result)
				}
				raw, err := os.ReadFile(marker)
				if err != nil || strings.Count(string(raw), "mock comment") != 1 {
					t.Fatalf("unexpected mock CLI invocation: %q, %v", raw, err)
				}
			} else {
				if result["status"] != "denied" {
					t.Fatalf("expected denied, got %v", result)
				}
				if _, err := os.Stat(marker); !os.IsNotExist(err) {
					t.Fatal("denied operation executed")
				}
			}
			if _, _, err := s.nativeConfirmWrite(ctx, req, a, "test-host"); err == nil {
				t.Fatal("approval replay accepted")
			}
		})
	}
}
