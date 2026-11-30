# Architecture

```
phone/laptop ──https(9443)──> tailscale serve ──> hub :8096          (PWA, /api)
      │
      └────────https(9451-9499)──> tailscale serve ──> hub proxy :9451-9499
                                                           │
                                                     127.0.0.1:<alloc>
                                                           │
                                                      app container
```

The launcher calls `POST /api/apps/:id/ticket`, then frames the returned `https://<host>:<port>/…?ticket=…`. The app's proxy burns the ticket into a `tk_<id>` cookie and redirects to the clean URL, so the frame ends up on the app's own origin with a sticky gate.

## Processes

- **hub** — HTTP only. Serves the built SPA, the JSON API, one app proxy listener per installed app and the event stream. Owns the pairing code, sessions, tickets, catalog parsing and the executor choice; installs go through Docker or ReCasaOS.
- **agent** — separate binary sharing the same SQLite file. Polls threads in `running`, runs one provider turn each, appends events. Ships later as its own container; today it runs beside the hub on the host. `echo` is the default provider; the `codex` adapter is opt-in.

Both open the database with `journal_mode(WAL)`, `busy_timeout(5000)` and a single connection, which keeps writer contention survivable without a service.

## Packages

| package | role |
| --- | --- |
| `internal/config` | env → typed settings, dir creation, `ProxyBase` (default `9450`) |
| `internal/store` | schema + all SQL |
| `internal/auth` | pairing code, `yuntun_sid` sessions, hashed one-time tickets, `tk_<id>` HMAC |
| `internal/catalog` | canonical app manifests, validation, multi-service compose render |
| `internal/proxy` | one loopback listener per app, ticket/cookie gate, CORS, header rewriting |
| `internal/executor` | install backend: Docker compose, or ReCasaOS AppManagement over its loopback API |
| `internal/agent` | provider interface, echo/codex adapters, event hub, runner |
| `internal/httpapi` | routing only |

`httpapi` never touches SQL directly and `store` never imports `http`.

## Ports and origins

- Hub: `127.0.0.1:8096` (`YUNTUN_ADDR`), republished by `tailscale serve` as `https://<host>.<tailnet>.ts.net:9443`.
- Apps: the hub allocates one free port from `YUNTUN_PROXY_BASE`+1 to +49 (`9451-9499` by default) per installed app, binds a listener there, and `tailscale serve` republishes each port as its own HTTPS port.
- Why separate ports: every app gets a real origin, so its absolute redirects, cookies and service worker behave. A shared path prefix (`/app/:id/`) kept breaking apps; the hub still answers `/app/:id` with a `302` to the port form for old links.
- `deploy/compose.yaml` uses host networking because the hub opens those listeners on loopback inside the container; a bridge port mapping would land on the container's `eth0` and miss them.

## Auth

- `yuntun_sid` is the admin session: `HttpOnly`, `SameSite=Lax`, `Path=/`, 30 days, `Secure` when `YUNTUN_COOKIE_SECURE=1`. One admin, no roles.
- A ticket is 32 random bytes hex, stored hashed, bound to one app, single use, 2 minutes. `POST /api/apps/:id/ticket` returns it in the URL.
- The first proxy request carrying `?ticket=` burns it, sets `tk_<id>` to `HMAC-SHA256(hub secret, app id)` (`HttpOnly`, `Path=/`, `SameSite=Lax`, 1 hour, `Secure` on HTTPS), and redirects without the parameter. The cookie is checked before the ticket so reloads and bookmarks survive; burnt or foreign tickets without a cookie bounce to the hub.
- Mutating `/api/*` needs an `Origin` or `Referer` naming the hub host; the events WebSocket checks the same.
- App ports answer CORS only for the launcher origin, with credentials, so the PWA can probe an app while the iframe stays same-origin to the app.

## Catalog

`catalog/apps/<id>/app.yaml` is read-only and canonical. A manifest declares metadata, one `web` endpoint, a health probe, permissions (`net.egress`, `storage.share`, `docker.socket`, `devices.gpu`), prompted fields and a whole compose stack. Loading validates: id matches the directory, web and health services exist, images are pinned as `repo/name:tag`, every service joins a declared network, no `ports:` is authored, and every `{{field.KEY}}` names a declared field.

Install renders the stack to `apps/<id>/compose.yaml`. Only `web.service` publishes a loopback port (`127.0.0.1:<hostPort>:<web.port>`); every service gets network `app`, `restart: unless-stopped` and the `yuntun.app=<id>` label teardown sweeps on. `{{data}}` becomes `data/appdata/<id>`, `{{share}}` the shared folder `data/share`, `{{url}}` the app URL under `YUNTUN_PUBLIC_BASE`, `{{field.KEY}}` the install value. A field whose default is its own placeholder gets a random 32 byte hex secret at install, stored in the app row so re-renders keep it.

Permissions are effects at render time: `net.egress` is declarative only (containers have egress anyway), `storage.share` mounts `data/share` at `/share`, `docker.socket` mounts `/var/run/docker.sock` read-only, and `devices.gpu` adds an NVIDIA device reservation. A stack using `{{share}}` or the socket path without the matching grant refuses to render.

## Trust boundaries

1. **Browser → hub and app ports.** Session cookie or one-time ticket. The admin is the only principal; Tailscale is the network perimeter.
2. **Hub → app container.** The app is untrusted-ish: it is reachable only through its own loopback proxy port and gets `no-new-privileges`. Framing is enforced by replacing `frame-ancestors` with the hub origin (or `*` when the origin is unknown) and stripping `X-Frame-Options`; upstream cookies are retargeted and `Secure` cleared on plain HTTP.
3. **Agent → host repo.** The provider runs `codex exec` in a workdir with the container user's rights. Cancellation sends `SIGINT` through the context; the worker marks the thread `cancelled`.

The hub itself holds the Docker socket, so it is the root-equivalent component; app containers are constrained only by what the renderer gives them.

## Data

`data/yuntun.db` (meta, sessions, tickets, apps, threads, events) and `data/appdata/<id>/` volumes. `apps/<id>/compose.yaml` holds generated install state next to the read-only `catalog/apps/<id>/app.yaml` manifests.

## Failure modes

- Docker down → install stores `status=error`, `ok=false`; the UI shows the pill and re-install retries.
- App container down → proxy `502 app unreachable`, launcher keeps the card.
- Ticket burnt twice / foreign ticket → bounce to the hub unless the `tk_` cookie is present.
- Agent dies mid-turn → thread stays `running` until a worker restarts and the status is reconciled.
- Tailscale down → the hub keeps serving on loopback; nothing else changes.
