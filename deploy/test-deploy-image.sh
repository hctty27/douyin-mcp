#!/usr/bin/env bash
# Exercise deployment control flow without Docker, network access, or real data.
set -Eeuo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export MOCK_STATE="$tmp/state"
mkdir -p "$tmp/bin" "$MOCK_STATE"
export OLD="sha256:$(printf 'a%.0s' {1..64})"
export NEW="sha256:$(printf 'b%.0s' {1..64})"
export PATH="$tmp/bin:$PATH"
cat > "$tmp/bin/docker" <<'MOCK'
#!/usr/bin/env bash
set -eu
case "$1 $2" in
  'compose config') exit 0 ;;
  'inspect douyin-mcp') cat "$MOCK_STATE/running" ;;
  'image inspect')
    case "$3" in
      ghcr.io/*) if [[ "$*" == *RepoDigests* ]]; then echo "ghcr.io/hctty27/douyin-mcp@$NEW"; else echo "$NEW"; fi ;;
      douyin-mcp:rollback) cat "$MOCK_STATE/rollback" ;;
      *) exit 0 ;;
    esac ;;
  'pull --platform') [[ "${MOCK_PULL_FAIL:-0}" == 0 ]] ;;
  'run --rm') echo 'douyin-open-cli version 1.0.7' ;;
  'image tag')
    case "$4" in
      douyin-mcp:local) echo "$3" > "$MOCK_STATE/local" ;;
      douyin-mcp:rollback) echo "$3" > "$MOCK_STATE/rollback" ;;
      *) exit 3 ;;
    esac ;;
  'compose up') [[ "$*" == *'--no-deps --no-build --pull never --force-recreate app'* ]]; cp "$MOCK_STATE/local" "$MOCK_STATE/running" ;;
  'exec douyin-mcp') [[ "${MOCK_FAIL_NEW:-0}" == 0 || "$(cat "$MOCK_STATE/running")" != "$NEW" ]] ;;
  *) echo "Unexpected docker invocation: $*" >&2; exit 4 ;;
esac
MOCK
cat > "$tmp/bin/bash" <<'MOCK'
#!/bin/bash
if [[ "${1:-}" == "deploy/assemble-image.sh" ]]; then
  [[ "${2:-}" == ghcr.io/hctty27/douyin-mcp:* || "${2:-}" == ghcr.io/hctty27/douyin-mcp@sha256:* ]] || exit 4
  [[ "${MOCK_ASSEMBLE_FAIL:-0}" == 0 ]] || exit 1
  echo "$NEW"
else
  exec /bin/bash "$@"
fi
MOCK
printf '#!/bin/sh\nexit 0\n' > "$tmp/bin/curl"
printf '#!/bin/sh\nexit 0\n' > "$tmp/bin/sleep"
chmod +x "$tmp/bin/"*
echo "$OLD" > "$MOCK_STATE/running"
bash deploy/deploy-image.sh v0.1.0
[[ "$(cat "$MOCK_STATE/running")" == "$NEW" && "$(cat "$MOCK_STATE/rollback")" == "$OLD" ]]
bash deploy/deploy-image.sh --rollback
[[ "$(cat "$MOCK_STATE/running")" == "$OLD" ]]
if MOCK_FAIL_NEW=1 bash deploy/deploy-image.sh v0.1.1; then echo "Expected failure"; exit 1; fi
[[ "$(cat "$MOCK_STATE/running")" == "$OLD" ]]
if MOCK_PULL_FAIL=1 bash deploy/deploy-image.sh v0.1.1; then echo "Expected pull failure"; exit 1; fi
[[ "$(cat "$MOCK_STATE/running")" == "$OLD" ]]
if MOCK_ASSEMBLE_FAIL=1 bash deploy/deploy-image.sh v0.1.1; then echo "Expected assembly failure"; exit 1; fi
[[ "$(cat "$MOCK_STATE/running")" == "$OLD" ]]
if bash deploy/deploy-image.sh latest; then echo "Expected rejection"; exit 1; fi
if bash deploy/update-cli.sh 99.0.0; then echo 'Expected standalone update rejection'; exit 1; fi
if grep -Eq '^[[:space:]]*ARG DOUYIN_CLI_(VERSION|SHA256)' Dockerfile || grep -Eq '^[[:space:]]*DOUYIN_CLI_(VERSION|SHA256):' compose.yaml; then
  echo 'CLI pin must not be an overridable build argument' >&2; exit 1
fi
echo "Deployment, release pin and rollback control-flow tests passed"
