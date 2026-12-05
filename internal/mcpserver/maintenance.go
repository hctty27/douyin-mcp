package mcpserver

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var versionPattern = regexp.MustCompile("^[0-9]+[.][0-9]+[.][0-9]+$")

type CLIUpdateArgs struct {
	Version string `json:"version" jsonschema:"Exact official latest version reported by douyin_self_update_check"`
}

// Keep the existing tool name for client compatibility, but never prepare an
// independent CLI upgrade. Only a tested MCP release may change the CLI pin.
func (s *Server) registerMaintenance(server *mcp.Server, local *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_prepare_cli_update", Title: "Check CLI release compatibility", Description: "Check whether an official CLI update requires a new douyin-mcp release. Does not install, approve, or independently upgrade the CLI.", Annotations: local}, func(ctx context.Context, _ *mcp.CallToolRequest, a CLIUpdateArgs) (*mcp.CallToolResult, map[string]any, error) {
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
		return nil, map[string]any{"status": "mcp_release_required", "version": a.Version, "message": "Update the pinned CLI and compatible MCP source in GitHub, test and publish a new douyin-mcp release, then deploy that release. No CLI update has been performed."}, nil
	})
}

// Previously queued maintenance approvals must not bypass the release pin.
func (s *Server) maintenancePlan(_ context.Context, _ pendingWrite) (map[string]any, error) {
	return nil, errors.New("standalone CLI upgrades are disabled; deploy a tested douyin-mcp release instead")
}
