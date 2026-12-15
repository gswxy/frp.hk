# Moving from frp

[简体中文](frp-compat.zh-CN.md) · [Publish applications](publish-apps.md)

FRP.HK is an independent project, unaffiliated with [frp](https://github.com/fatedier/frp). Its device protocol and configuration are incompatible with `frpc` and `frps`. Use a matching `frphk-client` and `frphk-server` pair. There is no automatic import of frp TOML files.

| Familiar concept | FRP.HK configuration |
| --- | --- |
| TCP / UDP proxy | `tcp` or `udp` app, local address and a public port |
| Website by hostname | `http` app with custom domains or a subdomain, plus an HTTP(S) virtual host listener |
| Website TLS | Certificate files or ACME for the HTTP(S) listener. For raw TLS use a dedicated `tls` port |
| STCP service and visitor | Invite-only `stcp` app and an authorized local entry on another enrolled device |
| Peer path | Optional direct QUIC for private access and mesh. Server relay available |
| Transport | TCP with TLS by default or optional QUIC control after enrollment |
| Administration | Built-in web console, one-time enrollment tokens and per-device keys |

## Migrate one route at a time

1. Inventory local addresses, ports, hostnames, certificates and access requirements. Keep the original deployment available for rollback.
2. Deploy FRP.HK on a separate host or unused ports. Enroll each device with a fresh identity.
3. Recreate applications in the console. Test them with temporary hostnames or a Host header, including a request through every private entry.
4. Switch traffic only after checking monitoring, authentication, application behavior and rollback. Preserve the previous configuration until the migration is complete.

No compatibility is claimed for frp plugins, KCP, WebSocket control, private UDP or multiplexing multiple TLS passthrough apps on a single port.
