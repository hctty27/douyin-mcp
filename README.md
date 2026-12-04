# Douyin MCP

A self-hosted remote MCP server for Douyin account operations. The current repository snapshot is imported from the running single-account deployment; the OAuth bootstrap and redirect allowlist are still Gemini-oriented.

## Architecture status

The immediate target is a protocol-first service for MCP-compatible clients, including ChatGPT, Gemini, Claude, QwenWork, Doubao Work (subject to product/version compatibility verification), Cursor, Codex and other clients.

**Permission ownership is being redesigned around the Douyin account, not the AI client.** OAuth clients will represent connections/authentication only. All connected clients that operate on the same Douyin account will share that account's policy, while audit records will continue to identify the calling client.

The initial import below records the deployed baseline as-is. Its phase-2 permission implementation is still OAuth-client-scoped and Gemini-specific; it is not yet the final account-scoped design. Do not treat this snapshot as proof that every listed AI client is already compatible.

## First-release scope

- Douyin account authorization, status and profile
- Own video list, details, text and parse
- Search: comprehensive, video, image-text, users and image-based V3 search
- Comments: list, reply-list, create and reply
- History: video viewing, live viewing, comments and search words
- Upload video and cover image; publish videos
- User likes, favorites, mutual follows, following and follower count
- AI avatar and high-code avatar queries and approved writes are available.

## Security model

- OAuth 2.1 authorization code flow with S256 PKCE and Dynamic Client Registration.
- Redirect URIs are restricted to Gemini Google OAuth redirect hosts.
- Access and refresh tokens are stored as hashes; refresh tokens rotate on use.
- The Douyin CLI has a dedicated auth directory inside the persistent data volume.
- The owner password is mounted as a Docker secret and is never returned by an API.
- Every external write is staged first. The server returns a one-time approval URL; the owner must open it, inspect the exact operation and enter the server owner password. The MCP confirmation tool refuses to execute unless the approval page has changed the stored state to approved.
- A pending write can be executed once only. If a write times out or its outcome is uncertain, the server marks it outcome_unknown and will not retry automatically.
- No generic shell or arbitrary CLI execution tool is exposed.
- Temporary uploads use one-time links, 8 MiB chunks, resumable offsets, file signature validation and SHA-256. Video limit: 1 GiB; cover image limit: 25 MiB. V3 image search accepts at most 5 MiB.
- Upload tickets and files expire and are cleaned up periodically.

## Douyin authorization and MCP capability boundary

- Account login uses the official Douyin Open CLI 1.0.7 QR authorization flow and its default platform permission set.
- The official CLI may request AI-avatar-related platform scopes. This is accepted for the CLI login flow; it does not mean the MCP server exposes those capabilities.
- The MCP server has an explicit tool allowlist, including six avatar queries and a CLI version check. There is no generic shell or arbitrary CLI execution tool.
- Automated MCP tool-list tests require the new read-only tools and reject generic command execution. Avatar mutations require browser approval. CLI maintenance uses an owner-approved plan and a host administrator running deploy/update-cli.sh; there is no Docker socket or generic shell tool.
- Every external write remains staged and requires the separate owner approval flow.

## Runtime

- Host path: `/home/project/douyin-mcp`
- Compose file: `compose.yaml`
- Container: `douyin-mcp`
- Image: `douyin-mcp:local`
- Internal HTTP: `http://douyin-mcp:8080`
- External Docker network: existing `my-network`
- Persistent volume: `douyin-mcp-data`
- Public endpoint: `https://douyin-mcp.hcsi.cc/mcp`
- No host port is published. The container is attached only to the existing Docker network.

## First-time setup

1. Copy .env.example to .env and set PUBLIC_BASE_URL to the public HTTPS URL.
2. Create the owner secret locally on the server: mkdir -p secrets && openssl rand -hex 32 > secrets/owner_password && chmod 600 secrets/owner_password.
3. Ensure the external Docker network my-network exists.
4. Build and start with docker compose up -d --build.

Never commit .env, secrets/owner_password, database files, Douyin login credentials, or runtime uploads.

## Operations

```bash
cd /home/project/douyin-mcp
docker compose ps
docker compose logs -f app
docker compose restart app
docker compose build
docker compose up -d --no-deps app
```

Health endpoints:

- `GET /healthz`
- `GET /readyz`

The server owner password is stored in `secrets/owner_password`. Read it directly on the server when completing Gemini OAuth or approving a write; do not paste it into Gemini chat.

## Cloudflare / HTTPS status

The app is healthy on the private Docker network. The public endpoint https://douyin-mcp.hcsi.cc is active over HTTPS and is checked during deployment. Existing Cloudflare Tunnel routes and other services are not modified by routine application updates.

## Build verification

The Docker build runs `gofmt`, `go test ./...` and a static Linux AMD64 build. The official Douyin Open CLI is pinned to 1.0.7 and its SHA-256 is checked during the image build.

## Private web QR login

Call douyin_auth_login_begin and open the returned login_url. Enter the owner password on the HTTPS page, scan the official QR with Douyin and click the confirmation button. Polling is serial and starts only after that confirmation. The temporary link is in-memory, bound to one browser, expires within five minutes or at the official QR expiration, and is invalidated on success or restart. The MCP login-complete tool now checks local status. No QR or owner password is returned in MCP results.

## Avatar and CLI maintenance

Use douyin_prepare_avatar_write with a supported operation and its typed parameters; then approve the exact summary in the private browser and call douyin_confirm_write. New avatar approvals and prerequisite receipts are valid only within the same server/account session. The audio and ZIP upload tools create private temporary links (8/20 MiB). Agreement confirmation requires an actual official AGREEMENT_REQUIRED response and explicit browser consent. High-code publishing uses the fresh completed upload receipt, not an arbitrary URL. New CLI 1.0.7 adds avatar comment replies and AI chat message sending; both need approval. CLI updates use douyin_self_update_check and douyin_prepare_cli_update. After approval, the host admin runs the returned command; the script checks the official release, checksum, builds and tests, and rolls back on failed startup. It does not expose host execution to Gemini.

## Existing phase-2 implementation (transition baseline)

The current owner console at /admin manages dynamic OAuth clients independently. This is a transitional implementation and will be refactored to account-scoped permissions:

- Newly registered clients start with the read permission only.
- Tool groups are read, write, avatar, and maintenance.
- Existing clients created before this permission field was introduced retain legacy access until the owner explicitly saves a permission policy.
- Revoking a client marks it disabled and atomically removes its access tokens, refresh tokens, authorization codes, and pending authorization requests.
- Tool calls outside a client's allowed groups are rejected at the HTTP boundary with a permission error. Tools remain visible in the shared tool catalogue; authorization is enforced when a tool is called.
- The /admin/audit page shows the latest 100 tool calls. Audit records retain tool name, client label, permission group, timestamp, HTTP outcome and duration only. Tool arguments, message content, bearer tokens and network addresses are not stored.
- Audit records expire after 30 days and the bucket is capped at 10,000 records.

The current OAuth redirect URI validator only accepts Gemini Google OAuth redirect hosts. Generic client redirect support, OAuth interoperability, and account-level permission migration are not yet implemented.
