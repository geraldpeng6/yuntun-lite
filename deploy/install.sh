#!/usr/bin/env bash
# Installs yuntun-lite on one Linux host reached over Tailscale.
# Idempotent: safe to re-run. Existing .env values are kept.
set -euo pipefail

SRV=/srv/yuntun-lite
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
APP_UID=10001
APP_GID=10001
HUB_PORT=8096
PUBLIC_PORT=9443
PROXY_FIRST=9451
PROXY_LAST=9499

log() { printf '==> %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

[ "$(uname -s)" = Linux ] || die "Linux only"

if [ "$(id -u)" -eq 0 ]; then
  SUDO=()
elif command -v sudo >/dev/null 2>&1; then
  SUDO=(sudo)
else
  die "run as root, or install sudo"
fi

run() { "${SUDO[@]}" "$@"; }

command -v docker >/dev/null 2>&1 || die "docker is required"
docker info >/dev/null 2>&1 || die "docker daemon unreachable (start it, or add $USER to the docker group)"
docker compose version >/dev/null 2>&1 || die "the docker compose plugin is required"
command -v tailscale >/dev/null 2>&1 || die "tailscale is required"
command -v jq >/dev/null 2>&1 || die "jq is required"
command -v curl >/dev/null 2>&1 || die "curl is required"

TS_JSON=$(tailscale status --json 2>/dev/null) || die "tailscale status failed; is tailscaled running?"
[ "$(jq -r '.BackendState // empty' <<<"$TS_JSON")" = "Running" ] || die "tailscale is not up (tailscale up)"
TL_HOST=$(jq -r '.Self.DNSName // empty' <<<"$TS_JSON" | sed 's/\.$//')
[ -n "$TL_HOST" ] || die "tailscale has no DNS name; enable MagicDNS (tailscale up --accept-dns)"
PUBLIC_BASE="https://$TL_HOST:$PUBLIC_PORT"

log "creating $SRV (owner $APP_UID, mode 0750)"
run install -d -m 0750 -o "$APP_UID" -g "$APP_GID" \
  "$SRV" "$SRV/data" "$SRV/data/codex" "$SRV/apps"

DOCKER_GID=$(stat -c %g /var/run/docker.sock)
[ -n "$DOCKER_GID" ] || die "cannot read the docker socket group"

ENV_FILE="$HERE/.env"
if [ ! -f "$ENV_FILE" ]; then
  umask 077
  : >"$ENV_FILE"
fi
chmod 600 "$ENV_FILE"

# set_env KEY VALUE: writes the key only when it is not there yet.
set_env() {
  local key=$1 value=$2
  grep -q "^$key=" "$ENV_FILE" || printf '%s=%s\n' "$key" "$value" >>"$ENV_FILE"
}

new_code() {
  head -c 32 /dev/urandom | base32 | tr -d '=' | sed 's/^\(....\)\(....\).*/\1-\2/'
}

# ensure_pairing_code FILE: prints the file's pairing code, generating one when
# the key is missing or (as in .env.example) present but empty.
ensure_pairing_code() {
  local file=$1 code
  code=$(sed -n 's/^YUNTUN_PAIRING_CODE=//p' "$file" | tail -1)
  if [ -n "$code" ]; then
    printf '%s\n' "$code"
    return
  fi
  code=$(new_code)
  if grep -q '^YUNTUN_PAIRING_CODE=' "$file"; then
    sed -i "s|^YUNTUN_PAIRING_CODE=.*|YUNTUN_PAIRING_CODE=$code|" "$file"
  else
    printf 'YUNTUN_PAIRING_CODE=%s\n' "$code" >>"$file"
  fi
  printf '%s\n' "$code"
}

set_env YUNTUN_COOKIE_SECURE 1
set_env YUNTUN_AGENT_PROVIDER "${YUNTUN_AGENT_PROVIDER:-openai}"
set_env YUNTUN_EXECUTOR auto
set_env YUNTUN_PUBLIC_BASE "$PUBLIC_BASE"
set_env DOCKER_GID "$DOCKER_GID"

CODE=$(ensure_pairing_code "$ENV_FILE")

# Tailscale rides its own interface; ufw must let it through when active.
if command -v ufw >/dev/null 2>&1 && run ufw status 2>/dev/null | grep -q 'Status: active'; then
  log "opening $PUBLIC_PORT and $PROXY_FIRST-$PROXY_LAST in ufw"
  run ufw allow "$PUBLIC_PORT/tcp" >/dev/null || log "ufw rule skipped"
  run ufw allow "$PROXY_FIRST:$PROXY_LAST/tcp" >/dev/null || log "ufw rule skipped"
fi

log "building and starting the hub"
cd "$HERE"
run docker compose up -d --build

log "waiting for health"
for _ in $(seq 1 45); do
  if curl --noproxy '*' -fsS "http://127.0.0.1:$HUB_PORT/api/status" >/dev/null 2>&1; then
    break
  fi
  sleep 2
done
curl --noproxy '*' -fsS "http://127.0.0.1:$HUB_PORT/api/status" >/dev/null 2>&1 || {
  run docker compose logs --tail 40 hub >&2 || true
  die "hub did not become healthy; see the log above"
}

log "publishing the hub and app ports on the tailnet (HTTPS)"
run tailscale serve --bg "--https=$PUBLIC_PORT" "http://127.0.0.1:$HUB_PORT" >/dev/null
for port in $(seq "$PROXY_FIRST" "$PROXY_LAST"); do
  run tailscale serve --bg "--https=$port" "http://127.0.0.1:$port" >/dev/null
done

log "hub: $PUBLIC_BASE"
log "pairing code: $CODE"
log "next: open $PUBLIC_BASE, enter the code, pick a name"
