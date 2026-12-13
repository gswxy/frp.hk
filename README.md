# FRP.HK

**A lightweight, self-hosted network connection engine: publish local
services to the internet, share applications privately, and (soon) mesh
your devices across locations — all managed from one web console.**

[中文文档](README.zh-CN.md) · [Website](https://frp.hk) · [Releases](https://github.com/gswxy/frp.hk/releases)

> **Status: v0.1 alpha, under active development.** The public
> forwarding core is implemented and covered by end-to-end tests.
> Mesh networking (异地组网) and P2P direct connections are under
> development and honestly marked as such. Do not use this for critical
> infrastructure yet.

FRP.HK is an independent open-source project (Apache-2.0). It is not an
official distribution of, or affiliated with, the original
[FRP](https://github.com/fatedier/frp) — FRP's architecture was studied
as a reference, and FRP.HK aims for the same breadth of platform
support while shifting the operation model: **one server you deploy,
one background client per device, everything else configured in a web
console.**

## How it works

```
                        ┌──────────────────────────┐
  phone / visitor ──────▶  your server (frphk-server)
                        │  · control plane (TLS)    │
                        │  · public ports           │
                        │  · HTTP vhost routing     │
                        │  · embedded web console   │
                        └────────────┬─────────────┘
                                     │ TLS + multiplexed streams
              ┌──────────────────────┼──────────────────────┐
              ▼                      ▼                      ▼
        frphk-client            frphk-client            frphk-client
        (home server)           (NAS / router)          (office PC)
```

- **frphk-server** — a single binary you install on your own VPS or
  home server. It stores configuration in SQLite, exposes your
  published applications on public ports, and serves the embedded web
  console.
- **frphk-client** — a headless background service for every device.
  It enrolls once with a one-time token, then receives its
  configuration from the server: no config files to edit, no
  re-installation when something changes.
- **frp.hk (this website repo) serves only documentation and
  downloads.** Deployed software never contacts it.

## What works today

| Capability | Status |
| --- | --- |
| TCP forwarding (games, SSH, RDP, ...) | ✅ implemented, e2e-tested |
| UDP forwarding | ✅ implemented, e2e-tested |
| HTTP reverse proxy routed by Host / subdomain, visitor IP preserved | ✅ implemented, e2e-tested |
| TLS passthrough ports | ✅ implemented |
| Private access ("invite only" applications, STCP-style) | ✅ implemented, e2e-tested |
| One-time enrollment tokens, device revoke/rename | ✅ implemented, e2e-tested |
| Config versioning with apply-acknowledge and rollback to last-known-good | ✅ implemented, e2e-tested |
| Server-enforced per-connection bandwidth limits | ✅ implemented, e2e-tested |
| Local health checks with truthful status in the console | ✅ implemented |
| Embedded bilingual console (简体中文 / English) | ✅ implemented |
| Native services: systemd / launchd / rc.d / Windows SCM | ✅ implemented |
| Mesh networking (异地组网, virtual IPs, subnet routes) | 🚧 under development |
| P2P direct connections (NAT traversal) | 🚧 under development |
| QUIC/KCP/WebSocket transports | 🚧 planned |
| Android / iOS clients | 🚧 planned |
| ACME automatic HTTPS | 🚧 planned (self-signed cert + port-based access works today) |

Detailed, honest per-platform status: [docs/platforms.md](docs/platforms.md).

## Quick start

### 1. Deploy the server

```sh
# Linux server with systemd (script installs binary + service):
sudo sh -c "$(curl -fsSL https://frp.hk/install-server.sh)"
# or download manually from Releases and run:
frphk-server run
```

First start prints a **one-time setup code** and serves the console on
port 7400. Open `http://<server>:7400`, enter the code, set your admin
password. Ports 7000 (device control plane) and 7400 (console) should
be open in your firewall; enable published application ports as you
create apps. Put the console behind your reverse proxy or an SSH tunnel
if it must not be reachable directly from the internet.

### 2. Enroll a device

In the console: **Add device** → copy the command it shows, run it on
the device:

```sh
frphk-client enroll --server your-server.example.com:7000 \
    --token <one-time-token> --fingerprint <server-fingerprint>
frphk-client service install && frphk-client service start
```

### 3. Publish an application

Console → **Publish application** → pick the device, pick a template
(Minecraft, SSH, web service, ...) or enter the local address, decide
who can access, done. The console shows the public address and the
real-time status (device online ≠ application actually answering — the
console distinguishes these).

## Why this exists (design goals)

- **Self-hosted only.** No accounts, no shared nodes, no vendor. Your
  server, your data, your traffic. Nothing ever phones home.
- **Lower friction than config files.** The server is the single source
  of truth; clients are dumb, auditable executors.
- **Truthful status.** The console separates *device online*,
  *config applied*, *forwarding active* and *local application
  answering* — four different facts that tools often blur into one
  green dot.
- **Honest performance.** Resource use is a stated goal (the client
  daemon idles in the tens of MB, not hundreds), and benchmark
  methodology plus reproducible scripts live in [bench/](bench/).
  No benchmark numbers are claimed until they are reproduced with the
  published scripts.
- **Platform breadth without regression.** The release matrix covers
  linux/{amd64,386,arm,arm64,riscv64,loong64,mips*}, windows/{amd64,386,arm64},
  darwin/{amd64,arm64}, freebsd, openbsd — see
  [docs/platforms.md](docs/platforms.md) for what is *verified* versus
  *compiles*.

## Security model (short version)

Device identity = ed25519 keypair generated on the device; the server
never sees private keys. Enrollment uses short-lived one-time tokens.
Clients pin the server certificate fingerprint shown at enrollment, so
TLS is safe without a public CA. Console sessions, enrollment tokens
and access secrets are stored hashed; plaintext secrets are displayed
exactly once. Bandwidth and port allocation are enforced server-side.
No telemetry. Full model: [docs/security.md](docs/security.md).

## Documentation

- [Server deployment](docs/deploy-server.md)
- [Device enrollment](docs/enroll-devices.md)
- [Publishing applications](docs/publish-apps.md)
- [Private access](docs/private-access.md)
- [Platform support matrix](docs/platforms.md)
- [Security model](docs/security.md)
- [Benchmarks](bench/README.md)
- [Compatibility notes vs. original FRP](docs/frp-compat.md)

## License

Apache-2.0. Third-party components are listed in [NOTICE](NOTICE).
FRP.HK is an independent project and is not endorsed by the FRP
authors.
