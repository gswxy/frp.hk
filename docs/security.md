# Security model

[简体中文](security.zh-CN.md) · [Overview](../README.md) · [Report a vulnerability](../SECURITY.md)

FRP.HK assumes a trusted server operator and devices you administer. The administrator can change what services each device exposes, including services reachable only from that device. Run clients with the least network and OS privileges their tasks require. Keep authentication on the applications themselves.

## Administrator access

- The console and API share an HTTP listener. New configurations use `127.0.0.1:7400` by default. Check existing `web_bind` settings before upgrading. Use a [private tunnel](deploy-server.md) for remote administration. Keep this listener separate from website traffic.
- First setup uses a code from the server log. Protect the log and choose a unique administrator password. The server stores an Argon2id password hash and rate-limits setup and login. When traffic arrives through a proxy, multiple users may share the same observed IP address.
- The browser gets a 12-hour `HttpOnly`, `SameSite=Strict` session cookie. The server stores its SHA-256 hash. The `Secure` flag depends on TLS at the application. A proxy that terminates TLS should enforce secure cookies itself and preserve the expected host.
- Authenticated changes require `X-FRPHK-Requested-By: console`. The server also checks the Origin host and port when supplied. These checks do not protect a compromised browser or a stolen session.

## Device identity and recovery

1. Obtain the SHA-256 fingerprint of the server's control certificate over a trusted channel. Supply it to [enrollment](enroll-devices.md). Without this initial pin, the client trusts the first certificate it sees. A later mismatch stops the connection.
2. An enrollment token lasts 15 minutes and can be used once. The server stores its hash. The device generates an Ed25519 key pair locally and signs a fresh challenge on reconnect. The server verifies the signature with the enrolled public key.
3. Protect `device.key`, cached configuration and server data as secrets. Keep backups private, including the server's TLS key and any ACME cache. The redacted console export is only an inventory of selected configuration.
4. If a device is lost, revoke it, review its apps, visitors and routes, check for surviving direct or application sessions and rotate affected credentials. Use a fresh identity for its replacement. For a legitimate server certificate change, verify the new fingerprint independently before updating device trust.

## Who can read the traffic?

| Path | Trust boundary |
| --- | --- |
| Public TCP / UDP | The public listener accepts traffic from reachable hosts. Transport protection between device and server covers only that hop |
| Website | The HTTP proxy, including built-in HTTPS termination, handles plaintext requests and responses. A dedicated `tls` app can pass encrypted traffic to the origin |
| [Private entry](private-access.md) | The app secret authorizes entry creation. Local processes that can reach the resulting listener can use it. Prefer loopback |
| Device relay | TLS protects each control hop. The relay can read unencrypted application payloads. Use end-to-end application encryption when required |
| Direct device path | QUIC peers check the device keys supplied through the trusted server. Peers can learn each other's network addresses |
| [Virtual network](mesh.md) | Participating devices have network access subject to local policy. IPv4 ACLs allow by default and matching denies win. Keep host firewall rules in place |

## Browser direct downloads

[Smart direct](smart-direct.md) is opt-in and experimental. Only use a dedicated public, read-only origin. A browser can learn the provider's network addresses during negotiation. Access checks performed only by a front-end proxy may be absent on the direct path. If that exposure is unacceptable, disable smart direct or set `p2p_hide_origin = true` on the app.

The server binds each negotiation token to the session, app, host, observed source IP and a 90-second expiry. It passes the selected device the token's SHA-256 digest, host and expiry over its authenticated control link. The HMAC signing key stays on the server. The browser presents its token over the data channel. The provider also closes the channel at the session deadline, which can interrupt a transfer and trigger HTTP fallback.

The provider checks public asset GETs and limits response size and concurrency. The browser compares the received bytes with a SHA-256 digest from that same provider. To authenticate software downloads, verify a separately trusted publisher signature. Upgrade the server and client together and reload the site after changes.

## Operational limits

Use firewall rules to restrict each published port. The optional STUN responder answers unauthenticated UDP requests. Review its exposure and disable unused listeners. ACME, when enabled, contacts an external certificate authority. Bandwidth controls vary by [application path](publish-apps.md). Use a separate network policy for aggregate quotas. Redact tokens, private keys, session cookies, SDP and device details before sharing diagnostics.
