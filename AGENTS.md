# AGENTS.md

Orientation for coding agents. Human contributors: [CONTRIBUTING.md](CONTRIBUTING.md).

## Repo map

| path | contents |
| --- | --- |
| `cmd/hub` | hub entrypoint: config, store, auth, catalog, proxy manager, HTTP API, SPA |
| `cmd/agent` | separate worker that runs provider turns from the queue |
| `internal/config` | env → typed settings, dirs, defaults (`ProxyBase` default `9450`) |
| `internal/store` | SQLite schema and every SQL statement |
| `internal/auth` | pairing code, `yuntun_sid` sessions, one-time tickets, `tk_<id>` HMAC |
| `internal/catalog` | manifest types, strict validation, compose rendering |
| `internal/proxy` | one loopback listener per app, ticket/cookie gate, header rewrite |
| `internal/agent` | provider interface, `openai` (ollama), `echo` and `codex` adapters, event sink |
| `internal/httpapi` | routing and JSON shapes only |
| `web/` | Vite + React + TS launcher PWA |
| `catalog/apps/<id>/app.yaml` | reviewed manifests, read-only |
| `deploy/` | Dockerfile, compose (host network), installer, Tailscale notes, e2e |
| `docs/` | API contract, architecture, plan, deploy |

## Invariants

Break one of these and the product stops being what it says it is:

**Listeners.** The hub binds `127.0.0.1:8096`; app proxies bind `127.0.0.1:9451-9499` (`YUNTUN_PROXY_BASE`+1 up to `SlotCount` 49). Every installed app gets exactly one listener and its own origin. Nothing binds on `0.0.0.0` or a LAN address; Tailscale `serve` is the only public path, except the opt-in Caddy LAN door in `deploy/Caddyfile`. The launcher frames `https://<host>:<port>/`; path proxying (`/app/:id/`) exists only as a legacy redirect.

**Tickets and cookies.** A ticket is 32 random bytes hex, stored hashed, bound to one app id, single use, 2 minutes. The first proxy hit with `?ticket=` burns it, sets `tk_<id>` (`HMAC-SHA256(hub secret, app id)`, `HttpOnly`, `Path=/`, `SameSite=Lax`, 1 hour), and redirects without the ticket. The cookie is checked before the ticket, so a stale bookmark still works. Burnt or foreign tickets without a cookie bounce to the hub; a forged `tk_` value is refused. Sessions are `yuntun_sid`, 30 days. Keep mutating `/api/*` Origin/Referer checks.

**Catalog.** `catalog/apps/<id>/app.yaml` must have `id` equal to its directory, a declared `web.service`/`health.service`, pinned `repo/name:tag` images, every service in a declared network (`app` is added at render), no authored `ports:` (the hub publishes only `web.port`), and placeholders limited to `{{data}}`, `{{url}}`, `{{share}}`, `{{field.KEY}}` with every field declared. One bad manifest refuses the whole catalog load.

**Permissions.** `net.egress` is declarative; `storage.share` mounts `data/share` at `/share`, `docker.socket` mounts the host socket read-only, `devices.gpu` reserves all NVIDIA GPUs. Using `{{share}}` or the socket without the grant is a render error.

**Deploy.** `deploy/compose.yaml` uses `network_mode: host` because the hub opens loopback listeners inside the container; a bridge port mapping would miss them. `deploy/install.sh` publishes `9443` and every proxy port through `tailscale serve` and writes `.env`. Do not hand-edit generated `apps/<id>/compose.yaml`.

**Scope.** One admin, no roles. The hub runs the worker against a local ollama model (`openai` provider) by default; `echo` and `codex` stay opt-in. `cmd/agent` (standalone worker) upgrades an empty provider name to `codex`, so keep that difference in mind when testing either binary. No multi-user promises without a plan update.

## Test commands

```sh
go test ./...                       # all Go packages
go test ./internal/proxy ./internal/auth ./internal/catalog
npm --prefix web test               # vitest
npm --prefix web run typecheck
gofmt -l . && go vet ./...
shellcheck deploy/*.sh
deploy/install_test.sh
```

Proxy tests use real loopback listeners; keep them that way. `deploy/e2e.sh` is Linux + Docker only.

## What not to break

- Ticket burning and the `tk_<id>` signature (replay and foreign-app tests in `internal/proxy/proxy_test.go`).
- Origin/Referer CSRF checks on mutations and the events socket.
- Catalog rejection cases (unpinned image, missing network, authored `ports:`, undeclared field/permission).
- `{{data}}`/`{{share}}`/`{{url}}` substitution and the self-referential secret default.
- The app port allocator staying inside `9451-9499` and only allocating for installed rows.
- `docs/API.md` accuracy: it is the contract; change it with the code in the same commit.
