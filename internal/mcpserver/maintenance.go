package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var versionPattern = regexp.MustCompile("^[0-9]+[.][0-9]+[.][0-9]+$")

type CLIUpdateArgs struct {
	Version string `json:"version" jsonschema:"Exact official latest version reported by douyin_self_update_check"`
}

func (s *Server) registerMaintenance(server *mcp.Server, local *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_prepare_cli_update", Title: "Prepare official CLI maintenance", Description: "Verify the latest CLI version and prepare an owner-approved Docker maintenance plan. The approved result supplies the exact host command. An administrator must execute that command on the host; MCP cannot execute Docker or arbitrary shell commands.", Annotations: local}, func(ctx context.Context, _ *mcp.CallToolRequest, a CLIUpdateArgs) (*mcp.CallToolResult, map[string]any, error) {
		s.accountMu.Lock()
		defer s.accountMu.Unlock()
		if !versionPattern.MatchString(a.Version) {
			return nil, nil, errors.New("exact semantic version required")
		}
		r, e := s.CLI.Run(ctx, 30*time.Second, "self", "update", "--check")
		if e != nil {
			return nil, r, e
		}
		data, _ := r["data"].(map[string]any)
		if data["latest_version"] != a.Version || data["update_available"] != true {
			return nil, nil, errors.New("requested version is not an available latest release")
		}
		code, e := confirmationCode()
		if e != nil {
			return nil, nil, e
		}
		now := time.Now().UTC()
		p := pendingWrite{Code: code, Operation: "self.update", Arguments: map[string]any{"version": a.Version}, Summary: "升级官方 CLI 至 " + a.Version + "；重新构建并仅替换 douyin-mcp 容器，保留数据卷和 HTTPS，健康检查失败回滚。需管理员在香港宿主机执行维护脚本。", Status: "pending", CreatedAt: now, ExpiresAt: now.Add(10 * time.Minute)}
		if e = savePending(s.DB, code, p); e != nil {
			return nil, nil, e
		}
		approvalData := map[string]any{"status": "owner_approval_required", "summary": p.Summary, "confirmation_code": code, "approval_url": s.BaseURL + "/approve/" + code}
		// finalizePreparation locks accountMu, which is already held here.
		return s.finalizePreparationLocked(ctx, nil, approvalData, nil)
	})
}
func (s *Server) maintenancePlan(ctx context.Context, p pendingWrite) (map[string]any, error) {
	v := stringArg(p.Arguments, "version")
	if !versionPattern.MatchString(v) {
		return nil, errors.New("invalid approved version")
	}
	r, e := s.CLI.Run(ctx, 30*time.Second, "self", "update", "--check")
	if e != nil {
		return r, e
	}
	d, _ := r["data"].(map[string]any)
	if d["latest_version"] != v || d["update_available"] != true {
		return nil, errors.New("official version changed; check again")
	}
	return map[string]any{"status": "host_execution_required", "version": v, "host_command": fmt.Sprintf("cd /home/project/douyin-mcp && sudo bash deploy/update-cli.sh %s", v), "message": "Maintenance plan approved; CLI has NOT been updated. Run the host command and verify version."}, nil
}
