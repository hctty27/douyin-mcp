package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestApprovalProbeDoesNotEnableWrites(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action string
	}{
		{"unsupported", ""},
		{"accept", "accept"},
		{"decline", "decline"},
		{"cancel", "cancel"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, marker := newAvatarTest(t)
			app.EnableNativeApproval()
			authServer, _, token := issueAuditTestToken(t, app)
			server := app.Build()
			handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
			httpServer := httptest.NewServer(app.AuditHandler(authServer, handler))
			defer httpServer.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			options := &mcp.ClientOptions{}
			prompts := 0
			if tc.action != "" {
				options.ElicitationHandler = func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
					prompts++
					r := &mcp.ElicitResult{Action: tc.action}
					if tc.action == "accept" {
						r.Content = map[string]any{"confirmed": true}
					}
					return r, nil
				}
			}
			client := mcp.NewClient(&mcp.Implementation{Name: "probe-test", Version: "1"}, options)
			session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: httpServer.URL, HTTPClient: &http.Client{Transport: testBearerTransport{token: token}}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "douyin_approval_probe", Arguments: map[string]any{"test_form": true}})
			if err != nil || result == nil || result.IsError {
				t.Fatalf("probe failed: %v, %v", result, err)
			}
			raw, err := json.Marshal(result.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			var data map[string]any
			if err := json.Unmarshal(raw, &data); err != nil {
				t.Fatal(err)
			}
			if data["external_write"] != false || data["business_write_enabled"] != false || data["trust_verified"] != false {
				t.Fatalf("unsafe diagnostic result: %v", data)
			}
			if tc.action == "" {
				if prompts != 0 || data["status"] != "unsupported_form_transport" {
					t.Fatalf("unsupported form result: %v, prompts=%d", data, prompts)
				}
			} else if prompts != 1 || data["reported_action"] != tc.action {
				t.Fatalf("unexpected form response: %v, prompts=%d", data, prompts)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("probe invoked Douyin CLI")
			}
			result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "douyin_prepare_write", Arguments: map[string]any{"operation": "comment.reply", "video_id": "123", "comment_id": "456", "text": "must not execute"}})
			if err == nil && result != nil && !result.IsError {
				t.Fatal("diagnostic approval opened business write gate")
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("unverified client invoked Douyin CLI")
			}
		})
	}
}
