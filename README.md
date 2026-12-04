# Douyin MCP

A self-hosted remote MCP server for one authenticated Douyin account, designed to connect multiple AI clients through a shared account policy.

## Architecture

- **One Douyin account, one business permission policy.** ChatGPT, Gemini, Claude, QwenWork, Doubao Work and other MCP clients do not receive separate business permissions.
- OAuth clients and static bearer tokens are connection credentials only. Revoking one connection does not change the account policy.
- OAuth-capable clients use OAuth 2.1 authorization code, PKCE S256 and Dynamic Client Registration.
- Clients that support a custom Authorization header can use a named static Bearer Token created in the owner console. The token is shown once and only its hash is stored.
- The account policy defaults to read-only. Write, AI-avatar and maintenance groups must be explicitly enabled by the account owner.
- Every external write still requires the separate one-time browser approval flow.

This deployment currently manages one Douyin account per server instance. Multi-account isolation (separate CLI auth directories and account selector) is a future extension.

## MCP transports

- Streamable HTTP: /mcp (preferred)
- Legacy HTTP+SSE: /sse (for clients that have not migrated to Streamable HTTP)

## Client compatibility

The server implements standard MCP transports and OAuth discovery. Actual compatibility still depends on each product/version and its available connection features.

- ChatGPT, Gemini, Claude, Cursor and Codex: use the remote MCP connection flow and OAuth where supported.
- QwenWork: its official connector supports Streamable HTTP / SSE and custom Authorization headers. Create a Bearer Token in /admin and configure Authorization: Bearer YOUR_TOKEN.
- Doubao Work: choose HTTP, set the /mcp URL and Authorization: Bearer YOUR_TOKEN. See https://cloud.baidu.com/doc/OCR/s/2mwn8vni7 for the documented custom connector workflow. WorkBuddy also supports the same header with Streamable HTTP or SSE. Actual Douyin MCP client tests are still required.

## Account permission groups

- read: account status, profile, works, search, comments/history queries
- write: comments, replies, video/image upload and publishing workflows
- avatar: AI avatar, high-code avatar and related upload workflows
- maintenance: official CLI version maintenance

Unknown tools fail closed. Enabling a permission group does not bypass per-operation browser approval for business writes.

## First-time setup

1. Copy .env.example to .env and set PUBLIC_BASE_URL to the public HTTPS origin.
2. Create the owner secret locally: mkdir -p secrets && openssl rand -hex 32 > secrets/owner_password && chmod 600 secrets/owner_password.
3. Ensure the external Docker network my-network exists.
4. Build and start: docker compose up -d --build.

Never commit .env, secrets/owner_password, database files, Douyin login credentials, bearer tokens, or runtime uploads.

## Runtime

- Compose file: compose.yaml
- Container: douyin-mcp
- Internal HTTP: http://douyin-mcp:8080
- External Docker network: existing my-network
- Persistent volume: douyin-mcp-data
- Public MCP endpoint: https://douyin-mcp.hcsi.cc/mcp

## Operations

    docker compose ps
    docker compose logs -f app
    docker compose restart app
    docker compose build
    docker compose up -d --no-deps app

Health endpoints: GET /healthz and GET /readyz.

## Existing phase-2 data migration

The account-scoped implementation intentionally does not inherit old per-OAuth-client permissions. When this version is eventually deployed, the new account policy starts read-only. Set the desired account permission groups once in /admin. Existing OAuth clients remain valid unless individually revoked; they all inherit the same account policy.

## Build verification

The Docker build runs gofmt, go test ./... and a static Linux AMD64 build. The official Douyin Open CLI is pinned to 1.0.7 and its SHA-256 is verified during image build.

OAuth authorization responses include RFC 9207 issuer identification. Confirmation tools check the stored operation's permission group again before execution; disabling avatar or maintenance cannot be bypassed by the generic confirmation tool.
