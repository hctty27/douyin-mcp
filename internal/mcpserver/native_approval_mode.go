package mcpserver

import (
	"context"
	"errors"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type nativeClientKey struct{}

// EnableNativeApproval fixes the approval policy for the production server.
// The authenticated user delegates confirmation to a trusted OAuth client.
func (s *Server) EnableNativeApproval() {
	s.nativeOnly = true
}

func nativeClientID(ctx context.Context) string {
	id, _ := ctx.Value(nativeClientKey{}).(string)
	return id
}

func (s *Server) approvalDescription(legacy, native string) string {
	if s.nativeOnly {
		return native
	}
	return legacy
}

// finalizePreparation binds the immutable stored operation to the same OAuth
// client that prepared it, before returning its code. No browser URL is exposed.
func (s *Server) finalizePreparation(ctx context.Context, result *mcp.CallToolResult, data map[string]any, err error) (*mcp.CallToolResult, map[string]any, error) {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	return s.finalizePreparationLocked(ctx, result, data, err)
}

func (s *Server) finalizePreparationLocked(ctx context.Context, result *mcp.CallToolResult, data map[string]any, err error) (*mcp.CallToolResult, map[string]any, error) {
	if err != nil || !s.nativeOnly {
		return result, data, err
	}
	id := nativeClientID(ctx)
	if id == "" {
		return nil, nil, errors.New("OAuth client confirmation delegation required")
	}
	code, _ := data["confirmation_code"].(string)
	p, err := beginNativeApproval(s.DB, code, nativeOwner(s.UserID), id, time.Now())
	if err != nil {
		return nil, nil, err
	}
	delete(data, "approval_url")
	data["status"] = "native_approval_required"
	data["operation"] = p.Operation
	data["instructions"] = "Show the exact summary to the user. Call douyin_confirm_write with the confirmation_code and exact summary only through the client's normal user confirmation mechanism. Never fabricate approval or retry an uncertain write."
	return result, data, nil
}
