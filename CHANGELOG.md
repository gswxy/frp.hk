# Changelog

[简体中文](CHANGELOG.zh-CN.md) · [Overview](README.md) · [Platform matrix](docs/platforms.md)

## [v0.2.0-alpha.1](https://github.com/gswxy/frp.hk/releases/tag/v0.2.0-alpha.1) · 2026-12-15

### Before upgrading

- Back up the [server configuration and data](docs/deploy-server.md). Use matching server and client binaries. The browser signaling format has changed. Reload test pages after upgrading.
- New console configurations default to `127.0.0.1:7400`. Review existing `web_bind` values. Remote administrators can use SSH port forwarding.
- Keep the access key shown when creating an STCP app. Adding a private entry now requires that key. Review previously configured entries and local listener addresses.

### Added

- Hybrid Kernel with optional QUIC control, direct device connections, UDP reachability probes and server relay.
- Experimental [virtual network](docs/mesh.md) with TUN, IPv4 address assignment, subnet advertisements, ACLs and relay policy.
- Experimental [smart direct](docs/smart-direct.md) for public static downloads. The initial page uses HTTP(S). Eligible later requests can use WebRTC with a Service Worker, a single byte range, SHA-256 verification and HTTP fallback.
- HTTPS termination with certificate files or optional ACME, direct-path statistics, server memory configuration and client `log_level`.
- A local packaging command for 20 targets and an [alternating TCP echo benchmark](bench/README.md).
- Experimental [mobile clients](docs/mobile.md) with a Go relay core and IPv4 peer routes. The Android test APK was built locally. iOS and HarmonyOS still need platform verification.

### Changed and fixed

- Validate applications before create, update or enable. Isolate invalid stored applications on reconnect so other services can receive their configuration. Show application errors in the console.
- Preserve TCP half-close on forwarded paths. Serialize concurrent mesh relay frames and test bulk delivery with interleaved keepalives.
- Refresh peers on mesh membership changes, enforce relay policy and apply matching IPv4 denies ahead of allows.
- Check private entry secrets and listener ports. Limit public HTTP streams at the server and browser transfers at the provider when `max_mbps` is set.
- Route browser signaling by host and advertise the configured STUN address. Bind negotiations to one app, host and observed source IP. Keep the signing key on the server, limit active sessions and reject ineligible asset requests.

### Verification scope

Field checks covered one 18 MiB Linux TUN relay transfer and Chrome direct downloads with ranges and fallback. The Chrome test used a localhost secure context over SSH. A successful local test cannot establish public-network reliability. Confirm bulk transfers on the intended network before relying on mesh or smart direct. IPv6 remains unverified on a real network.

## v0.1.0-alpha · Initial development

- Introduced TLS control, fingerprint pinning, Ed25519 device identities, one-time enrollment and versioned configuration with acknowledgements.
- Added public TCP, UDP and HTTP forwarding, dedicated TLS passthrough, private TCP entries, local health checks, reconnects and per-app statistics.
- Added the embedded bilingual console, authenticated administration API, redacted configuration export, SQLite and JSON storage, native service management, build checks and packaging.
