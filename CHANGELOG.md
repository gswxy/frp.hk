# Changelog

All notable changes to FRP.HK are documented here. Dates are UTC.
Format follows Keep a Changelog; versioning follows Semantic Versioning.

## Unreleased (v0.1.0-alpha)

Initial public development release. Status: **alpha** — core forwarding
is real and tested; several subsystems (mesh networking, P2P direct
connections, mobile clients) are under active development and honestly
marked as such. Do not rely on this release for critical infrastructure.

### Added

- Wire protocol v1: TLS control channel with fingerprint pinning,
  ed25519 device authentication, multiplexed data streams.
- Server: device enrollment with one-time tokens, versioned config push
  with acknowledgements and snapshots, public TCP/UDP listeners,
  Host-routed HTTP reverse proxy with visitor IP headers, TLS
  passthrough ports, private-access (STCP) brokering, server-enforced
  per-connection bandwidth limits, live per-app statistics.
- Client: background daemon with atomic config application and
  rollback, lazy local forwarders, UDP peer multiplexing, visitor
  endpoints for private access, local health checks with status
  reporting, jittered exponential reconnect, last-known-good fallback.
- Storage: pure-Go SQLite backend plus an atomic JSON file backend for
  architectures without a SQLite port (`frphk_nosqlite` build tag).
- Management API: argon2id authentication with rate limiting, CSRF
  protection, hashed session/token storage, backup export.
- Web console (embedded, bilingual zh-CN/English): single-workspace UI
  for devices, published applications and private access.
- Native service management: systemd, launchd, rc.d, Windows SCM.
- CI: format/vet/test/race, cross-platform build matrix, console build.
- Release pipeline: checksummed archives for 22 OS/arch combinations,
  optional minisign signatures, optional SBOM.
