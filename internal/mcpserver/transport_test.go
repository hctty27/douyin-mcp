package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hctty27/douyin-mcp/internal/oauth"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type testBearerTransport struct {
	token string
}

func (b testBearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	req := r.Clone(r.Context())
	req.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(req)
}

func TestAuthenticatedMCPTransports(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "streamable-http"
		if legacy {
			name = "legacy-sse"
		}
		t.Run(name, func(t *testing.T) {
			app, _ := newAvatarTest(t)
			authServer := oauth.New(app.DB, app.BaseURL, app.OwnerPassword)
			token, tokenInfo, err := authServer.CreateAPIToken(name, 24*time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			server := app.Build()
			getServer := func(*http.Request) *mcp.Server { return server }
			var handler http.Handler = mcp.NewStreamableHTTPHandler(getServer, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
			if legacy {
				handler = mcp.NewSSEHandler(getServer, nil)
			}
			handler = auth.RequireBearerToken(authServer.VerifyBearerToken, &auth.RequireBearerTokenOptions{Scopes: []string{"mcp"}})(app.AuditHandler(authServer, handler))
			httpServer := httptest.NewServer(handler)
			defer httpServer.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			client := mcp.NewClient(&mcp.Implementation{Name: name, Version: "1.0"}, nil)
			httpClient := &http.Client{Transport: testBearerTransport{token: token}}
			var transport mcp.Transport = &mcp.StreamableClientTransport{Endpoint: httpServer.URL, HTTPClient: httpClient}
			if legacy {
				transport = &mcp.SSEClientTransport{Endpoint: httpServer.URL, HTTPClient: httpClient}
			}
			session, err := client.Connect(ctx, transport, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			list, err := session.ListTools(ctx, nil)
			if err != nil || list == nil || len(list.Tools) != 41 {
				t.Fatalf("tool discovery failed: %v", err)
			}
			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "douyin_user_profile", Arguments: map[string]any{}})
			if err != nil || result == nil || result.IsError {
				t.Fatalf("mock read call failed: %v", err)
			}
			if err := authServer.RevokeAPIToken(tokenInfo.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := session.ListTools(ctx, nil); err == nil {
				t.Fatal("revoked connection still allowed discovery")
			}
		})
	}
}
