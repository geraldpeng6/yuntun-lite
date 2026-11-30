# ReCasaOS in systemd-nspawn

The CasaOS executor (`YUNTUN_EXECUTOR=casaos`) needs ReCasaOS AppManagement on the same host, answerable on loopback. `deploy/install.sh` does not install CasaOS, and the upstream installer expects to own the machine. This is the smaller path: the two services run in a Debian container, the host shares only the runtime directory and the docker socket.

## Shape

- `/var/lib/machines/casaos` — Debian bookworm minbase rootfs, nothing else lives there.
- `/run/casaos` — the runtime directory. The gateway writes `internal.secret` (`0600 root`) and `management.url` here; app-management writes `app-management.url`. The host shares it in, so the hub reads the same files through `/var/run/casaos` (a symlink to `/run`).
- No `--network-veth`: nspawn keeps the host network namespace, so the gateway's `127.0.0.1:<port>` and the app-management port are host loopback ports and the hub reaches them without a tunnel. The loopback check in the internal auth (`RealIP() == 127.0.0.1`) passes for that reason.
- `casaos-nspawn.service` starts `/start.sh` (gateway, then app-management, then it waits); `Restart=always`.

## Packages

```sh
pacman -S --needed debootstrap
mkdir -p /var/lib/machines
debootstrap --variant=minbase --arch=amd64 bookworm \
  /var/lib/machines/casaos http://deb.debian.org/debian
chroot /var/lib/machines/casaos apt-get update
chroot /var/lib/machines/casaos apt-get install -y --no-install-recommends ca-certificates
```

