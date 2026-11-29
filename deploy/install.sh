#!/usr/bin/env bash
# Installs yuntun-lite on one Linux host. Idempotent: safe to re-run.
set -euo pipefail

SRV=/srv/yuntun-lite
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
PORT=8096

log() { printf '==> %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

[ "$(uname -s)" = Linux ] || die "Linux only"

command -v docker >/dev/null 2>&1 || die "docker is required"
docker info >/dev/null 2>&1 || die "docker daemon unreachable (start it, or add $USER to the docker group)"
docker compose version >/dev/null 2>&1 || die "docker compose plugin is required"

log "creating $SRV"
sudo install -d -m 0750 -o "$(id -u)" -g "$(id -g)" "$SRV" "$SRV/data" "$SRV/apps"
sudo chown -R "$(id -u):$(id -g)" "$SRV"

ENV_FILE="$HERE/.env"
if [ ! -f "$ENV_FILE" ]; then
  code=$(head -c 32 /dev/urandom | base32 | tr -d '=')
  code="${code:0:4}-${code:4:4}"
  umask 077
  {
    echo "# generated $(date -u +%FT%TZ) by install.sh"
    echo "YUNTUN_PAIRING_CODE=$code"
    echo "YUNTUN_COOKIE_SECURE=1"
  } >"$ENV_FILE"
  log "pairing code: $code"
  log "written to $ENV_FILE (also printed by the hub log on first boot)"
else
  log "keeping existing $ENV_FILE"
fi

log "allowing ufw on $PORT if ufw is active"
if command -v ufw >/dev/null 2>&1 && sudo -n ufw status 2>/dev/null | grep -q 'Status: active'; then
  sudo -n ufw allow "$PORT/tcp" >/dev/null || log "ufw allow skipped"
fi

log "building and starting the hub"
cd "$HERE"
docker compose up -d --build

log "waiting for health"
for _ in $(seq 1 30); do
  if curl -fsS "http://127.0.0.1:$PORT/api/status" >/dev/null 2>&1; then
    log "hub is up: http://127.0.0.1:$PORT"
    log "next: tailscale serve --bg --https=9443 http://127.0.0.1:$PORT"
    exit 0
  fi
  sleep 2
done

docker compose logs --tail 40 hub >&2 || true
die "hub did not become healthy; see the log above"
