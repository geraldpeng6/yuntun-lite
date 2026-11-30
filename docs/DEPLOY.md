# Deploy

One Linux host, Docker, Tailscale. The box runs nothing but this stack; Tailscale is the whole perimeter, with one HTTPS port for the hub and one per app slot.

## Prerequisites

- Debian 12+ / Ubuntu 24.04+ or Arch Linux, x86_64 or arm64
- Docker Engine 24+ with the compose plugin, daemon running, your user in the `docker` group
- Tailscale up on the box, MagicDNS on, a hostname you can type. Nothing else listens on the LAN
- `git`, `curl`, `jq`

The runtime image already carries the docker CLI and compose plugin, `codex` (via `@openai/codex`), `git` and `ripgrep`; do not install them on the host.

## App executor

`YUNTUN_EXECUTOR` picks how installs and deletes run: `docker`, `casaos`, or `auto` (the default). `auto` uses CasaOS only when both `/var/run/casaos/app-management.url` and `/var/run/casaos/internal.secret` exist, and otherwise stays on Docker. The hub logs the executor it picked at startup.

The Docker path is the one described below. The CasaOS path needs ReCasaOS installed and running on the same host, and is only usable when the hub can reach its loopback AppManagement API:

- The compose file mounts `/var/run/casaos` read-only and runs the hub as root, because ReCasaOS writes `internal.secret` mode `0600 root`.
- Set `YUNTUN_EXECUTOR=casaos` in `deploy/.env` (or leave `auto` to detect the files), then `docker compose -f deploy/compose.yaml up -d`.
- CasaOS writes the app's compose file under its own `AppsPath`, `yuntun-<id>/docker-compose.yml`, and `/srv/yuntun-lite/apps/<id>` is not populated. The hub's `{{data}}` volumes stay under `/srv/yuntun-lite/data/appdata/<id>`. Deletes go through CasaOS, and `purge` also removes the config folder and the hub data dir.
- The API is loopback-only: run CasaOS and the hub on the same host. A remote CasaOS needs a loopback-reachable tunnel and the `YUNTUN_CASAOS_URL_FILE` / `YUNTUN_CASAOS_SECRET_FILE` overrides.

`deploy/casaos-nspawn.md` runs ReCasaOS itself in a systemd-nspawn container on a host without the CasaOS installer.

## Install

```sh
git clone https://github.com/<you>/yuntun-lite /srv/yuntun-lite/src
cd /srv/yuntun-lite/src
deploy/install.sh
```

`install.sh` is idempotent and re-runnable. It:

- refuses to run without a reachable docker daemon, the compose plugin and a logged-in Tailscale
- creates `/srv/yuntun-lite/{data,data/codex,apps}` mode `0750`, owner `10001`
- writes `deploy/.env` mode `0600` with a random pairing code, `YUNTUN_COOKIE_SECURE=1`, `YUNTUN_AGENT_PROVIDER=echo`, the tailnet HTTPS base and the docker socket group; existing keys are never rewritten
- opens 9443 and 9451-9499 in ufw when ufw is active
- `docker compose up -d --build`, waits for `/api/status`
- maps 9443 and 9451-9499 with `tailscale serve --bg --https=<port>`

It finishes by printing the hub URL and the pairing code.

Only `127.0.0.1:8096` (hub) and `127.0.0.1:9451-9499` (app proxies) are bound on the host. `compose.yaml` uses host networking because the hub opens its proxy listeners on loopback inside the container; a bridge port mapping would land on the container's `eth0` and miss them.

## Expose over Tailscale

No manual step: `install.sh` publishes the hub on `9443` and every proxy port `9451-9499` itself, one `tailscale serve --bg --https=<port>` per port. All 49 app slots are therefore reachable as `https://<host>.<tailnet>.ts.net:9451-9499` before any app exists. After a port or host change, re-run the installer instead of adding serve lines by hand; `tailscale serve status` shows the result.

The hub URL is `https://<host>.<tailnet>.ts.net:9443`. See [tailscale.md](tailscale.md).

## Pair

Open the URL from the install output and enter the code. The code is single-admin: after the first session `/api/pairing` returns it empty.

To re-pair from scratch, delete the sessions and the ticket-cookie secret, then restart the hub:

```sh
sqlite3 /srv/yuntun-lite/data/yuntun.db 'DELETE FROM sessions; DELETE FROM meta WHERE k = '\''cookie_secret'\'';'
docker compose -f /srv/yuntun-lite/src/deploy/compose.yaml restart hub
```

## Verify

```sh
curl -fsS https://<host>.<tailnet>.ts.net:9443/api/status   # {"version":…,"paired":true,…}
docker compose -f deploy/compose.yaml ps
docker compose -f deploy/compose.yaml logs --tail 50 hub
```

Install an app in the UI; it opens on its own port (`https://<host>…ts.net:9451/…`) with a one-time `?ticket=` in the URL that burns into an HMAC-signed `tk_<id>` cookie and redirects to the clean URL. A `502` on an app port means its container is down: `docker compose -f /srv/yuntun-lite/apps/<id>/compose.yaml logs`.

Full loop without tailscale (Linux, Docker): `deploy/e2e.sh` builds, pairs, installs open-webui, checks a ticket and cookie, runs an echo chat turn and tears the stack down.

