package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// nativeConfirmWrite is the protocol adapter for a verified, authenticated
// approval host. It must not be exposed to arbitrary OAuth/API-token clients:
// the MRTR response is client-supplied and cannot itself prove human consent.
// clientID must originate from the trusted transport, never tool arguments.
// Capability negotiation and host verification belong to the caller.
func (s *Server) nativeConfirmWrite(ctx context.Context, req *mcp.CallToolRequest, a ConfirmWriteArgs, clientID string) (*mcp.CallToolResult, map[string]any, error) {
	if req == nil || req.Params == nil || clientID == "" || (s.nativeOnly && nativeClientID(ctx) != clientID) {
		return nil, nil, errors.New("verified native approval host required")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	code := strings.ToUpper(strings.TrimSpace(a.ConfirmationCode))
	if len(code) != 39 {
		return nil, nil, errors.New("invalid confirmation code")
	}
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	userID := nativeOwner(s.UserID)
	now := time.Now()
	if len(req.Params.InputResponses) == 0 {
		if req.Params.RequestState != "" {
			return nil, nil, errors.New("approval response missing")
		}
		var p nativePendingWrite
		if s.nativeOnly {
			if err := getJSON(s.DB, "pending_writes", code, &p); err != nil || p.Code != code || p.Status != "native_pending" || nativeOwner(p.UserID) != userID || p.Native.ClientID != clientID || !now.Before(p.ExpiresAt) || p.Native.Challenge == "" {
				return nil, nil, errors.New("invalid or foreign native preparation")
			}
		} else {
			var err error
			p, err = beginNativeApproval(s.DB, code, userID, clientID, now)
			if err != nil {
				return nil, nil, err
			}
		}
		message := fmt.Sprintf("请确认以下抖音操作。\n账号：%s\n操作：%s\n%s", userID, p.Operation, p.Summary)
		if p.Operation == "avatar.agreement.confirm" {
			if s.nativeOnly {
				return nil, nil, errors.New("native legal agreement approval is not verified")
			}
			agreementURL := stringArg(p.Arguments, "agreement_url")
			if !httpsURL(agreementURL) {
				return nil, nil, errors.New("official agreement URL unavailable")
			}
			message += "\n请本人阅读官方协议并明确同意：" + agreementURL
		}
		return &mcp.CallToolResult{
			InputRequests: mcp.InputRequestMap{
				"approval": &mcp.ElicitParams{
					Mode:    "form",
					Message: message,
					RequestedSchema: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"confirmed": map[string]any{"type": "boolean", "title": "本人确认以上完整操作"},
						},
						"required": []string{"confirmed"},
					},
				},
			},
			RequestState: p.Native.Challenge,
		}, nil, nil
	}

	if len(req.Params.InputResponses) != 1 || req.Params.RequestState == "" {
		return nil, nil, errors.New("invalid approval response")
	}
	approval, ok := req.Params.InputResponses["approval"].(*mcp.ElicitResult)
	if !ok || approval == nil {
		return nil, nil, errors.New("invalid approval form result")
	}
	action := approval.Action
	if action == "accept" {
		if confirmed, ok := approval.Content["confirmed"].(bool); !ok || !confirmed {
			action = "decline"
		}
	}
	p, err := resolveNativeApproval(s.DB, code, userID, clientID, req.Params.RequestState, action, now)
	if err != nil {
		return nil, nil, err
	}
	if p.Status != "executing" {
		return nil, map[string]any{"status": "denied", "operation": p.Operation}, nil
	}
	return s.executeClaimedWrite(ctx, p)
}
