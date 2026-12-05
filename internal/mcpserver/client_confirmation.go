package mcpserver

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// clientConfirmWrite uses the OAuth user's explicit delegation to the client.
// A tool invocation is not cryptographic proof of a human click: the client
// is responsible for presenting its normal confirmation UI before invocation.
// Keep account/client binding, exact operation summary, expiry and atomic claim.
func (s *Server) clientConfirmWrite(ctx context.Context, req *mcp.CallToolRequest, a ConfirmWriteArgs) (*mcp.CallToolResult, map[string]any, error) {
	clientID := nativeClientID(ctx)
	if clientID == "" || req == nil || req.Params == nil {
		return nil, nil, errors.New("OAuth client confirmation delegation required")
	}
	if len(req.Params.InputResponses) != 0 || req.Params.RequestState != "" {
		return nil, nil, errors.New("use the standard client confirmation call")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	code := strings.ToUpper(strings.TrimSpace(a.ConfirmationCode))
	if len(code) != 39 || a.Summary == "" {
		return nil, nil, errors.New("confirmation code and exact operation summary required")
	}
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	now := time.Now()
	userID := nativeOwner(s.UserID)
	var p nativePendingWrite
	if err := getJSON(s.DB, "pending_writes", code, &p); err != nil ||
		p.Code != code || p.Status != "native_pending" || nativeOwner(p.UserID) != userID ||
		p.Native.ClientID != clientID || p.Native.Challenge == "" || !now.Before(p.ExpiresAt) ||
		p.Summary != a.Summary {
		return nil, nil, errors.New("invalid, expired, foreign or changed prepared operation")
	}
	if err := s.requireOperation(p.Operation); err != nil {
		return nil, nil, err
	}
	if p.Operation == "avatar.agreement.confirm" {
		return nil, nil, errors.New("legal agreement approval is not supported")
	}
	claimed, err := resolveNativeApproval(s.DB, code, userID, clientID, p.Native.Challenge, "accept", now)
	if err != nil {
		return nil, nil, err
	}
	s.recordAudit(auditEvent{ClientID: clientID, Tool: "douyin_confirm_write", Permission: operationPermission(p.Operation), Outcome: "client_delegated", StatusCode: 200})
	return s.executeClaimedWrite(ctx, claimed)
}
