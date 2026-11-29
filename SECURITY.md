# Security

yuntun-lite runs Docker apps and an agent on a single host, so its security story is deliberately small and explicit. This file covers what is supported, how to report a problem, what the threat model assumes, and where the sharp edges are.

## Supported versions

| Version | Security fixes |
| --- | --- |
| `0.1.x` | yes, while the MVP line is current |
| anything older | best effort |

Version is the value compiled into the hub and shown by `GET /api/status`; there is no LTS branch yet.

## Reporting a vulnerability

Use a GitHub private advisory: **<https://github.com/geraldpeng6/yuntun-lite/security/advisories/new>**. Do not open a public issue for an unfixed vulnerability.

Include the affected version or commit, the deployment shape (OS, Tailscale, whether Docker socket is shared), reproduction steps and the impact you believe it has. Expect an initial answer within about a week; this is a small project, not a vendor with an SLA. Please keep the report private until a fix or workaround is published.

## Threat model

**Assets.** The admin session and pairing code; app data and volumes under `/srv/yuntun-lite/data`; the catalog and the compose files rendered from it; Codex credentials; the host itself, reachable through the shared Docker socket.

**Perimeter.** Tailscale is the network boundary. Nothing from the core stack binds on the LAN: the hub listens on `127.0.0.1:8096` and each app proxy on `127.0.0.1:9451-9499`, and `tailscale serve` republishes only those over HTTPS. (The optional Caddy LAN front door in `deploy/Caddyfile` is the one exception and is opt-in.) Anyone who can reach the box is assumed to have passed Tailscale identity, but is not trusted beyond that.

**Principals and credentials.**

- There is exactly one admin. Pairing trades an 8 character code for the `yuntun_sid` cookie (`HttpOnly`, `SameSite=Lax`, `Secure` with `YUNTUN_COOKIE_SECURE=1`, 30 days).
- Mutating `/api/*` requests must carry a matching `Origin` or `Referer`, and the events WebSocket checks the same, so a foreign site cannot ride the cookie.
- App ports accept a hub session, an app's `tk_<id>` cookie, or a fresh one-time `ticket`. A ticket is 64 hex characters, stored hashed, single use, valid 2 minutes, and bound to one app. The cookie is `HMAC-SHA256(hub secret, app id)`, `HttpOnly`, scoped to that app's origin and valid 1 hour; a forged cookie is refused.

**Adversaries considered.**

1. A device or user with tailnet reach but no session — must not get past pairing, the hub API or an app port without a ticket or cookie.
2. An app container — treated as untrusted. It is reachable only through its own loopback proxy port and gets `no-new-privileges`; it is framed under a CSP `frame-ancestors` owned by the launcher.
3. A malicious or compromised upstream image, and a malformed catalog manifest — the loader validates and refuses render on anything it does not understand.
4. An attacker outside the tailnet — sees nothing unless Tailscale itself is breached.

**Out of scope.** A hostile tailnet admin or host root; kernel or Docker daemon bugs; a tampered binary; side channels.

## Known limitations

- **Single admin, no multi-user.** One session table, no roles, no per-app sharing. Everyone who pairs is the same principal.
- **Shared Docker socket.** The hub mounts `/var/run/docker.sock`, because it is the component that runs compose. That socket is effectively root on the host: compromising the hub or the ability to install a catalog app means host-level container control. Mounted read-only still allows `docker run`.
- **Tailscale is the only perimeter.** Bind anything else on the host, or turn Tailscale off, and reachability changes. There is no second authentication factor; a stolen device on the tailnet can pair if the box is unpaired.
- **Ticket cookies are HMAC-signed, not revocable per cookie.** The value is derived from the hub secret and the app id, so every cookie for an app is the same value; they survive reloads for an hour. To revoke them all, delete the `meta` row `cookie_secret` (sessions survive).
- **The agent is not a sandbox.** `codex` runs inside the hub container with the container user's rights; the repo workdir is writable. A prompt-driven agent can touch what that user can reach.
- **The pairing code is a secret in `deploy/.env` and the `meta` table.** It is printed by the installer, served by `GET /api/pairing` while unpaired, and re-adopted from the environment or minted fresh on each restart until the first pairing. It remains in `.env` after pairing unless you clear it.
- **No manifest signatures and no audit log.** Catalog files are read-only in the repo and reviewed by hand; there is no signature check and no record of who installed what.
- **App origins are separate ports, not paths.** Pages get their own JS origin and CORS, and upstream `Set-Cookie` is retargeted, but browsers share one cookie jar per host across ports: the hub's `HttpOnly` `yuntun_sid` also rides requests to app ports (that is how the proxy accepts a session), and apps can collide with it, hence the `yuntun_`/`tk_` prefixes.

## Hardening checklist

Strict but minimal:

1. Keep `YUNTUN_COOKIE_SECURE=1` and reach the box only through `https://<host>.<tailnet>.ts.net:9443`.
2. Do not publish extra host ports; if you do, firewall them and put them behind Tailscale too.
3. Use Tailscale ACLs to limit which devices and users can reach the box, not just "the whole tailnet".
4. Keep `deploy/.env` at `0600` and `/srv/yuntun-lite` at `0750` owner `10001`; back them up as secrets.
5. Pair immediately after install, then clear `YUNTUN_PAIRING_CODE` and restart so the code is no longer in the environment.
6. Grant the least permissions a manifest needs; prefer no `docker.socket`, no `devices.gpu`.
7. Only install manifests you have read; images must be pinned (`repo/name:tag`), and `:latest` is rejected.
8. Leave Codex off (`YUNTUN_AGENT_PROVIDER=echo`) until you want it, and delete or guard `data/codex` — it holds plaintext credentials.
9. Back up `data/`, then update Docker, Tailscale and this project; re-run `deploy/install.sh` after pulling.
10. To fully reset access, stop the hub, delete all `sessions` rows and the `meta` row `cookie_secret`, then re-pair.
