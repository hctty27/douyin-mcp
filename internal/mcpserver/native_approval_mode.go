package mcpserver

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type nativeClientKey struct{}

// SetNativeApprovalOnly configures the server before it starts accepting
// requests. The exact OAuth registration IDs must be verified by the operator,
// not inferred from client-provided names or capability claims. An empty
// allowlist intentionally disables all native writes.
func (s *Server) SetNativeApprovalOnly(enabled bool, clientIDs string) {
	s.nativeOnly = enabled
	s.nativeClients = make(map[string]bool)
	for _, id := range strings.Split(clientIDs, ",") {
		if id = strings.TrimSpace(id); id != "" {
			s.nativeClients[id] = true
		}
	}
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
	if id == "" || !s.nativeClients[id] {
		return nil, nil, errors.New("verified native approval client required")
	}
	code, _ := data["confirmation_code"].(string)
	p, err := beginNativeApproval(s.DB, code, nativeOwner(s.UserID), id, time.Now())
	if err != nil {
		return nil, nil, err
	}
	delete(data, "approval_url")
	data["status"] = "native_approval_required"
	data["operation"] = p.Operation
	data["instructions"] = "Call douyin_confirm_write with the confirmation_code to request the user's native approval. Never fabricate a response or retry an uncertain write."
	return result, data, nil
}
