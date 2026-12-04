package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// No caller-supplied CLI flags, paths or raw parameters. These commands are
// fixed read-only operations; voice synthesis and all changes are excluded.
func (s *Server) registerAvatarQueries(server *mcp.Server, readOnly *mcp.ToolAnnotations) {
	queries := []struct {
		name, title, description string
		args                     []string
	}{
		{"douyin_avatar_biz_list", "List AI avatar scenes", "Read enabled scenes and their runtime modes. Do not enable or disable any scene.", []string{"avatar", "biz", "list"}},
		{"douyin_avatar_profile_get", "Get AI avatar profile", "Read the current account's hosted avatar persona. This does not create an avatar.", []string{"avatar", "profile", "get"}},
		{"douyin_avatar_voice_config", "Get AI avatar recording text", "Read the official recording and preview text. Does not upload or clone a voice.", []string{"avatar", "voice", "config"}},
		{"douyin_avatar_voice_query", "Get AI avatar voice status", "Read the account's saved voice and generation status. Do not synthesize a preview.", []string{"avatar", "voice", "query"}},
		{"douyin_high_code_avatar_get", "Get custom avatar agent", "Read template and published code artifact information. Never treat an absent custom artifact as proof that no base avatar exists.", []string{"high-code-avatar", "get"}},
		{"douyin_high_code_avatar_publish_status", "Get custom avatar deployment status", "Read the latest deployment status. Empty results are not proof of deployment or failure.", []string{"high-code-avatar", "publish", "status"}},
		{"douyin_self_update_check", "Check official CLI update", "Compare the installed and latest official CLI versions. Never download or install an update.", []string{"self", "update", "--check"}},
	}
	for _, q := range queries {
		q := q
		mcp.AddTool(server, &mcp.Tool{Name: q.name, Title: q.title, Description: q.description, Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, _ EmptyArgs) (*mcp.CallToolResult, map[string]any, error) {
			return run(ctx, s.CLI, 90*time.Second, q.args...)
		})
	}
}
