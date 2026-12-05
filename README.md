# Douyin MCP

A self-hosted multi-user remote MCP server. Each registered email account owns an independent Douyin workspace and can connect multiple AI clients.

## Architecture

- Users register and sign in with **email + password** at `/register` and `/login`. Email verification codes are intentionally not used in this first version.
- Passwords are stored as Argon2id hashes. Sessions use random opaque tokens in Secure, HttpOnly, SameSite cookies with CSRF protection.
- **Every email user has an isolated Douyin account workspace:** a separate official CLI auth directory, CLI home directory, state database, upload directory, pending approvals and audit history.
- OAuth Dynamic Client Registration identifies the AI application, while each OAuth authorization grant, access token and refresh token is bound to the specific signed-in user.
- Static Bearer Tokens are also user-scoped. A user can list and revoke only their own tokens and AI client connections.
- All users have access to the business tool groups for their own account. CLI version management is exclusively part of the GitHub release process; MCP exposes no CLI maintenance tools.
- Business write confirmation is delegated to trusted OAuth clients with explicit user consent at connection time.
- The legacy `/admin` console remains the platform-owner console. It is separate from ordinary email user accounts.

The email address is not verified. Users do not need mailbox access to register, but a mistyped address cannot be recovered through email. The first version does not include password reset or email change; users must retain their password. Registration and login have server-wide rate limits; additional edge abuse controls are recommended for public deployment.

## MCP transports

- Streamable HTTP: /mcp (the only supported MCP transport)
- Legacy HTTP+SSE clients must migrate to Streamable HTTP.

## Client compatibility

The server implements Streamable HTTP and OAuth discovery. Actual compatibility still depends on each product/version and its available connection features.

- ChatGPT, Gemini, Claude, Cursor and Codex: use the remote MCP connection flow and OAuth where supported.
- QwenWork: its official connector supports Streamable HTTP and custom Authorization headers. Create a Bearer Token in /account (or /admin for the legacy owner) and configure Authorization: Bearer YOUR_TOKEN.
- Doubao Work and other clients: use `/mcp` with a user-scoped Bearer Token only if that product/version supports remote MCP and custom Authorization headers. Actual client interoperability must be validated separately.

## CLI capability compatibility

The official CLI is pinned to 1.0.12. Its verified help advertises login/status/logout, own-video list/text/parse, favorites, and CLI maintenance only. Comment, publishing, search, other account/history queries and avatar commands are absent. At production startup the server discovers advertised commands from local `--help` output without credentials or business API calls; unavailable tools are removed from MCP discovery, and unavailable operations are rejected at preparation and execution, including old pending writes. CLI command presence is not proof of live API availability. Maintenance is deployment-only. OAuth client confirmation remains mandatory for supported writes (currently local logout); reconnect and explicitly delegate confirmation if a previous grant predates that requirement. No non-official fallback is used.

## Internal tool classifications

- read: account status, profile, works, search, comments/history queries
- write: comments, replies, video/image upload and publishing workflows
- avatar: AI avatar, high-code avatar and related upload workflows

Unknown tools fail closed. These internal classifications are not user-configurable. The OAuth grant and immutable operation checks still apply.

## First-time setup

1. Copy .env.example to .env and set PUBLIC_BASE_URL to the public HTTPS origin.
2. Create the platform-owner secret locally: mkdir -p secrets && openssl rand -hex 32 > secrets/owner_password && chmod 600 secrets/owner_password.
3. Ensure the external Docker network my-network exists.
4. Build and start: docker compose up -d --build.
5. Open `/register`, create an email account, then open `/account` to connect that user's own Douyin account and authorize a trusted AI connection.

Never commit .env, secrets/owner_password, database files, Douyin login credentials, bearer tokens, or runtime uploads.

## Runtime

- Compose file: compose.yaml
- Container: douyin-mcp
- Internal HTTP: http://douyin-mcp:8080
- External Docker network: existing my-network
- Persistent volume: douyin-mcp-data
- Global user/session/OAuth database: `/data/state.db`
- Per-user database: `/data/accounts/<user-id>/state.db`
- Per-user Douyin CLI credentials: `/data/douyin-auth/accounts/<user-id>/`
- Per-user CLI home and uploads: `/data/home/accounts/<user-id>/` and `/data/uploads/accounts/<user-id>/`
- User dashboard: `https://douyin-mcp.hcsi.cc/account`
- Public MCP endpoint: https://douyin-mcp.hcsi.cc/mcp

## Operations

    docker compose ps
    docker compose logs -f app
    docker compose restart app
    docker compose build
    docker compose up -d --no-deps app

Health endpoints: GET /healthz and GET /readyz.

## Existing data migration and multi-user upgrade

Existing production data is not automatically moved into a new email account. Legacy owner OAuth credentials and the original owner CLI workspace remain under the existing state database and directories. New email users receive new per-user databases and CLI directories; their Douyin credentials are established by signing in from `/account`. New OAuth authorization requires an authenticated email user. Back up the existing `douyin-mcp-data` volume before deploying this schema change.

