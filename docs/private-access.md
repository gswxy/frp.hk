# Private access (私密访问)

Sometimes you want to share one application — a NAS file share, a
home-automation dashboard, a dev server — **without opening a public
port**. FRP.HK calls this *private access* (kind `stcp`).

## How it works

1. Publish the application with access type **仅限受邀的人 / invite
   only**. The server generates an access secret; it is displayed once.
   No public port is opened.
2. On another enrolled device, create a **visitor** (私密访问入口):
   pick the device, pick the target application, pick a local port.
3. Anyone using that device connects to `localhost:<port>` and reaches
   the remote application as if it ran locally.

The server brokers the connection between the two devices. Both hops
are TLS-protected; the visitor device must hold a valid, admin-created
visitor configuration — a stranger cannot guess their way in, and
revoking either device kills access immediately.

## Guarantees and limits (honest version)

- ✅ No public exposure of the protected application.
- ✅ Device-level authorization: visitors exist only where you created
  them and can be paused/removed from the console.
- ✅ Immediate revocation (remove the visitor, or revoke a device).
- ⚠️ The server sees the relayed bytes: traffic is encrypted hop-by-hop
  (visitor↔server, server↔provider) inside the multiplexed TLS
  channel, but the server is a relay, not an end-to-end endpoint.
  True end-to-end encryption between visitor and provider is planned
  for the mesh milestone. For anything where the relay must not be
  able to read the payload, use application-level encryption (SSH,
  HTTPS) on top — which most file shares and dashboards already do.
- ⚠️ Direct (P2P) connections that bypass the relay are planned; today
  all private access traffic relays through your server.

## Typical setup: reach home NAS from the office

1. Home NAS device: publish `127.0.0.1:5000` (or the SMB/SSH port) as
   **invite only**.
2. Office PC device: add visitor "office → home-nas files", local port
   15445, bind `127.0.0.1` (default; keeps it off the office LAN).
3. Office PC: open `http://localhost:15445`.

Bind address note: `127.0.0.1` exposes the visitor only to the device
itself. Binding a LAN address shares access with that LAN — do that
deliberately, e.g. a home gateway sharing one service to the household
LAN, not to expose your office colleagues.
