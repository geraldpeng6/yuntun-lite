# Architecture

```
phone/laptop ──https(9443)──> tailscale serve ──> hub :8096
                                                    │
                        ┌───────────────────────────┼────────────────────────┐
                        │                           │                        │
                    web (dist)                 /app/:id/*              /api/chat
                        │                           │                        │
                        │                     reverse proxy             events (WS)
                        │                           │                        │
                        │                 127.0.0.1:<alloc>            SQLite (WAL)
                        │                           │                        ▲
                        │                    app container                   │
                        └─────────────── launcher iframe           agent worker (codex)
```

## Processes

- **hub** — HTTP only. Serves the built SPA, the JSON API, the app proxy and the event stream. Owns the pairing code, sessions, tickets, catalog parsing and compose writes.
- **agent** — separate binary sharing the same SQLite file. Polls threads in `running`, runs one provider turn each, appends events. Ships later as its own container; today it runs beside the hub on the host.

Both open the database with `journal_mode(WAL)`, `busy_timeout(5000)` and a single connection, which keeps writer contention survivable without a service.

## Packages

| package | role |
| --- | --- |
| `internal/config` | env → typed settings, dir creation |
| `internal/store` | schema + all SQL |
| `internal/auth` | pairing code, session cookies, tickets |
| `internal/catalog` | canonical app manifests, validation, multi-service compose render |
| `internal/proxy` | `/app/:id/*` reverse proxy, header rewriting |
| `internal/agent` | provider interface, codex adapter, event hub, runner |
| `internal/httpapi` | routing only |

`httpapi` never touches SQL directly and `store` never imports `http`.

## Catalog

`catalog/apps/<id>/app.yaml` is read-only and canonical. A manifest declares metadata, one `web` endpoint, a health probe, permissions (`net.egress`, `storage.share`, `docker.socket`, `devices.gpu`), prompted fields and a whole compose stack. Loading validates: id matches the directory, web and health services exist, images are pinned as `repo/name:tag`, every service joins a declared network, no `ports:` is authored, and every `{{field.KEY}}` names a declared field.

Install renders the stack to `apps/<id>/compose.yaml`. Only `web.service` publishes a loopback port (`127.0.0.1:<allocated>:<web.port>`); every service gets network `app`, `restart: unless-stopped` and the `yuntun.app=<id>` label teardown sweeps on. `{{data}}` becomes `data/appdata/<id>`, `{{share}}` the shared folder `data/share`, `{{url}}` the app URL under `YUNTUN_PUBLIC_BASE`, `{{field.KEY}}` the install value. A field whose default is its own placeholder gets a random 32 byte hex secret at install, stored in the app row so re-renders keep it. Granted permissions wire the host side: `storage.share` mounts `data/share` at `/share`, `docker.socket` mounts the socket read-only, `devices.gpu` reserves all NVIDIA GPUs; a stack using `{{share}}` or the socket without the grant is refused. Unknown placeholders refuse the render.

## Trust boundaries

1. **Browser → hub.** Session cookie or one-time ticket. The admin is the only principal.
2. **Hub → app container.** The app is untrusted-ish: it sees only its own loopback port, gets `no-new-privileges`, and is framed by CSP `frame-ancestors 'self'` with `X-Frame-Options` stripped so the launcher wins.
3. **Agent → host repo.** The provider runs `codex exec` in a workdir with the hub user's rights. Cancellation sends `SIGINT` through the context; the worker marks the thread `cancelled`.

## Data

`data/yuntun.db` (meta, sessions, tickets, apps, threads, events) and `data/appdata/<id>/` volumes. `apps/<id>/compose.yaml` holds generated install state next to the read-only `catalog/apps/<id>/app.yaml` manifests.

## Failure modes

- Docker down → install stores `status=error`, `ok=false`; the UI shows the pill and re-install retries.
- App container down → proxy `502`, launcher keeps the card.
- Agent dies mid-turn → thread stays `running` until a worker restarts and the status is reconciled.
- Tailscale down → the hub keeps serving on loopback; nothing else changes.
