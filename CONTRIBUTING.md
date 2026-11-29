# Contributing

Small project, narrow scope. Read [docs/PLAN.md](docs/PLAN.md) and [docs/API.md](docs/API.md) before changing behaviour; the API doc is the contract.

## Toolchain

- Go 1.23 (the module and CI pin it; newer toolchains are fine until they break the build)
- Node 22 with npm (the web build and CI pin it)
- Linux with Docker and shellcheck for the deploy scripts; macOS works for the Go and web parts

## Build and test

```sh
make build                 # hub + agent + web
go vet ./...
go test ./...
npm --prefix web run typecheck
npm --prefix web test
gofmt -l .                 # must print nothing
shellcheck deploy/*.sh
docker compose -f deploy/compose.yaml config --quiet
deploy/install_test.sh     # installer helpers, no host needed
```

CI runs gofmt, `go vet`, the Go tests, the web build, shellcheck, compose validation and a Dockerfile lint; `deploy/e2e.sh` runs on pushes to `main` and needs free `8096` and `9451-9499`.

Local dev: `make run` starts the hub on `127.0.0.1:8096` (with the worker and the default `echo` provider), `make run-agent` starts only the standalone worker (which upgrades an empty provider to `codex`), and `make dev` serves the PWA on `:5173` with `/api` and `/app` proxied to the hub.

## App catalog

Manifests live in `catalog/apps/<id>/app.yaml` and are read-only input. To add one:

1. Pick a lowercase dashed `id` (3–40 chars) equal to the directory name.
2. Fill `name`, `description`, `category`, `icon`, `web` (`service`, container `port`, `path`) and a `health` probe.
3. Declare only the permissions the stack needs: `net.egress`, `storage.share`, `docker.socket`, `devices.gpu`. A stack that uses `{{share}}` or the Docker socket needs the matching grant at install.
4. Prompt for the settings the image needs under `fields`; mark credentials `secret: true` and give safe defaults. A self-referential default becomes a random secret.
5. Write the whole compose stack under `compose:` — pinned `repo/name:tag` image, `health`-backed readiness, and a named network declared in `compose.networks` that every service joins (`app` is added to all services at render). Do **not** author `ports:`; the hub publishes only `web.port` on loopback. `{{data}}`, `{{share}}`, `{{url}}` and `{{field.KEY}}` are the only placeholders.
6. Run `go test ./internal/catalog`, then `make run`, pair in the browser, install it once and check the rendered `apps/<id>/compose.yaml` and the app URL.
7. One manifest per PR, with a note on the image, its licence and default credentials.

The loader rejects anything it cannot validate and refuses the whole catalog, so a broken manifest fails tests loudly.

## Code

- `httpapi` routes and shapes only; SQL stays in `store`; no package imports `httpapi`.
- Bind loopback only. A new listener needs a port from the proxy range and an entry in `deploy/install.sh`.
- Keep the agent provider interface behind `BuildProvider`; `echo` stays the deployment default, `codex` opt-in. The standalone `cmd/agent` worker upgrades an empty provider name to `codex`; the hub does not.
- No host packages at runtime and no daemon installs outside the compose project.

## Commit style

Conventional, imperative, lowercase, scoped where it helps: `fix(proxy): …`, `feat(catalog): …`, `docs: …`. Body explains why, not what. Keep a commit one change; tests come with the behaviour they cover. Do not mix formatting sweeps into feature commits.

## Multi-user

The MVP is one admin by design. Do not add accounts, roles or per-app sharing unless the change is small and the maintainer asked for it; update `docs/API.md` and `docs/PLAN.md` first if you do.

## Security

Report unfixed vulnerabilities privately, per [SECURITY.md](SECURITY.md); ordinary PRs can discuss security in the open.
