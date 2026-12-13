# Compatibility notes vs. original FRP

FRP.HK is an independent project. This page states plainly what is
compatible with the original [FRP](https://github.com/fatedier/frp) and
what is an equivalent-but-different mechanism, so nobody is misled.

## Relationship

- Not a fork, not an official distribution, no shared code.
- FRP's architecture (control connection + work connections, proxy
  types, plugin model) was studied as the primary reference; several
  mechanisms here are direct equivalents with different wire formats.

## Config and protocol compatibility

| Aspect | Status |
| --- | --- |
| FRP TOML config import | ❌ not compatible (server-side config model is different) |
| frpc connecting to a FRP.HK server | ❌ wire protocols are unrelated |
| frphk-client connecting to a frps server | ❌ likewise |
| Concept mapping | ✅ documented below |

There is **no** claim of drop-in compatibility, and none should be
inferred from the name.

## Concept mapping (FRP → FRP.HK)

| FRP concept | FRP.HK equivalent | Notes |
| --- | --- | --- |
| `frps` + `frpc` TOML configs | server web console as the single source of truth | config lives server-side, versioned, pushed to clients |
| tcp / udp proxies | apps of kind `tcp` / `udp` | equivalent behavior |
| vhostHTTP/vhostHTTPS + subdomain_host | `http` apps + `subdomain_host` setting | Host-routed reverse proxy; `X-Forwarded-For` preserved |
| https (terminate) | 🚧 planned with ACME; today TLS front door uses the pinned self-signed cert | |
| `tls` passthrough proxy | `tls` app kind on a dedicated port | SNI multiplexing on one port: planned |
| stcp + secret key | `stcp` app + server-issued access secret + visitor | visitors are configured server-side, no local secret file |
| sudp | 🚧 planned (UDP private access) | |
| xtcp (P2P) | 🚧 planned (NAT traversal milestone) | today all private access relays |
| tcpmux (HTTP CONNECT) | ❌ not planned for now | niche; re-evaluate on demand |
| client plugins (static_file, unix_domain_socket, http_proxy...) | 🚧 partial roadmap | unix socket forwarding and static file serving are candidates |
| server plugins (HTTP APIs into auth) | ❌ different model (built-in console/API) | |
| kcp / quic / websocket transports | 🚧 planned | TCP+TLS only today |
| token auth | one-time enrollment tokens + device keys | different trust model, stronger |
| dashboard | embedded console | same idea, product-level redesign |
| health check | built-in local health probes | on by default, feeds real console status |
| bandwidth limit | per-app Mbps, server-enforced | same enforcement point |

## Where FRP.HK intentionally differs

- **Operational model**: FRP treats the config file as truth; FRP.HK
  treats the server database as truth and pushes versioned configs to
  devices, with apply-acknowledge and last-known-good rollback.
- **Status honesty**: the console distinguishes device online / config
  applied / forwarding active / local app answering — FRP's dashboard
  conflates several of these.
- **Security defaults**: device identity keys, fingerprint pinning and
  hashed-at-rest secrets are the default, not opt-ins.

## Migration

Moving from FRP: recreate your proxies as applications in the console
(a typical FRP TOML maps 1:1 to a few apps). Automated TOML import is
on the roadmap. Devices cannot reuse frpc identities; they enroll
fresh.
