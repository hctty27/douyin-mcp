package mcpserver

import (
	"fmt"
	"strings"

	"github.com/hctty27/douyin-mcp/internal/cli"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Production sets the discovered capabilities once before serving requests.
// A nil snapshot preserves existing direct construction and mock test behavior.
func (s *Server) SetCLICommands(commands cli.CommandSet) {
	s.cliCommands = commands
}

func (s *Server) CLICommands() cli.CommandSet {
	return s.cliCommands
}

var cliReadTools = map[string]string{
	"douyin_auth_status":                     "auth status",
	"douyin_auth_login_begin":                "auth login",
	"douyin_auth_login_complete":             "auth status",
	"douyin_user_profile":                    "user profile",
	"douyin_user_likes":                      "user likes",
	"douyin_user_favorites":                  "user favorites",
	"douyin_user_mutuals":                    "user mutuals",
	"douyin_user_following":                  "user following",
	"douyin_user_follower_count":             "user follower-count",
	"douyin_video_list":                      "video list",
	"douyin_video_get":                       "video get",
	"douyin_video_text":                      "video text",
	"douyin_video_parse":                     "video parse",
	"douyin_search_video":                    "search video",
	"douyin_search_all":                      "search all",
	"douyin_search_image_text":               "search image-text",
	"douyin_search_users":                    "search users",
	"douyin_search_vision":                   "search vision",
	"douyin_comment_list":                    "comment list",
	"douyin_comment_reply_list":              "comment reply-list",
	"douyin_history_video":                   "history video",
	"douyin_history_live":                    "history live",
	"douyin_history_comment":                 "history comment",
	"douyin_history_search":                  "history search",
	"douyin_avatar_biz_list":                 "avatar biz list",
	"douyin_avatar_profile_get":              "avatar profile get",
	"douyin_avatar_voice_config":             "avatar voice config",
	"douyin_avatar_voice_query":              "avatar voice query",
	"douyin_high_code_avatar_get":            "high-code-avatar get",
	"douyin_high_code_avatar_publish_status": "high-code-avatar publish status",
}

var cliWriteOperations = map[string]string{
	"auth.logout":                    "auth logout",
	"comment.create":                 "comment create",
	"comment.reply":                  "comment reply",
	"video.upload":                   "video upload",
	"video.upload-image":             "video upload-image",
	"video.publish":                  "video publish",
	"avatar.create":                  "avatar create",
	"avatar.profile.update":          "avatar profile update",
	"avatar.biz.activate":            "avatar biz activate",
	"avatar.biz.close":               "avatar biz close",
	"avatar.biz.runtime.update":      "avatar biz runtime update",
	"avatar.voice.preview":           "avatar voice preview",
	"avatar.voice.create":            "avatar voice create",
	"avatar.comment.create":          "avatar comment create",
	"avatar.message.send":            "avatar message send",
	"avatar.agreement.confirm":       "avatar agreement confirm",
	"high-code-avatar.code.upload":   "high-code-avatar code upload",
	"high-code-avatar.publish.start": "high-code-avatar publish start",
}

func (s *Server) operationAvailable(operation string) bool {
	if s.cliCommands == nil {
		return true
	}
	if operation == "avatar.agreement.confirm" && s.nativeOnly {
		return false
	}
	command := cliWriteOperations[operation]
	if command == "" || !s.cliCommands.Has(command) {
		return false
	}
	if operation == "avatar.create" {
		return s.cliCommands.Has("avatar biz list") && s.cliCommands.Has("avatar profile get")
	}
	return true
}

func (s *Server) requireOperation(operation string) error {
	if !s.operationAvailable(operation) {
		return fmt.Errorf("operation %q is unavailable in the installed Douyin CLI; no operation was sent", operation)
	}
	return nil
}

func (s *Server) prepareWriteDescription() string {
	description := s.approvalDescription(
		"Prepare a Douyin operation without executing. Show the summary and private approval URL; never ask for the owner password in chat.",
		"Prepare a Douyin operation without executing. Obtain explicit client confirmation before invoking douyin_confirm_write.")
	var supported []string
	for _, operation := range []string{"auth.logout", "comment.create", "comment.reply", "video.publish"} {
		if s.operationAvailable(operation) {
			supported = append(supported, operation)
		}
	}
	return description + " Available operations: " + strings.Join(supported, ", ") + "."
}

func (s *Server) filterCLITools(server *mcp.Server) {
	if s.cliCommands == nil {
		return
	}
	var unavailable []string
	for tool, command := range cliReadTools {
		if !s.cliCommands.Has(command) {
			unavailable = append(unavailable, tool)
		}
	}
	anyWrite, anyBasic, anyAvatar := false, false, false
	for op := range cliWriteOperations {
		if !s.operationAvailable(op) {
			continue
		}
		anyWrite = true
		if strings.HasPrefix(op, "avatar.") || strings.HasPrefix(op, "high-code-avatar.") {
			anyAvatar = true
		}
		if op == "auth.logout" || op == "comment.create" || op == "comment.reply" || op == "video.publish" {
			anyBasic = true
		}
	}
	for tool, enabled := range map[string]bool{
		"douyin_prepare_write":            anyBasic,
		"douyin_confirm_write":            anyWrite,
		"douyin_prepare_avatar_write":     anyAvatar,
		"douyin_prepare_video_upload":     s.operationAvailable("video.upload"),
		"douyin_create_video_upload_link": s.operationAvailable("video.upload"),
		"douyin_prepare_image_upload":     s.operationAvailable("video.upload-image"),
		"douyin_create_image_upload_link": s.operationAvailable("video.upload-image") || s.cliCommands.Has("search vision"),
		"douyin_create_audio_upload_link": s.operationAvailable("avatar.voice.create"),
		"douyin_create_zip_upload_link":   s.operationAvailable("high-code-avatar.code.upload"),
	} {
		if !enabled {
			unavailable = append(unavailable, tool)
		}
	}
	server.RemoveTools(unavailable...)
}
