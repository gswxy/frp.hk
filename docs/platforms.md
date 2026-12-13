# Platform support matrix

Status labels used below — be precise, this file exists to prevent
overclaiming:

- **verified**: exercised on real hardware/OS by the maintainers, core
  features exercised.
- **automated**: covered by CI (cross-compilation and/or automated
  tests). Compilation is *not* functional verification.
- **experimental**: builds and basic function confirmed, expect rough
  edges.
- **compiles**: cross-compiles from CI; no functional testing yet.
- **planned**: intended, not implemented.

Last updated: 2026-12-13, v0.1.0-alpha.

## Server (frphk-server)

| OS | Arch | Storage backend | Status |
| --- | --- | --- | --- |
| Linux | amd64 | SQLite | automated (build+tests), core verified on dev Linux |
| Linux | 386 | SQLite | compiles |
| Linux | arm (v6/v7) | SQLite | compiles |
| Linux | arm64 | SQLite | compiles |
| Linux | riscv64 | SQLite | compiles |
| Linux | loong64 | SQLite | compiles |
| Linux | mips / mipsle / mips64 / mips64le | file (`frphk_nosqlite`) | compiles; functionally intended for low-end routers |
| Windows | amd64 / 386 / arm64 | SQLite | compiles; service install needs Administrator |
| macOS | amd64 / arm64 | SQLite | compiles |
| FreeBSD | amd64 | SQLite | compiles |
| FreeBSD | 386 / arm64 | file | compiles |
| OpenBSD | amd64 | file | compiles |
| OpenBSD | arm64 | SQLite | compiles |

Notes:

- The server is meant for machines you keep running; the maintainers
  run it on Linux amd64. Treat other server targets as compiles-only
  until verified columns change.
- Architectures without a SQLite port use the atomic JSON file store.
  The `Store` interface, tests and behavior are shared; only the
  durability tooling (WAL) differs.

## Client (frphk-client)

| OS | Arch | Status |
| --- | --- | --- |
| Linux | amd64 | verified (developed and e2e-tested here) |
| Linux | 386 / arm / arm64 / riscv64 / loong64 | automated builds |
| Linux | mips* | automated builds (file-store servers only; clients do not use the store) |
| Windows | amd64 / 386 / arm64 | compiles; service management implemented via SCM, not yet exercised on real Windows |
| macOS | amd64 / arm64 | compiles; launchd plist implemented, not yet exercised on real macOS |
| FreeBSD / OpenBSD | see server table | compiles; rc.d script implemented |
| Android | arm64 | compiles as a Go library target only; APK wrapper: planned |
| iOS / iPadOS | — | planned (NetworkExtension feasibility study) |

## Feature / capability matrix

| Capability | TCP | UDP | HTTP | TLS passthrough | Private access |
| --- | --- | --- | --- | --- | --- |
| Linux client | ✅ e2e | ✅ e2e | ✅ e2e | implemented | ✅ e2e |
| Other clients | same code path; differences are limited to service management | | | | |

| Capability | Status |
| --- | --- |
| Virtual networks (异地组网), TUN, virtual IPs, subnet routes | 🚧 planned (schema + roadmap only) |
| P2P direct connections, NAT traversal | 🚧 planned |
| QUIC / KCP / WebSocket transports | 🚧 planned (TCP+TLS is the only transport today) |
| ACME automatic HTTPS | 🚧 planned; HTTPS vhost serves the self-signed cert today |
| SNI-multiplexed passthrough on one port | 🚧 planned (passthrough needs a dedicated port today) |
| Client auto-update | 🚧 planned |
| Windows MSI installer | 🚧 planned (portable archives ship today) |
| OpenWrt .ipk packages | 🚧 planned (tarball + rc.d/systemd works today) |

## Honest limitations (v0.1 alpha)

- Real-hardware verification is currently limited to Linux; every other
  platform row says exactly how much attention it got.
- Half-close semantics: when one direction of a forwarded connection
  closes, both sides close once data drains (same practical behavior as
  the reference projects' mux layers; exotic protocols relying on
  long-lived half-open sockets are untested).
- UDP forwarding is per-peer-session and drops packets rather than
  buffering unboundedly under pressure (documented UDP semantics).
- The console assumes direct access to the configured web port; a
  reverse proxy in front of it must preserve the `Host` header and pass
  through the CSRF header.
