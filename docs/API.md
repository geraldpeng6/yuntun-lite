# API

The hub's HTTP surface. One admin, cookie session, JSON everywhere. The hub listens on one port; every installed app gets its own loopback proxy port in `9451-9499` (`YUNTUN_PROXY_BASE`+1 and up), which `tailscale serve` republishes as its own HTTPS port.

Hub base: same origin as the hub (`http://127.0.0.1:8096` locally, `https://<box>.ts.net:9443` through `tailscale serve`). App base: `https://<box>.ts.net:<proxyPort>` — another port, same origin host.

## Auth model

| Route | Credential |
| --- | --- |
| `GET /api/pairing` | none |
| `POST /api/pair` | pairing code in body |
| app proxy `:<proxyPort>` | valid one-time `ticket` query param, the app's ticket cookie, or a hub session cookie |
| everything else under `/api/` | session cookie |

- Session cookie `yuntun_sid`: `HttpOnly`, `SameSite=Lax`, `Path=/`, 30 days, `Secure` when `YUNTUN_COOKIE_SECURE=1`. The `yuntun_` prefix keeps it apart from cookies apps set on their own ports.
- Mutating `/api/*` requests (`POST`, `DELETE`, …) must carry `Origin` (or `Referer`) with the hub's host; anything else is `403`. The `events` WebSocket checks the same.
- Unauthenticated API calls answer `401 {"error":"unpaired"}`.
- Pairing code: 8 chars `XXXX-XXXX`, case-insensitive, printed once to the hub log, rotated on restart while unpaired.
- A ticket is `POST /api/apps/:id/ticket`'s token in the returned URL: 64 hex chars, hashed at rest, single use, 2 minutes TTL. The first proxy hit carrying `?ticket=` burns it, sets cookie `tk_<id>` (`HttpOnly`, `Path=/`, `SameSite=Lax`, `Secure` on HTTPS, 1 hour) scoped to that app's port, and redirects to the same URL without the ticket. The cookie value is `HMAC-SHA256(hub secret, app id)` hex, so a forged `tk_` cookie is refused and the cookie survives reloads even after the ticket burned. Tickets are not interchangeable between apps: the proxy compares the burned ticket's app id.

Errors are always `{"error":"<message>"}` with a 4xx/5xx status.

## App manifest

Every `catalog/apps/<id>/app.yaml` is read-only and validated on load. A manifest whose `id` does not match its directory, or that breaks any rule below, fails the whole catalog load.

```yaml
id: immich
name: Immich
description: …
category: media
icon: https://…
web: {service: server, port: 2283, path: /}
permissions: [net.egress, storage.share, devices.gpu]
fields:
  - key: POSTGRES_PASSWORD
    label: Database password
    secret: true
    required: false
    default: "{{field.POSTGRES_PASSWORD}}"
health: {service: server, path: /api/server-info/ping}
compose:
  services: {…}
  networks: {app: {}}
```

Rules:

- `id`: lowercase letters, digits and dashes, 3-40 chars, equal to the directory name.
- `web.service` and `health.service` must name services in the stack; `web.port` is the container port, 1-65535; both paths start with `/`.
- `permissions` ⊆ `net.egress`, `storage.share`, `docker.socket`, `devices.gpu`. A permission may be written as `{name, why}`. Granted `storage.share` mounts `/srv/yuntun-lite/data/share` at `/share`; granted `docker.socket` mounts the host socket read-only; granted `devices.gpu` reserves all NVIDIA GPUs. A stack using `{{share}}` or the socket path needs the matching grant at install.
- field keys are unique and match `[A-Za-z_][A-Za-z0-9_]*`; every field has a label.
- every compose service needs a pinned `image` (`repo/name:tag`) and a network declared under `compose.networks`; the stack must declare `app` and each service joins it.
- no authored `ports:`; the hub publishes `web.port` alone.
- allowed placeholders are `{{data}}`, `{{url}}`, `{{share}}` and `{{field.KEY}}`; every `field.` reference must be declared. A self-referential default (`default: "{{field.KEY}}"`) gets a random 32 byte hex secret at install and is kept in the app row.

