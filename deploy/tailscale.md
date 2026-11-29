# Tailscale

The hub binds `127.0.0.1:8096` only. Tailscale is the whole perimeter: TLS, identity and reachability. There is no other listener.

## Serve the hub over HTTPS

```sh
tailscale serve --bg --https=9443 http://127.0.0.1:8096
```

`--bg` keeps the mapping after the shell exits. The box is then reachable at `https://<host>.<tailnet>.ts.net:9443` from any device in the tailnet, with a real certificate.

## Check it

```sh
tailscale serve status          # prints the 9443 -> 127.0.0.1:8096 mapping
tailscale status                # box online, devices visible
curl -fsS https://<host>.<tailnet>.ts.net:9443/api/status
```

`/api/status` needs no session and answers `{"version":…,"paired":…,"hostname":…}`, so a 200 proves TLS, the proxy hop and the hub in one go.

## Turn it off

```sh
tailscale serve --https=9443 off
```

## Notes

- `tailscale serve` proxies HTTPS to plain HTTP on loopback, so `.env` must keep `YUNTUN_COOKIE_SECURE=1`; the browser sees TLS and the `sid` cookie stays `Secure`.
- Anyone in the tailnet reaches the hub, but pairing (`/api/pair`) still gates the API; uninvited devices only see the pairing screen.
- MagicDNS must be on (`tailscale up --accept-dns`) for the `.ts.net` name. The literal tailnet IP `https://100.x.y.z:9443` works too.
- Do not also publish 8096 on the LAN unless you mean to skip Tailscale.
