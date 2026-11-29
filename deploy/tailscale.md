# Tailscale

The hub binds `127.0.0.1:8096` and every installed app gets a loopback proxy listener on `127.0.0.1:9451-9499`. Tailscale is the whole perimeter: TLS, identity and reachability. There is no other listener.

## Serve the hub and the app ports over HTTPS

`install.sh` runs this; by hand:

```sh
tailscale serve --bg --https=9443 http://127.0.0.1:8096
for p in $(seq 9451 9460); do tailscale serve --bg --https=$p http://127.0.0.1:$p; done
```

`--bg` keeps the mappings after the shell exits. The box is then reachable at `https://<host>.<tailnet>.ts.net:9443` from any device in the tailnet, with a real certificate; app `N` opens on `https://<host>.<tailnet>.ts.net:945<N>`.

## Check it

```sh
tailscale serve status          # 9443 -> 8096 and 9451-9460 -> themselves
tailscale status                # box online, devices visible
curl -fsS https://<host>.<tailnet>.ts.net:9443/api/status
```

`/api/status` needs no session and answers `{"version":…,"paired":…,"hostname":…}`, so a 200 proves TLS, the proxy hop and the hub in one go.

## Turn it off

```sh
tailscale serve reset
```

## Notes

- `tailscale serve` proxies HTTPS to plain HTTP on loopback, so `.env` must keep `YUNTUN_COOKIE_SECURE=1`; the browser sees TLS and the `sid` cookie stays `Secure`.
- App ports are served one to one: the external port equals the local proxy port, so app URLs the hub prints work unchanged.
- Anyone in the tailnet reaches the hub, but pairing (`/api/pair`) still gates the API; uninvited devices only see the pairing screen. An app needs its own ticket or session.
- MagicDNS must be on (`tailscale up --accept-dns`) for the `.ts.net` name. The literal tailnet IP `https://100.x.y.z:9443` works too.
- Do not also publish 8096 on the LAN unless you mean to skip Tailscale.
