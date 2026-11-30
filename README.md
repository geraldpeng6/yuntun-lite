# yuntun-lite

A home AI box you can actually audit: one admin, one host, a PWA launcher for reviewed Docker apps, and a chat with a coding agent. Sized for a small always-on machine behind Tailscale.

**Status: early MVP.** The hub, agent worker, catalog and deploy path compile and run, and the loopback proxy plus ticket flow is in place. Chat turns stream from a local [ollama](https://ollama.com) model by default; `echo` and `codex` stay opt-in. There is one admin and Tailscale is the perimeter. Native mobile shells, push notifications and NAS/file sharing are not built yet.

## What it does

- **Pairs one admin.** The hub prints an 8 character code on first boot; `POST /api/pair` trades it for an `HttpOnly` session cookie.
- **Launches catalog apps.** `catalog/apps/<id>/app.yaml` declares image, port, fields and permissions. Install allocates a container port and a proxy port in `9451-9499`, renders a hardened compose file and `docker compose up -d --build`s it.
- **Runs apps on Docker or CasaOS.** The default executor drives the Docker socket; with ReCasaOS installed, `YUNTUN_EXECUTOR=casaos` (or `auto`, the default, which detects its runtime files) hands the same rendered compose project to CasaOS AppManagement instead. CasaOS owns the app folders under its own tree.
- **Serves each app on its own port.** The hub opens a loopback proxy listener per app and the launcher frames `https://<host>:<port>/`. Entry needs a hub session or a one-time ticket: the ticket is burned on first use and sets an HMAC-signed `tk_<id>` cookie scoped to that app's origin.
- **Chats with an agent.** Threads, an append-only event log and a WebSocket stream carry `text|tool|question|diff|done|error` events from the worker to the browser.

## Screenshots

The PWA shell on a phone: the store, a framed catalog app and a chat turn.

| Store | Framed app | Chat |
| --- | --- | --- |
| ![Store listing with search and category filter](docs/screenshots/mobile-store.png) | ![Open WebUI framed under the hub header](docs/screenshots/mobile-app.png) | ![Chat turn answered by the echo provider](docs/screenshots/mobile-chat.png) |

## Layout

```
cmd/hub            hub binary: SPA, API, app proxy listeners
cmd/agent          agent worker: runs provider turns
internal/…         config, store, auth, catalog, proxy, agent, httpapi
web/               Vite + React + TS PWA shell
catalog/apps/…     reviewed app manifests
deploy/            compose, Dockerfile, install.sh, Tailscale + Caddy notes
docs/              PLAN, API (contract), ARCH, DEPLOY
```

## Local build

Requires Go 1.23 and Node 22.

```sh
make build                 # hub, agent, web
go test ./...
make run                   # hub on 127.0.0.1:8096
make run-agent             # second shell; the standalone worker upgrades an empty provider to codex
```

Local chat needs ollama on `127.0.0.1:11434` with the model (`ollama pull qwen3.5:4b`, or set `YUNTUN_MODEL_*` for another endpoint); without it, `YUNTUN_AGENT_PROVIDER=echo` keeps the rest usable. The standalone worker upgrades an empty provider to `codex`.

`make dev` runs Vite on `:5173` and proxies `/api` and `/app` to the hub.

## Deploy on the box

```sh
git clone https://github.com/geraldpeng6/yuntun-lite
cd yuntun-lite
deploy/install.sh          # /srv/yuntun-lite, .env, pairing code, compose up, Tailscale serves
```

`install.sh` publishes the hub on HTTPS `9443` and every app proxy port `9451-9499` via `tailscale serve`; there is no manual serve step. Details: [docs/DEPLOY.md](docs/DEPLOY.md). Tailscale operations: [deploy/tailscale.md](deploy/tailscale.md).

## Docs

- [docs/API.md](docs/API.md) — every route, every shape. Start here.
- [docs/ARCH.md](docs/ARCH.md) — processes, packages, trust boundaries.
- [docs/PLAN.md](docs/PLAN.md) — scope, milestones, decisions.
- [SECURITY.md](SECURITY.md) — reporting, threat model, limits.
- [CONTRIBUTING.md](CONTRIBUTING.md) — build, test and catalog rules.

## Security posture

Loopback-only listeners, Tailscale as the perimeter, one admin, per-app one-time tickets with HMAC-signed cookies, `no-new-privileges` containers, pinned image tags, and the Docker socket deliberately shared with the hub (the hub is the thing that runs compose). Limits and hardening: [SECURITY.md](SECURITY.md).

## License

Apache-2.0, see [LICENSE](LICENSE) and [NOTICE](NOTICE).
