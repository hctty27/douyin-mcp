# Douyin MCP

A self-hosted multi-user remote MCP server. Each registered email account owns an independent Douyin workspace and can connect multiple AI clients.

## Architecture

- Users register and sign in with **email + password** at `/register` and `/login`. Email verification codes are intentionally not used in this first version.
- Passwords are stored as Argon2id hashes. Sessions use random opaque tokens in Secure, HttpOnly, SameSite cookies with CSRF protection.
- **Every email user has an isolated Douyin account workspace:** a separate official CLI auth directory, CLI home directory, state database, upload directory, pending approvals and audit history.
- OAuth Dynamic Client Registration identifies the AI application, while each OAuth authorization grant, access token and refresh token is bound to the specific signed-in user.
- Static Bearer Tokens are also user-scoped. A user can list and revoke only their own tokens and AI client connections.
- Every user has an independent permission policy. Read-only is the default. Users may enable write and AI-avatar groups; CLI maintenance is restricted to the administrator workspace.
- Every external write still requires a separate one-time browser approval. The approval page requires the same email account that owns the pending operation.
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

## Account permission groups

- read: account status, profile, works, search, comments/history queries
- write: comments, replies, video/image upload and publishing workflows
- avatar: AI avatar, high-code avatar and related upload workflows
- maintenance: official CLI version maintenance (administrator-only)

Unknown tools fail closed. Enabling a permission group does not bypass per-operation browser approval for business writes. User permission policies are keyed by the internal user ID, not by the AI client.

## First-time setup

1. Copy .env.example to .env and set PUBLIC_BASE_URL to the public HTTPS origin.
2. Create the platform-owner secret locally: mkdir -p secrets && openssl rand -hex 32 > secrets/owner_password && chmod 600 secrets/owner_password.
3. Ensure the external Docker network my-network exists.
4. Build and start: docker compose up -d --build.
5. Open `/register`, create an email account, then open `/account` to connect that user's own Douyin account and configure permissions.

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

OAuth authorization responses include RFC 9207 issuer identification. Confirmation tools check the stored operation's permission group again before execution; disabling avatar or maintenance cannot be bypassed by the generic confirmation tool.

## GitHub-first releases (GHCR)

Development branches and pull requests run Go CI, Docker builds, an isolated image health check and mocked deployment/rollback tests. They never publish images or deploy servers.

After review, merge to main and confirm CI. A trusted maintainer can create a stable version tag on the current main commit (for example v0.2.0). The release workflow builds the Linux AMD64 application-only wrapper, assembles a local test image using the official pinned CLI downloaded directly from Douyin, starts it with synthetic credentials and no network, and publishes only the verified wrapper to ghcr.io/hctty27/douyin-mcp with version, full commit SHA and latest tags. Package visibility is managed separately from repository visibility. No official CLI files are published in the wrapper. No SSH secrets or production credentials belong in CI.

On the Hong Kong host, retain the existing .env, owner password, data volume and machine-id mount. Before upgrading across schema changes, stop only this service and make a consistent backup of its data volume; restart the existing service if the upgrade is deferred. Pull the approved repository revision without replacing ignored local files, authenticate to GHCR if the package is private (read:packages credential), and run:

    bash deploy/deploy-image.sh v0.2.0

Prefer a verified digest instead of a mutable tag in production:

    bash deploy/deploy-image.sh sha256:FULL_IMAGE_DIGEST

The deployment script pulls the verified wrapper before changing anything, downloads and verifies the official CLI directly from the official CDN, assembles a local Docker layer without recompiling Go, verifies the CLI version offline, retains the exact previous image under douyin-mcp:rollback and uses the existing Compose configuration and local image alias. It recreates only app and checks container identity, internal health and public HTTPS health. If the check fails it restores the previous image and checks health again. A failed rollback is explicitly reported. For manual rollback:

    bash deploy/deploy-image.sh --rollback

Do not use docker compose up --build for routine releases. CLI upgrades must be prepared in GitHub: update the single version/checksum pin in the Dockerfile cli-pin stage, adapt MCP code as needed, test and tag a new MCP release. Compose does not override the pin. The published wrapper records the exact pin in image labels; assembly consumes those labels, not the latest official version. The legacy deploy/update-cli.sh refuses all standalone upgrades, and the existing MCP maintenance tool reports mcp_release_required instead of issuing an installation command. A container rollback is not a database rollback; keep a verified data backup before migrations. It does not revert real Douyin operations. The scripts do not run any business calls. Set DOUYIN_MCP_VERIFY_URL to the correct HTTPS health endpoint for another deployment.

## Official CLI distribution safeguard

The official CLI archive is no longer tracked by new revisions. Docker builds download the pinned official artifact directly over HTTPS and verify its existing SHA-256 pin. The existing repository history still contains the initial archive; this change does not rewrite history. The GHCR release workflow publishes only the application-only wrapper, which has no official CLI files. On the deployment host, deploy/assemble-image.sh downloads the pinned archive directly from the official source, verifies it and creates the final local runtime image. Never push the assembled runtime image to GHCR.

An approved write is also checked against the current account policy inside the atomic execution claim transaction. Policy changes do not cancel a write that has already been claimed. HTTP acknowledgements are recorded as accepted rather than confirmed business success.

## Native-only approval (development)

Business writes use native MCP form approval only; the production server has no mode-switch environment variable or manually maintained OAuth client ID list. The old browser approval route returns HTTP 410. Login and local media-transfer links are unchanged.

The server requires authenticated OAuth, per-request MCP 2026-07-28 form capability, independently verified host identity, immutable operation binding and atomic claim. A claimed capability, client name, redirect domain or API token alone cannot establish trusted host identity. The current development branch has no production host-verification adapter wired: external business writes fail closed until a verified transport/provider integration is available. Mock host tests do not prove human consent in real clients. Do not deploy until real-host support and platform restrictions have been validated. Legal agreement confirmation remains disabled pending verification.

All authenticated users have access to every business tool group for their own Douyin account. There are no user or administrator tool-permission settings; existing legacy policy values do not affect native business access. Business writes still require verified native consent, and host maintenance remains administrator-only. Client-side limitations and legal agreement restrictions remain in effect.

### Standard client confirmation check

Use the existing `douyin_approval_probe` only when the user explicitly requests a compatibility test. With no arguments (or `test_form=false`), it records a local diagnostic event and advertises a non-read-only, non-destructive tool annotation so the host can present its normal confirmation UI. Check whether the actual client prompts before calling the tool. A successful call does not prove that a human approved it. With `test_form=true`, the same tool additionally checks MCP form elicitation when supported.

No new environment variables, provider-specific client registration, or permission settings are introduced. The diagnostic never calls Douyin or grants business-write access. Authentication, account isolation, parameter checks, and the existing fail-closed write gate remain in place until a trustworthy approval path is demonstrated. Do not treat tool annotations, a client name, or a successful diagnostic call as authorization.

See https://developers.openai.com/plugins/reference and https://developers.openai.com/plugins/plan/tools for tool annotation semantics.
