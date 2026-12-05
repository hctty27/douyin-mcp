package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hctty27/douyin-mcp/internal/cli"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestReducedCLIExposesOnlySupportedTools(t *testing.T) {
	app, _ := newAvatarTest(t)
	app.SetCLICommands(cli.CommandSet{
		"auth login": true, "auth status": true, "auth logout": true,
		"video list": true, "video text": true, "video parse": true, "user favorites": true,
	})
	s := app.Build()
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	httpServer := httptest.NewServer(handler)
	defer httpServer.Close()
	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "capability-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: httpServer.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"douyin_auth_login_begin": true, "douyin_auth_login_complete": true, "douyin_auth_status": true,
		"douyin_video_list": true, "douyin_video_text": true, "douyin_video_parse": true,
		"douyin_user_favorites": true, "douyin_prepare_write": true, "douyin_confirm_write": true, "douyin_approval_probe": true,
	}
	for _, tool := range list.Tools {
		if !want[tool.Name] {
			t.Errorf("unsupported tool advertised: %s", tool.Name)
		}
		delete(want, tool.Name)
		if tool.Name == "douyin_prepare_write" && (strings.Contains(tool.Description, "comment.") || strings.Contains(tool.Description, "video.publish")) {
			t.Errorf("unsupported write advertised: %s", tool.Description)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing supported tools: %v", want)
	}
	if _, _, err := app.prepareWrite(PrepareWriteArgs{Operation: "comment.create", VideoID: "123", Text: "test"}); err == nil {
		t.Fatal("unsupported write prepared")
	}
	if _, _, err := app.prepareAvatarWrite(AvatarWriteArgs{Operation: "avatar.create"}); err == nil {
		t.Fatal("unsupported avatar write prepared")
	}
	if _, _, err := app.executeClaimedWrite(ctx, pendingWrite{Code: "test", Operation: "video.publish"}); err == nil {
		t.Fatal("old pending write executed")
	}
}

func TestRestoredCapabilityIsRecognized(t *testing.T) {
	app, _ := newAvatarTest(t)
	app.SetCLICommands(cli.CommandSet{"comment reply": true})
	if !app.operationAvailable("comment.reply") || app.operationAvailable("comment.create") {
		t.Fatal("write capability matching must be exact")
	}
}
