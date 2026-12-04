#!/usr/bin/env bash
# Run as a trusted host administrator, not from the MCP container.
set -Eeuo pipefail
cd "$(dirname "$0")/.."
version="${1:-}"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo 'Usage: update-cli.sh X.Y.Z'; exit 1; }
exec 9>/tmp/douyin-mcp-maintenance.lock
flock -n 9 || { echo 'Maintenance already running'; exit 1; }
base=https://lf-aihub.douyinpic.com/obj/developer/douyin-open-cli
latest=$(curl -fsSL --proto '=https' --proto-redir '=https' --max-time 20 https://open.douyin.com/api/douyin/v1/cli/version/ | python3 -c 'import json,sys;print(json.load(sys.stdin)["data"]["latest_version"])')
[[ "$version" == "$latest" ]] || { echo "Official latest is $latest; refusing different version"; exit 1; }
read -r -p "Rebuild and replace ONLY douyin-mcp with CLI $version? Type $version: " consent
[[ "$consent" == "$version" ]] || exit 1
tmp=$(mktemp -d)
old=$(docker inspect douyin-mcp --format '{{.Image}}')
docker image inspect "$old" >/dev/null 2>&1 || old=$(docker image inspect douyin-mcp:local --format '{{.Id}}')
docker image tag "$old" douyin-mcp:rollback
cp Dockerfile compose.yaml "$tmp/"
rollback=1
finish(){
 code=$?
 trap - EXIT
 if (( rollback )); then
  cp "$tmp/Dockerfile" "$tmp/compose.yaml" .
  docker image tag douyin-mcp:rollback douyin-mcp:local
  docker compose up -d --no-deps --no-build --force-recreate app || true
  echo 'Restored previous image and configuration; verify health.'
 fi
 rm -rf "$tmp"
 exit "$code"
}
trap finish EXIT
name="douyin-open-cli-$version-linux-amd64.tar.gz"
curl -fsSL --proto '=https' --proto-redir '=https' --max-time 30 "$base/SHA256SUMS-$version" >"$tmp/sums"
sha=$(awk -v name="$name" '$2==name {print $1}' "$tmp/sums")
[[ "$sha" =~ ^[a-fA-F0-9]{64}$ ]] || { echo 'Invalid or ambiguous official checksum'; exit 1; }
mkdir -p vendor-cli
curl -fsSL --proto '=https' --proto-redir '=https' --max-time 120 "$base/$name" -o "$tmp/$name"
printf '%s  %s\n' "$sha" "$tmp/$name" | sha256sum -c -
install -m 0644 "$tmp/$name" "vendor-cli/$name"
python3 - "$version" "$sha" <<'PY'
from pathlib import Path
import re,sys
v,h=sys.argv[1:]
for name in ('Dockerfile','compose.yaml'):
 p=Path(name); s=p.read_text()
 if name=='Dockerfile':
  s,n=re.subn(r'(?m)^ARG DOUYIN_CLI_VERSION=[^\n]+$',f'ARG DOUYIN_CLI_VERSION={v}',s);assert n==1
  s,n=re.subn(r'(?m)^ARG DOUYIN_CLI_SHA256=[^\n]+$',f'ARG DOUYIN_CLI_SHA256={h}',s);assert n==1
 else:
  s,n=re.subn(r'(?m)^(\s*DOUYIN_CLI_VERSION: )"[^"]+"$',rf'\g<1>"{v}"',s);assert n==1
  s,n=re.subn(r'(?m)^(\s*DOUYIN_CLI_SHA256: )"[^"]+"$',rf'\g<1>"{h}"',s);assert n==1
 p.write_text(s)
PY
docker compose config --quiet
docker compose build app
docker run --rm --network none --entrypoint /usr/local/bin/douyin-open-cli douyin-mcp:local --version | grep -Fx "douyin-open-cli version $version"
docker compose up -d --no-deps --no-build --force-recreate app
for i in $(seq 1 30); do
 if docker exec douyin-mcp /usr/local/bin/douyin-mcp healthcheck >/dev/null 2>&1 && curl -fsS --max-time 10 https://douyin-mcp.hcsi.cc/healthz >/dev/null; then
  rollback=0; echo "CLI $version deployed"; exit 0
 fi
 sleep 2
done
exit 1
