package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestNativeApprovalTransportProbe exercises SDK-level form elicitation over
// the same stateless JSON HTTP transport as production. This is a protocol
// compatibility probe only: it never touches Douyin, tenant data or the
// existing approval gate. A mock client response is not proof of real human
// consent, nor does this test validate a third-party AI host.
func TestNativeApprovalTransportProbe(t *testing.T) {
	for _, tc := range []struct {
		name           string
		action         string
		confirmed      bool
		wantExecutions int32
	}{
		{name: "accept", action: "accept", confirmed: true, wantExecutions: 1},
		{name: "accept_without_confirmation", action: "accept"},
		{name: "decline", action: "decline"},
		{name: "cancel", action: "cancel"},
		{name: "unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var executions atomic.Int32
			s := mcp.NewServer(&mcp.Implementation{Name: "approval-probe", Version: "1"}, nil)
			mcp.AddTool(s, &mcp.Tool{Name: "probe_write"}, func(_ context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
				if len(req.Params.InputResponses) == 0 {
					return &mcp.CallToolResult{
						InputRequests: mcp.InputRequestMap{
							"approval": &mcp.ElicitParams{
								Message: "Approve this simulated operation? No real data will be changed.",
								RequestedSchema: &jsonschema.Schema{
									Type: "object",
									Properties: map[string]*jsonschema.Schema{
										"confirmed": {Type: "boolean"},
									},
									Required: []string{"confirmed"},
								},
							},
						},
						RequestState: "transport-probe-only",
					}, nil, nil
				}
				approval, ok := req.Params.InputResponses["approval"].(*mcp.ElicitResult)
				if ok && approval != nil && approval.Action == "accept" {
					if confirmed, ok := approval.Content["confirmed"].(bool); ok && confirmed {
						executions.Add(1)
						return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "simulated execution"}}}, nil, nil
					}
				}
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "not approved"}}}, nil, nil
			})
			h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
			httpServer := httptest.NewServer(h)
			defer httpServer.Close()
			opts := &mcp.ClientOptions{}
			if tc.action != "" {
				opts.ElicitationHandler = func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
					res := &mcp.ElicitResult{Action: tc.action}
					if tc.action == "accept" {
						res.Content = map[string]any{"confirmed": tc.confirmed}
					}
					return res, nil
				}
			}
			client := mcp.NewClient(&mcp.Implementation{Name: "probe-client", Version: "1"}, opts)
			session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: httpServer.URL}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "probe_write", Arguments: map[string]any{}})
			if tc.action == "accept" && tc.confirmed && (err != nil || result == nil || result.IsError) {
				t.Fatalf("native approval transport did not complete: result=%v, err=%v", result, err)
			}
			if got := executions.Load(); got != tc.wantExecutions {
				t.Fatalf("simulated executions = %d, want %d (result=%v, err=%v)", got, tc.wantExecutions, result, err)
			}
		})
	}
}