## Upgrade

```sh
cd /srv/yuntun-lite/src && git pull && deploy/install.sh
```

Re-running the installer rebuilds the image, refreshes the serve mappings and leaves sessions, apps and `.env` untouched. Back up first: `/srv/yuntun-lite/data` holds SQLite, chat history and app volumes.

## Model provider

`YUNTUN_AGENT_PROVIDER` picks how chat turns run:

| value | behaviour |
| --- | --- |
| `openai` (default) | stream from an OpenAI-compatible `/chat/completions` endpoint |
| `ollama` | alias of `openai` |
| `echo` | answer with the prompt, no model |
| `codex` | run the `codex` CLI (opt-in, see below) |

The endpoint is any OpenAI-compatible `/v1` server on the hub's loopback. Two quickstart setups:

**Magpie gateway (fast, shared).** When a [Magpie](https://github.com/npchy/magpie) gateway already serves the box on `127.0.0.1:3425`, point the hub at a routing group and give it a caller key with `lan` access:

```sh
cat >> deploy/.env <<'EOF'
YUNTUN_MODEL_BASE_URL=http://127.0.0.1:3425/v1
YUNTUN_MODEL_NAME=group/main
YUNTUN_MODEL_API_KEY=<magpie caller key>
EOF
docker compose -f deploy/compose.yaml up -d --force-recreate hub
```

**Local ollama (self-contained).** Install ollama, pull the model and make sure it starts on boot:

```sh
curl -fsSL https://ollama.com/install.sh | sh
ollama pull qwen3.5:4b
systemctl --user enable --now ollama
```

On a headless box also run `loginctl enable-linger "$USER"` so the user unit survives logout.

`deploy/compose.yaml` defaults `YUNTUN_MODEL_BASE_URL` to `http://127.0.0.1:11434/v1` and `YUNTUN_MODEL_NAME` to `qwen3.5:4b`. Keep `YUNTUN_AGENT_PROVIDER=openai` for either setup; `YUNTUN_MODEL_API_KEY` is required by gateways and ignored by ollama. The hub uses host networking, so loopback reaches host services; check the endpoint from inside the container, bypassing any proxy environment:

```sh
docker exec yuntun-lite-hub sh -lc 'curl --noproxy "*" -H "Authorization: Bearer $YUNTUN_MODEL_API_KEY" "$YUNTUN_MODEL_BASE_URL/models"'
```

A turn that cannot reach the endpoint reports the provider error in chat, and a first token from a small local model can take over a minute; a gateway answers in well under a second.

## Codex (opt-in)

For Codex instead of a local model:

1. `YUNTUN_AGENT_PROVIDER=codex` in `deploy/.env`
2. log in once, as the container user, against the mounted home:

   ```sh
   docker compose -f deploy/compose.yaml run --rm --entrypoint codex hub login
   ```

   Credentials land in `/srv/yuntun-lite/data/codex`, which is mounted at `/home/app/.codex`.
3. `docker compose up -d`

The agent runs inside the hub with the repo workdir under `/srv/yuntun-lite`; it is not sandboxed beyond `no-new-privileges` and the container's user.

## Uninstall

```sh
docker compose -f /srv/yuntun-lite/src/deploy/compose.yaml down -v
tailscale serve reset
sudo rm -rf /srv/yuntun-lite
```

`down -v` removes app containers and volumes; `rm -rf` removes the database, app data and Codex credentials. `tailscale serve reset` clears the port mappings.

## Troubleshooting

- `docker: permission denied` → join the `docker` group and re-login, or run the installer with sudo.
- Health check never passes → `docker compose -f deploy/compose.yaml logs hub`; a missing `web/dist` means the image build skipped the web stage.
- Pairing screen loops → the cookie was dropped; use the `https://…:9443` URL, not loopback HTTP, and keep `YUNTUN_COOKIE_SECURE=1`.
- App stays "starting" with HuggingFace timeouts → the host has no working IPv6 egress. The open-webui manifest already sets `HF_HUB_OFFLINE=1`; for other stacks add it too, or disable IPv6 for new containers with `sysctl -w net.ipv6.conf.default.disable_ipv6=1`.
- An app answers `502` → its container is down; `docker compose -f /srv/yuntun-lite/apps/<id>/compose.yaml logs`.

## Security notes

- Nothing is published on the LAN. Keep `YUNTUN_COOKIE_SECURE=1`; the browser only ever sees Tailscale TLS.
- `deploy/.env` (mode `0600`) holds the pairing code. Clear `YUNTUN_PAIRING_CODE` after pairing and restart the hub so it no longer sits in the environment.
- `data/yuntun.db` holds the HMAC cookie secret; `data/codex` is writable and holds Codex credentials in clear when enabled. Back `data/` up as secrets; rotating the `meta` row `cookie_secret` invalidates every `tk_<id>` cookie.
- The container runs as uid/gid `10001` with a read-only root, `no-new-privileges` and the docker socket. The socket is effectively root on the host: anyone who can reach the hub can run containers.
- App containers are reached only through the hub proxy; a ticket is single-use, 2 minutes, and its cookie is scoped to that app's origin.
