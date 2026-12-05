package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type AvatarWriteArgs struct {
	Operation    string `json:"operation" jsonschema:"avatar.create, avatar.profile.update, avatar.biz.activate, avatar.biz.close, avatar.biz.runtime.update, avatar.voice.create, avatar.voice.preview, avatar.comment.create, avatar.message.send, high-code-avatar.code.upload, high-code-avatar.publish.start, avatar.agreement.confirm"`
	Profile      string `json:"profile,omitempty"`
	BizID        string `json:"biz_id,omitempty"`
	External     *bool  `json:"external,omitempty"`
	DisableEntry *bool  `json:"disable_entry,omitempty"`
	UploadID     string `json:"upload_id,omitempty"`
	AudioText    string `json:"audio_text,omitempty"`
	Input        string `json:"input,omitempty"`
	VideoID      string `json:"video_id,omitempty"`
	CommentID    string `json:"comment_id,omitempty"`
	ParentID     string `json:"parent_id,omitempty"`
	Level        int    `json:"level,omitempty"`
	Text         string `json:"text,omitempty"`
	UserID       string `json:"user_id,omitempty"`
	ParamsJSON   string `json:"params_json,omitempty" jsonschema:"Official message params JSON object; exact user-confirmed content and push options"`
	PreviousCode string `json:"previous_code,omitempty" jsonschema:"Prior upload confirmation code for code publishing; prior AGREEMENT_REQUIRED creation confirmation code for agreement"`
}

