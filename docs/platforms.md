# Platform and verification matrix

[简体中文](platforms.zh-CN.md) · [Overview](../README.md) · [Server deployment](deploy-server.md) · [Mobile clients](mobile.md)

## Build targets for v0.2.0-alpha.1

The [release script](../scripts/build-release.sh) targets **20 OS and CPU combinations**. Each archive includes a server and a client. The storage column refers to the server. Building an archive alone says nothing about service startup, forwarding, drivers or TUN permissions on that OS.

| OS | SQLite | JSON file store | Runtime evidence |
| --- | --- | --- | --- |
| Linux | `amd64` | — | Field checks for TCP, UDP, HTTP, private access, [one mesh relay transfer](mesh.md) and [Chrome direct downloads](smart-direct.md) |
| Linux | `386`, `armv7`, `arm64`, `riscv64`, `loong64` | `mips`, `mipsle`, `mips64`, `mips64le` | Build targets only |
| Windows | `amd64`, `386`, `arm64` | — | Build targets only |
| macOS (`darwin`) | `amd64`, `arm64` | — | Build targets only |
| FreeBSD | `amd64` | `386`, `arm64` | Build targets only |
| OpenBSD | `arm64` | `amd64` | Build targets only |

The builds use `CGO_ENABLED=0`. The `armv7` archive uses `GOARCH=arm GOARM=7`. The JSON backend is selected with `-tags frphk_nosqlite`. Keep the backend consistent during upgrades. Switching binaries does not convert an existing database.

- **OpenWrt and NAS devices** need a compatible Linux ABI, CPU variants and operating environment. Check endianness, floating-point support, startup mechanism, storage and available RAM on the actual device. The script produces no dedicated firmware package.
- **Native services** have code for systemd, Windows SCM, launchd and BSD rc.d. Verify installation, restart, permissions, paths and removal on the target system separately.
- **Mesh** depends on a working TUN driver and network privileges. Each system needs its own [mesh test](mesh.md). The archives do not bundle third-party TUN drivers.
- **IPv6** has no real-network verification. The mesh allocator supports IPv4. [Mobile clients](mobile.md) have a separate build and verification matrix. The Android test APK is outside these 20 release targets.

## Reproduce a build

From a clean source checkout on Linux, use Go 1.26.4, Make, Bash, tar, gzip, zip and sha256sum. The embedded console is included. After source changes to the UI, run `make console` with Node.js and npm before building. Start packaging with a clean `dist/` directory.

```sh
make release VERSION=v0.2.0-alpha.1
(cd dist && sha256sum -c checksums.txt)
```

The full run writes `dist/frphk-<os>-<arch>.tar.gz`, additional Windows ZIP files and `dist/checksums.txt`. For a single build, use `TARGET=linux/arm64 COMPILE_ONLY=1 make release VERSION=v0.2.0-alpha.1`. This skips archives and the full checksum manifest. The local command does not publish anything.

## Verify a target

1. Record the OS, CPU, build version and backend. Start a clean instance. Complete setup and [enroll a device](enroll-devices.md).
2. Test a TCP stream in both directions, a UDP round trip, HTTP Host routing, a private entry and device revocation. Compare file digests. Restart and check whether configuration and device identity survive.
3. Test optional QUIC, TUN and [browser direct](smart-direct.md) separately. Record the actual route, fallback behavior, permissions and duration. Keep loopback, controlled LAN and public-network results separate.

On a development host the following commands exercise the default and JSON backends and the local relay and peer tests. The opt-in browser test has [additional requirements](smart-direct.md).

```sh
go test ./... -count=1 -timeout 180s
go test -tags frphk_nosqlite ./... -count=1 -timeout 180s
go test ./client -run '^TestMeshRelayConcurrentBulk$' -count=1
go test ./internal/punch -run '^TestBulkStreamDirect$' -count=1
```
