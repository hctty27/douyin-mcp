package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDelegatedClientConfirmation(t *testing.T) {
	app, marker := newAvatarTest(t)
	app.EnableNativeApproval()
	authServer, _, token := issueAuditTestToken(t, app, true)
	_, _, other := issueAuditTestToken(t, app, true)
	_, _, legacy := issueAuditTestToken(t, app)
	server := app.Build()
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	httpServer := httptest.NewServer(app.AuditHandler(authServer, handler))
	defer httpServer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	connect := func(token string) *mcp.ClientSession {
		t.Helper()
		client := mcp.NewClient(&mcp.Implementation{Name: "client-confirmation-test", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: httpServer.URL, HTTPClient: &http.Client{Transport: testBearerTransport{token: token}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		return session
	}
	session := connect(token)
	foreign := connect(other)
	old := connect(legacy)
	args := map[string]any{"operation": "comment.reply", "video_id": "123", "comment_id": "456", "text": "mock comment"}
	assertBlocked := func(s *mcp.ClientSession, name string, args map[string]any) {
		t.Helper()
		result, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err == nil && result != nil && !result.IsError {
			t.Fatalf("%s unexpectedly succeeded: %v", name, result)
		}
	}
	assertBlocked(old, "douyin_prepare_write", args)
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "douyin_prepare_write", Arguments: args})
	if err != nil || result == nil || result.IsError {
		t.Fatalf("prepare: %v, %v", result, err)
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	code, summary := data["confirmation_code"], data["summary"]
	if code == nil || summary == nil || data["approval_url"] != nil {
		t.Fatalf("invalid preparation: %v", data)
	}
	confirmation := map[string]any{"confirmation_code": code, "summary": summary}
	assertBlocked(foreign, "douyin_confirm_write", confirmation)
	assertBlocked(old, "douyin_confirm_write", confirmation)
	assertBlocked(session, "douyin_confirm_write", map[string]any{"confirmation_code": code, "summary": "changed text"})
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("CLI executed before the delegated confirmation call")
	}
	// This is a mocked host invocation, not a test of a real AI's approval UI.
	result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "douyin_confirm_write", Arguments: confirmation})
	if err != nil || result == nil || result.IsError {
		t.Fatalf("confirm: %v, %v", result, err)
	}
	assertBlocked(session, "douyin_confirm_write", confirmation)
	raw, err = os.ReadFile(marker)
	if err != nil || strings.Count(string(raw), "mock comment") != 1 {
		t.Fatalf("unexpected mock CLI invocations: %s, %v", raw, err)
	}
}
