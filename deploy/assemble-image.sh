#!/usr/bin/env bash
# Install the pinned official CLI locally; never publish the assembled image.
set -Eeuo pipefail
ref="${1:?Usage: assemble-image.sh WRAPPER_IMAGE}"
id=$(docker image inspect "$ref" --format '{{.Id}}')
version=$(docker image inspect "$ref" --format '{{index .Config.Labels "io.douyin-mcp.cli.version"}}')
checksum=$(docker image inspect "$ref" --format '{{index .Config.Labels "io.douyin-mcp.cli.sha256"}}')
[[ "$id" =~ ^sha256:[a-f0-9]{64}$ && "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ && "$checksum" =~ ^[a-f0-9]{64}$ ]] || { echo "Invalid wrapper identity or pinned CLI metadata" >&2; exit 1; }
tmp=$(mktemp -d)
alias="douyin-mcp:wrapper-${id:7}"
image="douyin-mcp:assembled-${id:7}"
cleanup() {
  rm -rf "$tmp"
  docker image rm "$alias" >/dev/null 2>&1 || true
}
trap cleanup EXIT
docker image tag "$id" "$alias"
name="douyin-open-cli-$version-linux-amd64.tar.gz"
curl -fsSL --retry 3 --connect-timeout 15 --max-time 180 --proto '=https' --proto-redir '=https' "https://lf-aihub.douyinpic.com/obj/developer/douyin-open-cli/$name" -o "$tmp/archive.tar.gz"
printf '%s  %s\n' "$checksum" "$tmp/archive.tar.gz" | sha256sum -c - >&2
mkdir -p "$tmp/install"
tar -xzf "$tmp/archive.tar.gz" -C "$tmp/install" douyin-open-cli skills/douyin-open-cli
chmod 0755 "$tmp/install/douyin-open-cli"
rm "$tmp/archive.tar.gz"
cat > "$tmp/Dockerfile" <<'DOCKER'
ARG WRAPPER
FROM ${WRAPPER}
COPY --chown=10001:10001 install/douyin-open-cli /usr/local/bin/douyin-open-cli
COPY --chown=10001:10001 install/skills/douyin-open-cli /opt/douyin-open-cli/skills/douyin-open-cli
DOCKER
docker build --pull=false --network none --platform linux/amd64 --build-arg "WRAPPER=$alias" -t "$image" "$tmp" >&2
docker run --rm --network none --entrypoint /usr/local/bin/douyin-open-cli "$image" --version | grep -Fx "douyin-open-cli version $version" >&2
docker image inspect "$image" --format '{{.Id}}'
