#!/usr/bin/env bash
# End-to-end smoke of the deployed stack: build, pair, install open-webui
# through the hub, use one ticket and its cookie, then one echo chat turn over
# the events WebSocket. Requires Linux, Docker and free 8096/9451-9499.
set -euo pipefail

HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
API=http://127.0.0.1:8096
SRV=/srv/yuntun-lite
JAR=$(mktemp)
TJAR=$(mktemp)

log() { printf '==> %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

[ "$(uname -s)" = Linux ] || die "Linux only"
command -v docker >/dev/null 2>&1 || die "docker is required"
docker info >/dev/null 2>&1 || die "docker daemon unreachable"
command -v curl >/dev/null 2>&1 || die "curl is required"
command -v jq >/dev/null 2>&1 || die "jq is required"
command -v python3 >/dev/null 2>&1 || die "python3 is required"
docker compose version >/dev/null 2>&1 || die "the docker compose plugin is required"

if [ "$(id -u)" -eq 0 ]; then
  SUDO=()
elif command -v sudo >/dev/null 2>&1; then
  SUDO=(sudo)
else
  die "run as root, or install sudo"
fi
run() { "${SUDO[@]}" "$@"; }

cleanup() {
  local rc=$?
  if [ "$rc" -ne 0 ]; then
    run docker compose -f "$HERE/compose.yaml" logs --tail 100 hub >&2 || true
  fi
  [[ -n "${KEEP:-}" ]] || run docker compose -f "$HERE/compose.yaml" down -v >/dev/null 2>&1 || true
  [[ -n "${KEEP:-}" ]] || run docker compose -p yuntun-open-webui -f "$SRV/apps/open-webui/compose.yaml" down -v >/dev/null 2>&1 || true
  rm -f "$JAR" "$TJAR"
}
trap cleanup EXIT

code="E2E-$(head -c 4 /dev/urandom | od -An -tx1 | tr -d ' \n')"
log "pairing code $code"
run docker compose -p yuntun-open-webui -f "$SRV/apps/open-webui/compose.yaml" down -v >/dev/null 2>&1 || true
run docker compose -f "$HERE/compose.yaml" down -v >/dev/null 2>&1 || true
run find "$SRV/data" "$SRV/apps" -mindepth 1 -maxdepth 1 ! -name codex -exec rm -rf {} +
run install -d -m 0750 -o 10001 -g 10001 "$SRV" "$SRV/data" "$SRV/data/codex" "$SRV/apps"
umask 077
{
  echo "YUNTUN_PAIRING_CODE=$code"
  echo "YUNTUN_COOKIE_SECURE=0"
  echo "YUNTUN_AGENT_PROVIDER=echo"
  echo "YUNTUN_PUBLIC_BASE=$API"
  echo "DOCKER_GID=$(stat -c %g /var/run/docker.sock)"
} >"$HERE/.env"

log "building and starting"
run docker compose -f "$HERE/compose.yaml" up -d --build

log "waiting for /api/status"
for _ in $(seq 1 60); do
  if curl --noproxy '*' -fsS "$API/api/status" >/dev/null 2>&1; then break; fi
  sleep 2
done
curl --noproxy '*' -fsS "$API/api/status" | jq -e '.paired == false' >/dev/null

log "pairing"
curl --noproxy '*' -fsS -c "$JAR" -X POST "$API/api/pair" -H "Origin: $API" \
  -H 'Content-Type: application/json' -d "{\"code\":\"$code\",\"name\":\"e2e\"}" |
  jq -e '.ok == true' >/dev/null
curl --noproxy '*' -fsS -b "$JAR" "$API/api/status" | jq -e '.paired == true' >/dev/null

log "installing open-webui (pulls its image)"
curl --noproxy '*' -fsS --max-time 900 -b "$JAR" -X POST -H "Origin: $API" \
  "$API/api/apps/open-webui/install" -H 'Content-Type: application/json' -d '{}' >/tmp/e2e-install.json ||
  { run docker compose -f "$HERE/compose.yaml" logs --tail 80 hub >&2; cat /tmp/e2e-install.json >&2; die "install failed"; }
jq -e '.ok == true' /tmp/e2e-install.json >/dev/null

proxy_url=$(jq -r .url /tmp/e2e-install.json)
port=$(jq -r .port /tmp/e2e-install.json)
log "waiting for $proxy_url/health"
for _ in $(seq 1 150); do
  if curl --noproxy '*' -fsS -b "$JAR" "http://127.0.0.1:$port/health" >/dev/null 2>&1; then break; fi
  sleep 2
done
curl --noproxy '*' -fsS -b "$JAR" "http://127.0.0.1:$port/health" >/dev/null

log "ticket"
ticket_url=$(curl --noproxy '*' -fsS -b "$JAR" -X POST -H "Origin: $API" "$API/api/apps/open-webui/ticket" | jq -r .url)
[ "${ticket_url#http}" != "$ticket_url" ] || die "ticket url is not absolute: $ticket_url"
proxy_origin=$(printf '%s' "$ticket_url" | sed -E 's#^(https?://[^/]+).*#\1#')
status=$(curl --noproxy '*' -sS -c "$TJAR" -o /dev/null -w '%{http_code}' "$ticket_url")
[ "$status" = 302 ] || die "ticket url answered $status, want 302 with the cookie"
status=$(curl --noproxy '*' -sSI -o /dev/null -w '%{http_code}' "$proxy_origin/")
[ "$status" = 302 ] || die "unauthenticated proxy hit answered $status, want 302"
# The first ticket hit left tk_<id>; that cookie alone must pass now.
status=$(curl --noproxy '*' -sS -b "$TJAR" -o /dev/null -w '%{http_code}' "$proxy_origin/")
[ "$status" = 200 ] || die "ticket cookie hit answered $status, want 200"

log "chat echo over websocket"
yuntun_sid=$(sed -n 's/.*[[:space:]]yuntun_sid[[:space:]]\(.*\)$/\1/p' "$JAR" | tail -1)
[ -n "$yuntun_sid" ] || die "no yuntun_sid cookie in jar"
python3 "$HERE/e2e_ws.py" "$API" "yuntun_sid=$yuntun_sid"

log "e2e passed"
