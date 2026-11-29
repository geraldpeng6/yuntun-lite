# yuntun-lite

A home AI box you can actually audit: one admin, one host, a PWA launcher for reviewed Docker apps, and a chat with a coding agent. Sized for a small always-on machine behind Tailscale.

This is the MVP skeleton: the hub, the agent worker, the catalog and the deploy path compile and run; the agent adapter targets the local `codex` CLI.

## What it does

- **Pairs one admin.** The hub prints an 8 character code on first boot; `POST /api/pair` trades it for an `HttpOnly` session cookie.
- **Launches catalog apps.** `catalog/apps/<id>/app.yaml` declares image, port, fields and permissions. Install allocates a loopback port, renders a hardened compose file and `docker compose up -d --build`s it.
- **Proxies them safely.** Apps are reachable only at `/app/<id>/`, gated by the session or a one-time ticket, framed under a CSP that the launcher controls.
- **Chats with an agent.** Threads, an append-only event log and a WebSocket stream carry `text|tool|question|diff|done|error` events from the worker to the browser.

## Layout

```
cmd/hub            hub binary: SPA, API, app proxy
cmd/agent          agent worker: runs provider turns
internal/…         config, store, auth, catalog, proxy, agent, httpapi
web/               Vite + React + TS PWA shell
catalog/apps/…     reviewed app manifests
deploy/            compose, Dockerfile, install.sh, Tailscale + Caddy notes
docs/              PLAN, API (contract), ARCH, DEPLOY
```

## Local build

```sh
make build                 # hub, agent, web
go test ./...
make run                   # hub on 127.0.0.1:8096
make run-agent             # in a second shell, once `codex` is available
```

`make dev` runs Vite on `:5173` and proxies `/api` and `/app` to the hub.

## Deploy on the box

```sh
git clone https://github.com/<you>/yuntun-lite
cd yuntun-lite
deploy/install.sh                       # /srv/yuntun-lite, .env, pairing code, compose up
tailscale serve --bg --https=9443 http://127.0.0.1:8096
```

Details: [docs/DEPLOY.md](docs/DEPLOY.md). Tailscale operations: [deploy/tailscale.md](deploy/tailscale.md).

## Docs

- [docs/API.md](docs/API.md) — every route, every shape. Start here.
- [docs/ARCH.md](docs/ARCH.md) — processes, packages, trust boundaries.
- [docs/PLAN.md](docs/PLAN.md) — scope, milestones, decisions.

## Security posture

Loopback-only listener, Tailscale as the perimeter, one admin, per-app one-time tickets, `no-new-privileges` containers, pinned image tags, and the Docker socket deliberately shared with the hub (the hub is the thing that runs compose).

## License

Apache-2.0, see [LICENSE](LICENSE) and [NOTICE](NOTICE).