## Build verification

The Docker build runs gofmt, go test ./... and a static Linux AMD64 build. The official Douyin Open CLI is pinned to 1.0.7 and its SHA-256 is verified during image build.

OAuth authorization responses include RFC 9207 issuer identification. Confirmation tools recheck the stored operation before execution; legacy CLI maintenance requests are rejected.

## GitHub-first releases (GHCR)

Development branches and pull requests run Go CI, Docker builds, an isolated image health check and mocked deployment/rollback tests. They never publish images or deploy servers.

After review, merge to main and confirm CI. A trusted maintainer can create a stable version tag on the current main commit (for example v0.2.0). The release workflow builds the Linux AMD64 application-only wrapper, assembles a local test image using the official pinned CLI downloaded directly from Douyin, starts it with synthetic credentials and no network, and publishes only the verified wrapper to ghcr.io/hctty27/douyin-mcp with version, full commit SHA and latest tags. Package visibility is managed separately from repository visibility. No official CLI files are published in the wrapper. No SSH secrets or production credentials belong in CI.

On the Hong Kong host, retain the existing .env, owner password, data volume and machine-id mount. Before upgrading across schema changes, stop only this service and make a consistent backup of its data volume; restart the existing service if the upgrade is deferred. Pull the approved repository revision without replacing ignored local files, authenticate to GHCR if the package is private (read:packages credential), and run:

    bash deploy/deploy-image.sh v0.2.0

Prefer a verified digest instead of a mutable tag in production:

    bash deploy/deploy-image.sh sha256:FULL_IMAGE_DIGEST

The deployment script pulls the verified wrapper before changing anything, downloads and verifies the official CLI directly from the official CDN, assembles a local Docker layer without recompiling Go, verifies the CLI version offline, retains the exact previous image under douyin-mcp:rollback and uses the existing Compose configuration and local image alias. It recreates only app and checks container identity, internal health and public HTTPS health. If the check fails it restores the previous image and checks health again. A failed rollback is explicitly reported. For manual rollback:

    bash deploy/deploy-image.sh --rollback

Do not use docker compose up --build for routine releases. CLI upgrades must be prepared in GitHub: update the single version/checksum pin in the Dockerfile cli-pin stage, adapt MCP code as needed, test and tag a new MCP release. Compose does not override the pin. The published wrapper records the exact pin in image labels; assembly consumes those labels, not the latest official version. The legacy deploy/update-cli.sh refuses all standalone upgrades, and MCP exposes neither update checks nor upgrade tools. The runtime CLI binary is root-owned and read-only; the official CLI may still perform its own built-in version check, which has no documented disable switch. Update warnings alone do not determine business success. No official binary is patched and no platform access controls are bypassed. A container rollback is not a database rollback; keep a verified data backup before migrations. It does not revert real Douyin operations. The scripts do not run any business calls. Set DOUYIN_MCP_VERIFY_URL to the correct HTTPS health endpoint for another deployment.

## Official CLI distribution safeguard

The official CLI archive is no longer tracked by new revisions. Docker builds download the pinned official artifact directly over HTTPS and verify its existing SHA-256 pin. The existing repository history still contains the initial archive; this change does not rewrite history. The GHCR release workflow publishes only the application-only wrapper, which has no official CLI files. On the deployment host, deploy/assemble-image.sh downloads the pinned archive directly from the official source, verifies it and creates the final local runtime image. Never push the assembled runtime image to GHCR.

An immutable prepared write is checked against the current account and operation restrictions inside the atomic execution claim transaction. HTTP acknowledgements are recorded as accepted rather than confirmed business success.

## Client-managed confirmation

Business writes use standard MCP write-tool annotations. The user explicitly delegates operation confirmation when authorizing a trusted OAuth client. Existing grants without this delegation and static API tokens cannot execute business writes. Reconnect once to authorize the new trust model. No provider-specific certificate, client allowlist, required Elicitation protocol version, new environment variable or per-tool permission setting is needed. The browser approval endpoint stays disabled (HTTP 410); QR login and local file upload remain separate flows.

Prepare an operation, display its exact summary, then invoke `douyin_confirm_write` with the returned code and unchanged summary only after the host obtains user approval. The server checks the authenticated OAuth grant, tenant and client binding, expiry, immutable operation and atomic one-time execution. The server cannot independently prove a human click: a client with delegated authorization can invoke the write tool without displaying confirmation. Only connect trusted clients that enforce user approval; revoke authorization if the client is not trustworthy. This is not a verified approval attestation. Legal agreement confirmation remains disabled.

The `douyin_approval_probe` remains available for harmless client compatibility testing. A successful diagnostic invocation does not prove human consent. Actual UI testing is necessary for each supported client. No real business writes are performed by automated tests.
