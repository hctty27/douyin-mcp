package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type ApprovalProbeArgs struct {
	TestForm bool `json:"test_form,omitempty" jsonschema:"Request a harmless native confirmation form. Only set true when the user explicitly requests an approval compatibility test."`
}

// The probe records only a local diagnostic audit event. It is intentionally
// incapable of external business writes or changing account authorization.
func (s *Server) registerApprovalProbe(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "douyin_approval_probe",
		Title:       "Test client confirmation (local diagnostic only)",
		Description: "Only when the user requests a confirmation test, record a local diagnostic audit event. Use test_form=false (default) to test standard client confirmation. Optionally use test_form=true to also test MCP form elicitation. Never calls Douyin, modifies account data, or enables business writes. A successful tool call does not prove human consent.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, IdempotentHint: false, OpenWorldHint: boolPtr(false), DestructiveHint: boolPtr(false)},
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
		"status":                 "diagnostic_call_received",
	}
	if info != nil {
		data["reported_client"] = info.Name
		data["reported_version"] = info.Version
	}
	if !a.TestForm {
		if len(req.Params.InputResponses) != 0 || req.Params.RequestState != "" {
			return nil, nil, errors.New("unexpected diagnostic continuation")
		}
		s.recordAudit(auditEvent{Tool: "diagnostic.client_confirmation", Permission: "read", Outcome: "received", StatusCode: 200})
		data["host_confirmation_verified"] = false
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