func (s *Server) registerAvatarWrites(server *mcp.Server, local *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_prepare_avatar_write", Title: "Prepare avatar operation for owner approval", Description: s.approvalDescription("Prepare exact avatar changes, voice preview, replies, AI chat messages or custom code upload/publish. No external writes until the owner approves the browser page and douyin_confirm_write is called. For agreement confirm, use the prior creation result and show its actual official agreement URL. Never accept on behalf of the owner. For audio use only recordings with the speaker's consent. Code packages must be reviewed by the owner; never include API keys.", "Prepare avatar changes for native approval. Call douyin_confirm_write. Legal agreement confirmation is disabled until reliable native presentation is verified. Use only consented audio and reviewed code; no API keys."), Annotations: local}, func(ctx context.Context, _ *mcp.CallToolRequest, a AvatarWriteArgs) (*mcp.CallToolResult, map[string]any, error) {
		if s.nativeOnly && a.Operation == "avatar.agreement.confirm" {
			return nil, nil, errors.New("native legal agreement approval is not verified")
		}
		r, d, e := s.prepareAvatarWrite(a)
		return s.finalizePreparation(ctx, r, d, e)
	})
	for _, k := range []string{"audio", "zip"} {
		kind := k
		name := "douyin_create_" + kind + "_upload_link"
		mcp.AddTool(server, &mcp.Tool{Name: name, Title: "Create private " + kind + " upload link", Description: "Store a temporary user-supplied file only. Does not submit to Douyin. Audio: m4a/mp3/wav up to 8 MiB. ZIP: up to 20 MiB. Submission requires owner approval.", Annotations: local}, func(ctx context.Context, _ *mcp.CallToolRequest, _ EmptyArgs) (*mcp.CallToolResult, map[string]any, error) {
			t, link, err := s.Upload.Create(kind)
			if err != nil {
				return nil, nil, err
			}
			return nil, map[string]any{"upload_id": t.ID, "upload_url": link, "expires_at": t.ExpiresAt.Format(time.RFC3339)}, nil
		})
	}
}
func positiveID(s string) bool { n, e := strconv.ParseInt(s, 10, 64); return e == nil && n > 0 }
func allowedScene(s string) bool {
	switch s {
	case "comment", "format", "im_doppe_single_chat", "im_group_chat":
		return true
	}
	return false
}
func (s *Server) prepareAvatarWrite(a AvatarWriteArgs) (*mcp.CallToolResult, map[string]any, error) {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	if err := s.requireOperation(a.Operation); err != nil {
		return nil, nil, err
	}
	if s.avatarEpoch == "" {
		return nil, nil, errors.New("avatar session unavailable")
	}
	args := map[string]any{"avatar_epoch": s.avatarEpoch}
	summary := ""
	switch a.Operation {
	case "avatar.create":
		if len([]rune(a.Profile)) > 4000 {
			return nil, nil, errors.New("profile too long")
		}
		args["profile"] = a.Profile
		summary = "创建当前账号 AI 分身（创建可能需要数分钟）"
		if a.Profile == "" {
			summary += "；根据已发布视频自动生成人设"
		} else {
			summary += "；指定人设：\n" + a.Profile
		}
	case "avatar.profile.update":
		if strings.TrimSpace(a.Profile) == "" || len([]rune(a.Profile)) > 4000 {
			return nil, nil, errors.New("nonempty profile required, max 4000 characters")
		}
		args["profile"] = a.Profile
		summary = "修改当前分身在线人设：\n" + a.Profile
	case "avatar.biz.activate", "avatar.biz.close", "avatar.biz.runtime.update":
		if !allowedScene(a.BizID) {
			return nil, nil, errors.New("unsupported scene")
		}
		args["biz_id"] = a.BizID
		summary = a.Operation + "\n场景：" + a.BizID
		if a.Operation != "avatar.biz.close" {
			if a.External == nil {
				return nil, nil, errors.New("external must be explicitly set")
			}
			args["external"] = strconv.FormatBool(*a.External)
			summary += "\n使用自建 Agent：" + strconv.FormatBool(*a.External)
		}
		if a.Operation == "avatar.biz.activate" && a.DisableEntry != nil {
			args["disable_entry"] = strconv.FormatBool(*a.DisableEntry)
			summary += "\n禁用分身入口：" + strconv.FormatBool(*a.DisableEntry)
		}
		summary += "\n开通场景可能自动响应其他用户的评论或消息。"
	case "avatar.voice.preview":
		if len([]rune(a.Input)) > 500 {
			return nil, nil, errors.New("preview text max 500 characters")
		}
		args["input"] = a.Input
		summary = "使用当前账号已保存分身音色合成试听音频：\n" + a.Input
		if a.Input == "" {
			summary += "（官方默认文案）"
		}
	case "avatar.voice.create", "high-code-avatar.code.upload":
		kind := "audio"
		if a.Operation == "high-code-avatar.code.upload" {
			kind = "zip"
		}
		t, err := s.Upload.Get(a.UploadID)
		if err != nil || t.Kind != kind || t.Status != "uploaded" || time.Now().After(t.ExpiresAt) {
			return nil, nil, errors.New("file upload is not ready or wrong type")
		}
		args["upload_id"], args["file_path"], args["sha256"] = t.ID, t.Path, t.SHA256
		args["name"] = t.Name
		summary = a.Operation + "\n文件：" + t.Name + "\n字节：" + fmt.Sprint(t.Size) + "\nSHA-256：" + t.SHA256
		if kind == "audio" {
			if len([]rune(a.AudioText)) > 2000 {
				return nil, nil, errors.New("audio text too long")
			}
			args["audio_text"] = a.AudioText
			args["audio_format"] = strings.TrimPrefix(strings.ToLower(filepath.Ext(t.Name)), ".")
			summary += "\n音色可能覆盖现有音色。请确认本人录音或已取得录音者明确授权。\n朗读文案：" + a.AudioText
		} else {
			summary += "\n将用户审核过的 ZIP 代码上传至抖音；不在本服务器执行。"
		}
	case "avatar.comment.create":
		if !positiveID(a.VideoID) || !positiveID(a.CommentID) || a.Level < 1 || a.Level > 100 || a.Level >= 2 && !positiveID(a.ParentID) || strings.TrimSpace(a.Text) == "" || len([]rune(a.Text)) > 1000 {
			return nil, nil, errors.New("valid target IDs, reply level and text required")
		}
		target := map[string]any{"video_id": json.Number(a.VideoID), "comment_id": json.Number(a.CommentID), "level": a.Level}
		if a.Level >= 2 {
			target["parent_id"] = json.Number(a.ParentID)
		}
		raw, err := json.Marshal(target)
		if err != nil {
			return nil, nil, err
		}
		args["target"] = string(raw)
		args["text"] = a.Text
		summary = "以分身身份回复已有评论\n目标：" + string(raw) + "\n正文：" + a.Text
	case "avatar.message.send":
		if !positiveID(a.UserID) || len(a.ParamsJSON) > 16000 {
			return nil, nil, errors.New("valid recipient and params required")
		}
		var params map[string]json.RawMessage
		if json.Unmarshal([]byte(a.ParamsJSON), &params) != nil || len(params) == 0 {
			return nil, nil, errors.New("params must be a nonempty JSON object")
		}
		for k := range params {
			switch k {
			case "disable_send", "disable_inner_push", "disable_outer_push", "enable_create_conversation", "visible_users", "source", "content", "message_content":
			default:
				return nil, nil, errors.New("unsupported message parameter")
			}
		}
		if len(params["content"]) == 0 && len(params["message_content"]) == 0 {
			return nil, nil, errors.New("message content required")
		}
		raw, err := json.MarshalIndent(params, "", "  ")
		if err != nil {
			return nil, nil, err
		}
		args["user_id"] = a.UserID
		args["params"] = string(raw)
		summary = "以分身身份主动推送 AI 聊天消息（仅 format 场景）\n接收用户：" + a.UserID + "\n完整参数：\n" + string(raw)
	case "high-code-avatar.publish.start", "avatar.agreement.confirm":
		var prior pendingWrite
		code := strings.ToUpper(strings.TrimSpace(a.PreviousCode))
		if getJSON(s.DB, "pending_writes", code, &prior) != nil || time.Now().After(prior.ExpiresAt) || stringArg(prior.Arguments, "avatar_epoch") != s.avatarEpoch {
			return nil, nil, errors.New("fresh prior operation receipt required")
		}
		if a.Operation == "high-code-avatar.publish.start" {
			if prior.Operation != "high-code-avatar.code.upload" || prior.Status != "completed" {
				return nil, nil, errors.New("successful approved code upload required")
			}
			artifact := findOfficialValue(prior.Result, []string{"codeartifacturl", "code_artifact_url"})
			if !httpsURL(artifact) {
				return nil, nil, errors.New("official upload returned no valid HTTPS code artifact URL")
			}
			args["artifact"] = artifact
			summary = "发布已审批上传的分身代码包（异步部署）\n代码包：" + artifact + "\n上传文件 SHA-256：" + stringArg(prior.Arguments, "sha256")
		} else {
			if prior.Operation != "avatar.create" || prior.Status != "outcome_unknown" || !hasAgreementRequired(prior.Result) {
				return nil, nil, errors.New("prior official AGREEMENT_REQUIRED response required")
			}
			link := findOfficialValue(prior.Result, []string{"agreement_url", "agreementurl", "agreement_link", "agreementlink"})
			if !httpsURL(link) {
				return nil, nil, errors.New("official agreement URL missing; do not consent automatically")
			}
			args["agreement_url"] = link
			summary = "法律协议确认：请本人阅读此抖音返回的协议，只有明确同意才输入密码并点击确认。\n" + link + "\n确认表示本人已阅读并同意该协议。此操作不创建分身。"
		}
	default:
		return nil, nil, errors.New("unsupported avatar operation")
	}
	code, err := confirmationCode()
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	p := pendingWrite{Code: code, UserID: s.UserID, Operation: a.Operation, Arguments: args, Summary: summary, Status: "pending", CreatedAt: now, ExpiresAt: now.Add(10 * time.Minute)}
	if err := savePending(s.DB, code, p); err != nil {
		return nil, nil, err
	}
	res := map[string]any{"status": "owner_approval_required", "operation": a.Operation, "summary": summary, "confirmation_code": code, "approval_url": s.BaseURL + "/approve/" + code, "expires_at": p.ExpiresAt.Format(time.RFC3339)}
	if a.Operation == "avatar.agreement.confirm" {
		res["agreement_url"] = args["agreement_url"]
	}
	return nil, res, nil
}
func httpsURL(s string) bool {
	u, e := url.Parse(s)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && len(s) <= 8192
}
func findOfficialValue(v any, keys []string) string {
	switch x := v.(type) {
	case map[string]any:
		for k, v := range x {
			for _, key := range keys {
				if strings.EqualFold(k, key) {
					if s, ok := v.(string); ok && s != "" {
						return s
					}
				}
			}
		}
		for _, v := range x {
			if s := findOfficialValue(v, keys); s != "" {
				return s
			}
		}
	case []any:
		for _, v := range x {
			if s := findOfficialValue(v, keys); s != "" {
				return s
			}
		}
	}
	return ""
}
func hasAgreementRequired(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		for k, v := range x {
			if k == "code" && v == "AGREEMENT_REQUIRED" {
				return true
			}
			if hasAgreementRequired(v) {
				return true
			}
		}
	case []any:
		for _, v := range x {
			if hasAgreementRequired(v) {
				return true
			}
		}
	}
	return false
}
func (s *Server) executeAvatarWrite(ctx context.Context, p pendingWrite) (map[string]any, error) {
	a := p.Arguments
	g := func(k string) string { return stringArg(a, k) }
	if s.avatarEpoch == "" || g("avatar_epoch") != s.avatarEpoch {
		return nil, errors.New("account session changed or server restarted; prepare again")
	}
	var cmd []string
	file := false
	switch p.Operation {
	case "avatar.create":
		// Fail closed unless both official queries confirm no existing avatar.
		biz, e := s.CLI.Run(ctx, 90*time.Second, "avatar", "biz", "list")
		if e != nil {
			return biz, e
		}
		prof, e := s.CLI.Run(ctx, 90*time.Second, "avatar", "profile", "get")
		if e != nil {
			return prof, e
		}
		bd, _ := biz["data"].(map[string]any)
		pd, _ := prof["data"].(map[string]any)
		scenes, ok := bd["BizIdList"].([]any)
		key, kok := pd["OnlineConfigKey"].(string)
		profile, pok := pd["OnlineProfile"].(string)
		if !ok || len(scenes) != 0 || !kok || !pok || key != "" || profile != "" {
			return nil, errors.New("existing avatar or creation preconditions not verified; inspect the read-only results")
		}
		cmd = []string{"avatar", "create", "--ignore-auth-check=false"}
		if g("profile") != "" {
			cmd = append(cmd, "--async-generate-profile=false", "--profile="+g("profile"))
		}
	case "avatar.profile.update":
		cmd = []string{"avatar", "profile", "update", "--profile=" + g("profile")}
	case "avatar.biz.activate", "avatar.biz.close", "avatar.biz.runtime.update":
		if !allowedScene(g("biz_id")) {
			return nil, errors.New("invalid scene")
		}
		switch p.Operation {
		case "avatar.biz.activate":
			cmd = []string{"avatar", "biz", "activate"}
		case "avatar.biz.close":
			cmd = []string{"avatar", "biz", "close"}
		default:
			cmd = []string{"avatar", "biz", "runtime", "update"}
		}
		cmd = append(cmd, "--biz-id="+g("biz_id"))
		if p.Operation != "avatar.biz.close" {
			cmd = append(cmd, "--is-douyin-cli-external-biz-id="+g("external"))
		}
		if g("disable_entry") != "" {
			cmd = append(cmd, "--disable-avatar-entry="+g("disable_entry"))
		}
	case "avatar.voice.preview":
		cmd = []string{"avatar", "voice", "preview", "--input=" + g("input")}
	case "avatar.voice.create":
		file = true
		cmd = []string{"avatar", "voice", "create", "--audio-data=@" + g("file_path"), "--audio-format=" + g("audio_format"), "--audio-text=" + g("audio_text")}
	case "high-code-avatar.code.upload":
		file = true
		cmd = []string{"high-code-avatar", "code", "upload", "--file=" + g("file_path")}
	case "high-code-avatar.publish.start":
		if !httpsURL(g("artifact")) {
			return nil, errors.New("invalid artifact URL")
		}
		cmd = []string{"high-code-avatar", "publish", "start", "--code-artifact-url=" + g("artifact")}
	case "avatar.agreement.confirm":
		if !httpsURL(g("agreement_url")) {
			return nil, errors.New("missing agreement URL")
		}
		cmd = []string{"avatar", "agreement", "confirm", "--agreed"}
	case "avatar.comment.create":
		cmd = []string{"avatar", "comment", "create", "--comment=" + g("target"), "--comment-text=" + g("text")}
	case "avatar.message.send":
		cmd = []string{"avatar", "message", "send", "--biz-id=format", "--role-type=0", "--user-id=" + g("user_id"), "--params=" + g("params")}
	default:
		return nil, errors.New("unsupported stored operation")
	}
	if file {
		f, err := os.Open(g("file_path"))
		if err != nil {
			return nil, err
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 20<<20 {
			f.Close()
			return nil, errors.New("invalid upload")
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil || fmt.Sprintf("%x", h.Sum(nil)) != g("sha256") {
			return nil, errors.New("upload content changed")
		}
		if err := s.Upload.Claim(g("upload_id"), g("file_path"), g("sha256")); err != nil {
			return nil, err
		}
	}
	result, err := s.CLI.Run(ctx, 2*time.Minute, append(cmd, "--yes")...)
	if err == nil && file {
		if e := s.Upload.MarkSubmitted(g("upload_id")); e != nil {
			return result, e
		}
	}
	return result, err
}