Releases come from [ReCasaOS/CasaOS-Gateway](https://github.com/ReCasaOS/CasaOS-Gateway/releases) and [ReCasaOS/CasaOS-AppManagement](https://github.com/ReCasaOS/CasaOS-AppManagement/releases). Take `linux-amd64-casaos-gateway-v0.4.43.tar.gz` and `linux-amd64-casaos-app-management-v0.4.135.tar.gz`, check each against the release's `checksums.txt`, then unpack both `build/sysroot` trees into the rootfs:

```sh
for f in gateway-linux-amd64.tar.gz app-management-linux-amd64.tar.gz; do
  tar xzf "$f" -C /var/lib/machines/casaos --strip-components=2 build/sysroot
done
```

`--strip-components=2` drops `build/sysroot`, so `usr/bin/casaos-*` and `etc/casaos/*.sample` land in place.

## Configuration

`/var/lib/machines/casaos/etc/casaos/gateway.ini`:

```ini
[common]
runtimepath=/run/casaos

[gateway]
port=18082
address=127.0.0.1
httpsport=0
```

`port` is what the app-management registers its routes behind; `address` keeps the gateway off the LAN; `httpsport=0` disables the gateway's own TLS because Tailscale already terminates it. Pick a free loopback port — 8081 was taken on npchy, hence 18082.

`/var/lib/machines/casaos/etc/casaos/app-management.conf`:

```ini
[common]
RuntimePath = /run/casaos

[app]
LogPath = /var/log/casaos/
LogSaveName = app-management
LogFileExt = log
AppStorePath = /DATA/AppData/casaos/appstore
AppsPath = /DATA/AppData/casaos/apps
DataPath = /DATA/AppData/casaos

[server]
appstore = https://raw.githubusercontent.com/ReCasaOS/_appstore/catalogue/store/recasaos.zip
```

`AppsPath` is where CasaOS writes `yuntun-<id>/docker-compose.yml`, one directory per installed app; `apps/<id>/compose.yaml` on the hub side stays empty. `{{data}}` volumes are still host paths under `/srv/yuntun-lite/data/appdata/<id>`, which is why the container mounts `/srv/yuntun-lite`.

`/start.sh` (mode `0755`, PID 1 of the container):

```sh
#!/bin/sh
set -eu

mkdir -p /run/casaos /var/lib/casaos /var/log/casaos
mkdir -p /DATA/AppData/casaos/apps /DATA/AppData/casaos/appstore
chmod 0755 /run/casaos

/usr/bin/casaos-gateway &
gateway=$!

i=0
while [ ! -f /run/casaos/management.url ]; do
	i=$((i + 1))
	if [ "$i" -ge 120 ]; then
		echo "casaos-nspawn: the gateway published no management.url" >&2
		exit 1
	fi
	if ! kill -0 "$gateway" 2>/dev/null; then
		echo "casaos-nspawn: the gateway exited" >&2
		exit 1
	fi
	sleep 1
done

/usr/bin/casaos-app-management -c /etc/casaos/app-management.conf &
app=$!

trap 'kill "$gateway" "$app" 2>/dev/null; wait; exit 0' TERM INT

while kill -0 "$gateway" 2>/dev/null && kill -0 "$app" 2>/dev/null; do
	sleep 2
done

echo "casaos-nspawn: a service exited, stopping the other" >&2
kill "$gateway" "$app" 2>/dev/null || true
wait
```

app-management itself waits for `management.url` and pings the gateway, but starting it only after the file exists keeps the registration out of the gateway's own start-up.

## Host directories and unit

```sh
install -d -m 0755 /run/casaos
install -d -m 0755 /DATA/AppData/casaos/apps /DATA/AppData/casaos/appstore /var/lib/casaos
```

`/etc/systemd/system/casaos-nspawn.service`:

```ini
[Unit]
Description=ReCasaOS in systemd-nspawn (yuntun-lite CasaOS executor)
Documentation=file:///srv/yuntun-lite-app/deploy/casaos-nspawn.md
Wants=network-online.target
After=network-online.target docker.service
Requires=docker.service

[Service]
Type=simple
ExecStart=/usr/bin/systemd-nspawn --quiet --keep-unit --machine=casaos \
	--directory=/var/lib/machines/casaos \
	--bind=/var/run/docker.sock \
	--bind=/DATA:/DATA \
	--bind=/run/casaos:/run/casaos \
	--bind=/var/lib/casaos:/var/lib/casaos \
	--bind=/srv/yuntun-lite:/srv/yuntun-lite \
	--resolv-conf=bind-host \
	/start.sh
Restart=always
RestartSec=3
KillMode=mixed
TimeoutStopSec=30

[Install]
WantedBy=multi-user.target
```

`systemctl daemon-reload && systemctl enable --now casaos-nspawn`.

## Verification

```sh
test -s /run/casaos/app-management.url && test -s /run/casaos/internal.secret
url=$(cat /run/casaos/app-management.url)
auth="Authorization: Internal $(cat /run/casaos/internal.secret)"
curl -fsS -o /dev/null -w '%{http_code}\n' -H "$auth" "$url/v2/app_management/compose"   # 200
curl -fsS -o /dev/null -w '%{http_code}\n' -H "$auth" "$(cat /run/casaos/management.url)/ping"  # 200
```

Then set `YUNTUN_EXECUTOR=casaos` in `deploy/.env`, rebuild, `docker compose up -d`, and confirm `msg=executor name=casaos` in the hub log. `auto` alone is enough: it picks CasaOS whenever both runtime files exist.

## Caveats

- **Root on the host.** The container is not a user namespace; root inside is root outside, and it holds `docker.sock`. Anyone who can write `/var/lib/machines/casaos` owns the host.
- **`internal.secret` is `0600 root`** and rewritten on every gateway start, so the hub container must run as root (`user: "0:0"`, already the case in `deploy/compose.yaml`) and mounts `/var/run/casaos` read-only. A non-root hub cannot read the secret and `YUNTUN_EXECUTOR=casaos` refuses to start.
- **Host loopback is shared.** The gateway and app-management ports are ordinary host ports; check them before start (`ss -ltn`). The gateway binds `address`, not `0.0.0.0`.
- **CasaOS owns the compose files.** `docker-compose.yml` under `AppsPath` is written and rewritten by AppManagement; the hub's rendered file is not kept. Do not hand-edit, and do not expect `apps/<id>/compose.yaml`.
- **The API is asynchronous.** Install and uninstall answer before the stack is up or gone; the hub polls until the state is stable. An operation started while the previous one is still settling is answered `409` and retried.
- **Not a dashboard install.** Only the gateway and app-management run; there is no message bus, UI or CasaOS user service. Events and stats routes log "address not found" and answer accordingly. Nothing in the hub path depends on them.
- **Rollback.** `YUNTUN_EXECUTOR=auto` falls back to Docker as soon as `/run/casaos` is empty; stop the unit and remove the directory to get there. Apps installed through CasaOS are not visible to the Docker executor, so uninstall them first or remove them by hand.