Install renders the manifest to `apps/<id>/compose.yaml`: request values win, then defaults (a default that is its own placeholder becomes a stable secret derived from the app id and key). `{{data}}` becomes `data/appdata/<id>`, `{{url}}` the app URL under `YUNTUN_PUBLIC_BASE`. Every service gets `restart: unless-stopped`, label `yuntun.app=<id>` and network `app`; only `web.service` gets `127.0.0.1:<hostPort>:<web.port>`. An unknown placeholder refuses the render.

## Routes

### `GET /api/status`

No auth.

```json
{"version":"0.1.0","paired":true,"hostname":"homebox"}
```

### `GET /api/pairing`

No auth. Returns the current code while unpaired. `code` is `""` when already paired.

```json
{"code":"K7QM-3ZPA"}
```

### `POST /api/pair`

No auth. Body `{"code":"K7QM-3ZPA","name":"jiale"}`; `name` defaults to `admin`. On success sets `yuntun_sid` and returns `200 {"ok":true}`. Wrong code: `403`. Ten failures in a row rotate nothing; the code stays valid until restart.

### `GET /api/apps`

Catalog merged with install state. `fields`/`perms` come from the manifest.

```json
{"apps":[{"id":"immich","name":"Immich","summary":"…","description":"…","category":"media",
  "icon":"https://…","web":{"service":"server","port":2283,"path":"/"},"version":"v3.4.2",
  "perms":[{"name":"net.egress"}],
  "fields":[{"key":"POSTGRES_PASSWORD","label":"Database password","required":false,"secret":true,"default":"{{field.POSTGRES_PASSWORD}}"}],
  "installed":true,"status":"running","port":9410}]}
```

`status` is `running` or `error` and only present when `installed`. Reads refresh it from the executor and keep the stored value when the executor cannot answer.

### `GET /api/apps/:id`

One catalog entry, same fields plus `"app"` (the stored record) when installed. `404` for unknown ids.

### `POST /api/apps/:id/install`

Body `{"fields":{"POSTGRES_PASSWORD":"…"},"permissions":["net.egress"]}` (legacy `perms` is accepted). Unknown body keys are rejected.

Hub allocates a loopback port (`web.port`, else first free ≥ 9100) and the app's proxy port, renders the compose project, and hands it to the configured executor (`YUNTUN_EXECUTOR`): `docker compose -p yuntun-<id> up -d --build` writes `apps/<id>/compose.yaml` and starts it; CasaOS posts the YAML to ReCasaOS AppManagement and polls until the app is running. The app is recorded after the executor answers.

```json
{"ok":true,"status":"running","port":9410,"url":"https://box.ts.net:9451/immich/"}
```

`url` is `<scheme>://<request host>:<proxyPort><web.path>`; the scheme follows TLS or `X-Forwarded-Proto`, so it is the URL the caller itself can reach. `YUNTUN_PUBLIC_BASE` is not used for app URLs.

- `400` missing required field, an undeclared permission, or a render error.
- `409` no free port.
- `502` compose failed; the row is still stored with `"status":"error"` and `"ok":false`.

Re-install of an installed id re-renders and re-ups it with the new values.

### `DELETE /api/apps/:id?purge=1`

Removes the app through the configured executor: Docker runs `docker compose down` plus a label sweep (`yuntun.app=<id>`) for stray containers; CasaOS deletes the compose app. Drops the row and removes `compose.yaml`. With `purge=1` Docker also passes `-v`, CasaOS deletes the config folder and AppData, and the hub deletes its app data dir. `200 {"ok":true}`; `404` when not installed.

### `POST /api/apps/:id/ticket`

Starts the app's proxy listener when it is missing (a hub restart drops every listener) on the port the app already had, then mints a single-use ticket. `502` when the listener cannot bind.

