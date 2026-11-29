# Plan

Yuntun-lite is the smallest honest version of a home AI box: one admin pairs a phone or laptop browser, launches self-hosted Docker apps from a reviewed catalog, and talks to a coding agent — all behind `tailscale serve`, on one Linux host.

## Status

MVP. The hub, agent worker, catalog, per-app proxy and deploy path are implemented and covered by tests. The deploy e2e loop was green on its last run and is pending re-verification after the security-review fixes. Default agent provider is `echo`; `codex` is opt-in. One admin, Tailscale perimeter, no native shells, no push, no NAS.

## Scope

In: single admin, PWA-first launcher, catalog-driven Docker installs, per-app loopback proxy with tickets, chat threads with streamed agent events, one `hub` binary, one `agent` worker.

Out: multi-user accounts, NAS/file sharing, remote fleet management, app store federation, mobile native shells, push notifications.

## Milestones

1. **M0 – scaffold. DONE.** Module, CI, SQLite schema, API routing, PWA shell, deploy scripts, Tailscale/`serve` installer.
2. **M1 – catalog, proxy, agent. DONE.** Strict manifest validation and compose render; one loopback proxy port per app with single-use tickets and HMAC `tk_<id>` cookies; ticketed launcher framing; queued echo worker, codex adapter, event stream and cancellation.
3. **Deploy e2e. GREEN, PENDING RE-VERIFICATION.** `deploy/e2e.sh` last passed; re-run it after the recent security fixes before calling the release deployable.
4. **M2 – real agent. NOT STARTED.** Sandbox the codex workdir, emit `question`/`diff` from patches, derive thread titles from the first message, cancel through process groups.
5. **M3 – catalog depth. NOT STARTED.** Health drives `status`, install rollback on failed health, three reviewed apps, manifest signature check.
6. **M4 – PWA. NOT STARTED.** Offline shell service worker, install prompt, icon set, iOS safe-area polish.
7. **M5 – ops. NOT STARTED.** Log rotation, `data/` backup, hub self-update, unpair + re-pair from the UI.

## Constraints

- Only `127.0.0.1` is bound; TLS and identity come from Tailscale.
- Every app listens on an allocated loopback port (`9451-9499`) and is reachable only through the ticket-checked proxy on that port.
- No daemon installs outside the compose project; no host packages at runtime.
- SQLite (WAL) is the only datastore, single writer, `busy_timeout` set.

## Decisions

- Ports are allocated by the hub, never typed by the admin.
- Manifests pin image tags; floating tags are a validation error.
- `one admin` is enforced by the session table, not roles: pairing stays open until the first code is used, then `GET /api/pairing` returns `code:""`.
- Apps get their own origin (port) instead of a path prefix so their cookies and absolute redirects stay on their own origin; the launcher still gates entry with a ticket.
