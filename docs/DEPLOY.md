# Deploy

One Linux host, Docker, Tailscale. No host packages beyond docker + tailscale, no ports open to the internet.

## Prerequisites

- x86_64 or arm64 Linux with Docker Engine 24+ and the compose plugin
- Tailscale up, MagicDNS on, the box named something you can type
- `git`, `curl`

## Steps

```sh
sudo install -d -m 0750 -o "$USER" -g "$USER" /srv/yuntun-lite
git clone https://github.com/<you>/yuntun-lite /srv/yuntun-lite/src
cd /srv/yuntun-lite/src
deploy/install.sh
```

`install.sh` is idempotent. It verifies docker and the compose plugin, creates `/srv/yuntun-lite/{data,apps}`, writes `deploy/.env` with a random pairing code (mode 0600) and `YUNTUN_COOKIE_SECURE=1`, opens 8096 in ufw when ufw is active, then `docker compose up -d --build` and waits for `/api/status`.

## Expose over Tailscale

```sh
tailscale serve --bg --https=9443 http://127.0.0.1:8096
tailscale serve status
```

See [tailscale.md](tailscale.md). The hub stays on `127.0.0.1:8096`; only Tailscale reaches it.

## Pair

Open `https://<host>.<tailnet>.ts.net:9443`, enter the code from the install output (or `docker compose logs hub`), pick a name. The code is single-admin: once a session exists `/api/pairing` returns an empty code.

To re-pair from scratch, delete the sessions and restart the hub:

```sh
sqlite3 /srv/yuntun-lite/data/yuntun.db 'DELETE FROM sessions;'
docker compose -f /srv/yuntun-lite/src/deploy/compose.yaml restart hub
```

## Agent worker

Not containerized yet. Run it beside the hub, in the repo you want the agent to work in:

```sh
cd /srv/yuntun-lite/src && go run ./cmd/agent --workdir /srv/yuntun-lite/work
```

It shares `data/yuntun.db` with the hub and needs `codex` on `PATH` with credentials.

## Operations

```sh
docker compose -f deploy/compose.yaml ps
docker compose -f deploy/compose.yaml logs -f --tail 100 hub
docker compose -f deploy/compose.yaml pull && docker compose -f deploy/compose.yaml up -d --build   # update
```

Back up `/srv/yuntun-lite/data` (SQLite + app volumes) with the hub stopped.

## Troubleshooting

- `docker: permission denied` → add the user to the `docker` group and re-login, or use sudo once.
- Health check never passes → `docker compose logs hub`; a missing `web/dist` means the image build skipped the web stage.
- Pairing screen loops → cookie dropped: check you are on `https://…:9443`, not loopback HTTP, and that `.env` has `YUNTUN_COOKIE_SECURE=1`.
- `502` on an app → its container is down; `docker compose -f /srv/yuntun-lite/apps/<id>/compose.yaml logs`.