```json
{"url":"https://box.ts.net:9451/open-webui/?ticket=9f1c…"}
```

Send the browser to `url`; the proxy burns the ticket, sets `tk_<id>` and redirects to the clean URL. The launcher uses this instead of framing a bare app URL, so the ticket appears once and the app's own cookies stay on its own port. `404` when not installed.
The launcher probes that URL (cookie included) before framing it: a network error or non-2xx shows the down state with a retry instead of a browser error page, and the frame's `src` is only set once a 2xx armed the cookie.

### App proxy ports (`127.0.0.1:9451-9499`)

Each installed app gets its own loopback listener, so it has its own origin and its own cookie jar. Listeners do not survive a restart: the hub rebinds every installed app's saved port at startup (status notwithstanding, since the upstream may come up later) and again on any ticket or `/app/:id` request whose listener is gone. The listener reverse-proxies to the app's `127.0.0.1:<port>`; `Host` becomes the upstream host. Response rewriting: `X-Frame-Options` dropped, `Content-Security-Policy: frame-ancestors <hub origin>` replacing any upstream `frame-ancestors` (or set alone), `Set-Cookie` retargeted to the browser origin with `Domain` dropped and `Secure` cleared on plain HTTP, loopback `Location` rewritten to the public host, other 3xx kept as-is.

Unauthenticated request without a cookie or session → `302` to `YUNTUN_PUBLIC_BASE`+`/?app=<id>` (or `401` when no base is known). A burnt or foreign ticket without a cookie → the same bounce. Installed app whose container is down → `502 app unreachable`.

### `GET /app/:id` and `/app/:id/`

Legacy path form: `302` to the app's proxy URL on its own port, carrying a `ticket` query param through when one is supplied. Unauthenticated without a ticket → `302 /?app=<id>`; unknown id → `404`.

### `GET /api/chat/threads`

```json
{"threads":[{"id":"t_1732…","title":"New chat","status":"idle","createdAt":1732…,"updatedAt":1732…}]}
```

Newest first. `status` ∈ `idle|running|done|cancelled|error`.

### `POST /api/chat/threads`

Body `{"title":"New chat"}` (`title` optional). `201` with the thread object.

### `GET /api/chat/threads/:id`

```json
{"thread":{…},"events":[{"seq":1,"type":"text","at":1732…,"data":{"role":"user","text":"hi"}}]}
```

Events are oldest first, capped at 1000; a fresh thread answers `[]`, never `null`. `404` for unknown ids.

### `POST /api/chat/threads/:id/messages`

Body `{"text":"add a note to PLAN.md"}`. Appends a `text` event with `data.role="user"`, sets the thread `running`, and answers `202` with that event. An agent worker picks the turn up.

### `POST /api/chat/threads/:id/cancel`

Sets `status=cancelled`; the worker cancels the provider run. `200 {"ok":true}`.

### `WS /api/chat/threads/:id/events?since=N`

Session cookie auth (WebSocket handshake carries cookies same-origin). Streams every event with `seq > N`, then live ones. Reconnect with the last seen `seq`.

Each frame is one envelope:

```json
{"seq":42,"type":"tool","at":1732…,"data":{"name":"shell","input":"go test ./...","status":"in_progress"}}
```

`type` ∈ `text|tool|question|diff|done|error`, `data` per type:

| type | data |
| --- | --- |
| `text` | `{"role":"user"\|"assistant","text":"…"}` |
| `tool` | `{"name":"shell","input":"…","status":"…"}` |
| `question` | `{"text":"…","options":["…"]?}` |
| `diff` | `{"summary":"…","patch":"…"?}` |
| `done` | `{"status":"ok"\|"cancelled"}` |
| `error` | `{"message":"…"}` |

`seq` is the SQLite rowid of the event, monotonic per database.

## Static

`/` and unknown non-`/api/`, non-`/assets/` paths serve `web/dist/index.html` (SPA fallback). `/assets/*` serves built assets; a missing build answers `503`.
