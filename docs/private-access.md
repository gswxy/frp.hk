# Reach a private TCP service

[简体中文](private-access.zh-CN.md) · [Enroll devices](enroll-devices.md) · [Security model](security.md)

Use `stcp` when one device needs a local TCP entry to a service on another device. The provider publishes no public app port. The visitor device opens a listener instead.

## Example with two devices

1. Enroll **Storage** and **Laptop**. Check that both are online.
2. On Storage, verify that its dashboard answers on `127.0.0.1:8080`. Create an app for that address with **Invite-only** access. Save the access secret when it is shown.
3. In **Private access**, create an entry on Laptop. Select the Storage app, supply its secret and bind to `127.0.0.1:15445`.
4. On Laptop, open [the local entry](http://127.0.0.1:15445/). If it fails, inspect the client log for a bind failure, confirm both devices are online, and check that the app and visitor are enabled.

## What the secret protects

The app secret authorizes creation of a new entry. Once configured, the local listener accepts connections without prompting for the secret on each request. Other processes on the visitor device can also connect. A LAN bind extends access to other hosts that can reach the port. Keep the default loopback address and enable authentication in the application.

## Choose a path

With `p2p = true` on both clients, an authorized visitor can try a direct QUIC link. A connection can use the server relay when no direct path is ready. Test a new connection after the peer link is established. Check `GET /api/stats/direct` with an authenticated console session and compare the peer path with client logs.

Relay traffic uses separate encrypted hops. The relay can see the application data unless the application encrypts it. Use SSH or HTTPS where confidentiality from the relay matters. To require peer relay, set `relay_only = true` in the server configuration and restart during a maintenance window.

Pause or delete the visitor to stop new access. Revoke a lost device and check for outstanding application sessions. An existing direct connection may require separate termination. Test that new connections fail after revocation.
