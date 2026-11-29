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
| `internal/catalog` | manifest load/validate, compose render |
| `internal/proxy` | `/app/:id/*` reverse proxy, header rewriting |
| `internal/agent` | provider interface, codex adapter, event hub, runner |
| `internal/httpapi` | routing only |

`httpapi` never touches SQL directly and `store` never imports `http`.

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
