# Plan

Yuntun-lite is the smallest honest version of a home AI box: one admin pairs a phone or laptop browser, launches self-hosted Docker apps from a reviewed catalog, and talks to a coding agent — all behind `tailscale serve`, on one Linux host.

## Scope

In: single admin, PWA-first launcher, catalog-driven Docker installs, per-app proxy with tickets, chat threads with streamed agent events, one `hub` binary, one `agent` worker.

Out: multi-user accounts, NAS/file sharing, remote fleet management, app store federation, mobile native shells.

## Milestones

1. **M1 – skeleton (this commit).** Compiling hub, agent worker, catalog loader, SQLite schema, API contract, PWA shell, deploy scripts, CI.
2. **M2 – real agent.** Wire the codex adapter to a sandboxed workdir, add `question`/`diff` emission from patches, thread titles from first message, cancellation through process groups.
3. **M3 – catalog depth.** Health checks drive `status`, install rollback on failed health, three reviewed apps, manifest signature check.
4. **M4 – PWA.** Service worker with offline shell, install prompt, icon set, iOS safe-area polish.
5. **M5 – ops.** Log rotation, backup of `data/`, self-update of the hub image, unpair + re-pair from the UI.

## Constraints

- Only `127.0.0.1` is bound; TLS and identity come from Tailscale.
- Every app listens on a loopback port and is reachable only through the ticket-checked proxy.
- No daemon installs outside the compose project; no host packages at runtime.
- SQLite (WAL) is the only datastore, single writer, `busy_timeout` set.

## Decisions

- Ports are allocated by the hub, never typed by the admin.
- Manifests pin image tags; floating tags are a validation error.
- `one admin` is enforced by the session table, not roles: pairing stays open until the first code is used, then `GET /api/pairing` returns `code:""`.
