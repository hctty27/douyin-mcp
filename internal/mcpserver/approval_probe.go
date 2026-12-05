package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type ApprovalProbeArgs struct {
	TestForm bool `json:"test_form,omitempty" jsonschema:"Request a harmless native confirmation form. Only set true when the user explicitly requests an approval compatibility test."`
}

// The probe is intentionally side-effect free. Its output is diagnostic
// evidence only, never an authorization credential or a trust decision.
func (s *Server) registerApprovalProbe(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "douyin_approval_probe",
		Title:       "Test native approval compatibility",
		Description: "Diagnose this client's MCP protocol and declared form capability. With test_form=true, request a harmless native confirmation form. Never calls Douyin, modifies account data, or enables business writes. Do not treat the result as proof of human consent or trusted identity.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: boolPtr(false), DestructiveHint: boolPtr(false)},
	}, s.approvalProbe)
}

func (s *Server) approvalProbe(_ context.Context, req *mcp.CallToolRequest, a ApprovalProbeArgs) (*mcp.CallToolResult, map[string]any, error) {
	if req == nil || req.Params == nil {
		return nil, nil, errors.New("missing probe request")
	}
	caps := req.ClientCapabilities()
	form := caps != nil && caps.Elicitation != nil && caps.Elicitation.Form != nil
	info := req.ClientInfo()
	data := map[string]any{
		"protocol_version":       req.ProtocolVersion(),
		"declared_form_support":  form,
		"business_write_enabled": false,
		"external_write":         false,
		"trust_verified":         false,
		"status":                 "capability_report",
	}
	if info != nil {
		data["reported_client"] = info.Name
		data["reported_version"] = info.Version
	}
	if !a.TestForm {
		return nil, data, nil
	}
	if req.ProtocolVersion() != "2026-07-28" || !form {
		data["status"] = "unsupported_form_transport"
		return nil, data, nil
	}
	if len(req.Params.InputResponses) == 0 {
		if req.Params.RequestState != "" {
			return nil, nil, errors.New("invalid probe continuation")
		}
		return &mcp.CallToolResult{
			InputRequests: mcp.InputRequestMap{
				"probe": &mcp.ElicitParams{
					Mode:    "form",
					Message: "抖音 MCP 原生审批兼容性测试：此操作不会发表评论、投稿或修改任何账号数据。请本人选择是否确认测试。",
					RequestedSchema: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"confirmed": map[string]any{"type": "boolean", "title": "确认仅进行模拟审批测试"},
						},
						"required": []string{"confirmed"},
					},
				},
			},
			RequestState: "diagnostics-only-no-write",
		}, nil, nil
	}
	if req.Params.RequestState != "diagnostics-only-no-write" || len(req.Params.InputResponses) != 1 {
		return nil, nil, errors.New("invalid diagnostic response")
	}
	response, ok := req.Params.InputResponses["probe"].(*mcp.ElicitResult)
	if !ok || response == nil {
		return nil, nil, errors.New("invalid diagnostic form result")
	}
	switch response.Action {
	case "accept", "decline", "cancel":
		data["status"] = "form_response_received"
		data["reported_action"] = response.Action
		data["reported_confirmation"] = response.Action == "accept" && response.Content["confirmed"] == true
	default:
		return nil, nil, errors.New("invalid diagnostic action")
	}
	return nil, data, nil
}
