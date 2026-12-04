#!/usr/bin/env bash
# Run only as a trusted host administrator, from the checked-out deployment repository.
set -Eeuo pipefail
cd "$(dirname "$0")/.."
target="${1:-}"
registry=ghcr.io/hctty27/douyin-mcp
local_image=douyin-mcp:local
rollback_image=douyin-mcp:rollback
verify_url="${DOUYIN_MCP_VERIFY_URL:-https://douyin-mcp.hcsi.cc/healthz}"
usage() {
  echo "Usage: bash deploy/deploy-image.sh vX.Y.Z | sha256:DIGEST | --rollback" >&2
  exit 2
}
[[ $# == 1 ]] || usage
if [[ "$target" != --rollback && ! "$target" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ && ! "$target" =~ ^sha256:[a-f0-9]{64}$ ]]; then
  usage
fi
# Share the existing CLI maintenance lock; never allow concurrent maintenance.
exec 9>/tmp/douyin-mcp-maintenance.lock
flock -n 9 || { echo "Maintenance already running" >&2; exit 1; }
docker compose config --quiet
old=$(docker inspect douyin-mcp --format '{{.Image}}')
docker image inspect "$old" >/dev/null
if [[ "$target" == --rollback ]]; then
  new=$(docker image inspect "$rollback_image" --format '{{.Id}}')
else
  ref="$registry:$target"
  if [[ "$target" == sha256:* ]]; then ref="$registry@$target"; fi
  docker pull --platform linux/amd64 "$ref"
  new=$(docker image inspect "$ref" --format '{{.Id}}')
  echo "Pulled immutable digest:"
  docker image inspect "$ref" --format '{{range .RepoDigests}}{{println .}}{{end}}'
fi
[[ "$new" =~ ^sha256:[a-f0-9]{64}$ && "$old" =~ ^sha256:[a-f0-9]{64}$ ]] || exit 1
if [[ "$new" == "$old" ]]; then
  echo "Requested image is already running"
  exit 0
fi
# Verify the exact image without mounting production data or making a Douyin request.
docker run --rm --network none --entrypoint /usr/local/bin/douyin-open-cli "$new" --version
docker image tag "$old" "$rollback_image"
verify() {
  local expected="$1"
  for i in $(seq 1 30); do
    if [[ "$(docker inspect douyin-mcp --format '{{.Image}}' 2>/dev/null)" == "$expected" ]] &&
      docker exec douyin-mcp /usr/local/bin/douyin-mcp healthcheck >/dev/null 2>&1 &&
      curl -fsS --proto '=https' --max-time 5 "$verify_url" >/dev/null; then
      return 0
    fi
    sleep 2
  done
  return 1
}
restore() {
  local status=$?
  trap - EXIT
  trap '' INT TERM
  if (( status != 0 )); then
    echo "Deployment failed; restoring previous image $old" >&2
    if docker image tag "$old" "$local_image" &&
      docker compose up -d --no-deps --no-build --pull never --force-recreate app &&
      verify "$old"; then
      echo "Previous image restored and healthy" >&2
    else
      echo "ROLLBACK FAILED: retained image $rollback_image; administrator intervention required" >&2
    fi
  fi
  exit "$status"
}
trap restore EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
docker image tag "$new" "$local_image"
docker compose up -d --no-deps --no-build --pull never --force-recreate app
verify "$new"
trap - EXIT INT TERM
echo "Deployment healthy: $new"
echo "Previous image retained as $rollback_image"
