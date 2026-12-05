#!/usr/bin/env bash
set -Eeuo pipefail
image="${1:?Usage: smoke-image.sh IMAGE}"
name="douyin-mcp-smoke-$$"
tmp=$(mktemp -d)
cleanup() {
  docker rm -f "$name" >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT
# Synthetic fixture only; never mount production secrets, data, or networks.
printf '%s\n' 'ci-only-not-a-production-password' > "$tmp/owner_password"
chmod 0444 "$tmp/owner_password"
version=$(docker image inspect "$image" --format '{{index .Config.Labels "io.douyin-mcp.cli.version"}}')
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]
docker run --rm --network none --entrypoint /usr/local/bin/douyin-open-cli "$image" --version | grep -Fx "douyin-open-cli version $version"
docker run -d --name "$name" --network none --read-only --cap-drop ALL \
  --security-opt no-new-privileges --user 10001:10001 \
  --tmpfs /data:rw,nosuid,nodev,uid=10001,gid=10001,mode=0700 \
  --tmpfs /tmp:rw,noexec,nosuid,nodev,mode=1777 \
  --mount "type=bind,source=$tmp/owner_password,target=/run/secrets/owner_password,readonly" \
  "$image"
docker exec "$name" /bin/sh -c 'test "$(stat -c "%u:%g:%a" /usr/local/bin/douyin-open-cli)" = "0:0:555" && test ! -w /usr/local/bin/douyin-open-cli && test ! -w /opt/douyin-open-cli/skills/douyin-open-cli'
for i in $(seq 1 20); do
  if docker exec "$name" /usr/local/bin/douyin-mcp healthcheck; then
    echo "Isolated image health check passed"
    exit 0
  fi
  sleep 1
done
docker logs "$name"
exit 1
