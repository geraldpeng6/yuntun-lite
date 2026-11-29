# API

The hub's HTTP surface. One admin, cookie session, JSON everywhere.

Base: same origin as the hub (`http://127.0.0.1:8096` locally, `https://<box>.ts.net:9443` through `tailscale serve`).

## Auth model

| Route | Credential |
| --- | --- |
| `GET /api/pairing` | none |
| `POST /api/pair` | pairing code in body |
| `/app/:id/*` | valid one-time `ticket` query param, or the app's ticket cookie, or a session |
| everything else under `/api/` | session cookie |

- Session cookie `sid`: `HttpOnly`, `SameSite=Lax`, `Path=/`, 30 days, `Secure` when `YUNTUN_COOKIE_SECURE=1`.
- Unauthenticated API calls answer `401 {"error":"unpaired"}`.
- Pairing code: 8 chars `XXXX-XXXX`, case-insensitive, printed once to the hub log, rotated on restart while unpaired.
- A ticket is `POST /api/apps/:id/ticket`'s token: 64 hex chars, hashed at rest, single use, 2 minutes TTL. First `/app/:id/...` hit with `?ticket=` burns it and sets cookie `tk_<id>` (1 hour, path `/app/<id>/`).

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
- `permissions` ⊆ `net.egress`, `storage.share`, `docker.socket`, `devices.gpu`. A permission may be written as `{name, why}`.
- field keys are unique and match `[A-Za-z_][A-Za-z0-9_]*`; every field has a label.
- every compose service needs a pinned `image` (`repo/name:tag`) and a network declared under `compose.networks`; the stack must declare `app` and each service joins it.
- no authored `ports:`; the hub publishes `web.port` alone.
- allowed placeholders are `{{data}}`, `{{url}}` and `{{field.KEY}}`; every `field.` reference must be declared.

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

No auth. Body `{"code":"K7QM-3ZPA","name":"jiale"}`; `name` defaults to `admin`. On success sets `sid` and returns `200 {"ok":true}`. Wrong code: `403`. Ten failures in a row rotate nothing; the code stays valid until restart.

### `GET /api/apps`

Catalog merged with install state. `fields`/`perms` come from the manifest.

```json
{"apps":[{"id":"immich","name":"Immich","summary":"…","description":"…","category":"media",
  "icon":"https://…","web":{"service":"server","port":2283,"path":"/"},"version":"v3.4.2",
  "perms":[{"name":"net.egress"}],
  "fields":[{"key":"POSTGRES_PASSWORD","label":"Database password","required":false,"secret":true,"default":"{{field.POSTGRES_PASSWORD}}"}],
  "installed":true,"status":"running","port":9410}]}
```

`status` is `running` or `error` and only present when `installed`.

### `GET /api/apps/:id`

One catalog entry, same fields plus `"app"` (the stored record) when installed. `404` for unknown ids.

### `POST /api/apps/:id/install`

Body `{"fields":{"POSTGRES_PASSWORD":"…"},"permissions":["net.egress"]}` (legacy `perms` is accepted). Unknown body keys are rejected.

Hub allocates a loopback port (`web.port`, else first free ≥ 9100), renders `apps/<id>/compose.yaml`, runs `docker compose -p yuntun-<id> up -d --build`, records the app.

```json
{"ok":true,"status":"running","port":9410,"url":"https://box.ts.net:9443/app/immich/"}
```

`url` is `<YUNTUN_PUBLIC_BASE>/app/<id><web.path>`; the base defaults to `http://127.0.0.1:8096`.

- `400` missing required field, an undeclared permission, or a render error.
- `409` no free port.
- `502` compose failed; the row is still stored with `"status":"error"` and `"ok":false`.

Re-install of an installed id re-renders and re-ups it with the new values.

### `DELETE /api/apps/:id?purge=1`

`docker compose down` plus a label sweep (`yuntun.app=<id>`) for stray containers, drops the row, removes `compose.yaml`. With `purge=1` also `-v` and deletes the app data dir. `200 {"ok":true}`; `404` when not installed.

### `POST /api/apps/:id/ticket`

```json
{"url":"/app/open-webui/?ticket=9f1c…"}
```

`404` when not installed.

### `/app/:id/*`

Reverse proxy to the app's `127.0.0.1:<port>`. Path prefix is stripped; `Host` becomes the upstream. Response rewriting: `Set-Cookie` paths prefixed with `/app/<id>/`, relative `Location` prefixed the same way, `X-Frame-Options` dropped, `Content-Security-Policy: frame-ancestors 'self'; base-uri 'self'` set so the launcher can frame it.

Unauthenticated request without ticket → `302 /.?app=<id>`. Installed app whose container is down → `502`.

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

Events are oldest first, capped at 1000. `404` for unknown ids.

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
