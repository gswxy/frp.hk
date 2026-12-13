# Publishing applications (发布应用)

"Publishing" makes a service that runs on one of your devices reachable
through your server. The console calls these **已发布的应用 / published
applications**; you never need to know the words tunnel, proxy or
mapping.

## The three questions the console asks

1. **Where does the application run?** (device + local address, e.g.
   `127.0.0.1:25565`)
2. **How should the internet reach it?**
   - *Public port* — a TCP/UDP port on your server (games, SSH, RDP...)
   - *Domain* — an HTTP hostname through the server's web front door
   - *Private* — only people/devices you invite (see
     [private-access.md](private-access.md))
3. **Anything to limit?** (optional: bandwidth cap, health check)

The console auto-assigns a public port from the configured range when
you don't pick one; ports are checked for conflicts server-side.

## Kinds (what the server does for each)

| Kind | Use for | Public endpoint |
| --- | --- | --- |
| `tcp` | Anything connection-based (Minecraft, SSH, RDP, databases) | `server:port` |
| `udp` | Datagram services (game servers, voice) | `server:port` |
| `http` | Websites, dashboards, anything HTTP(S) at the app | `http(s)://your.domain` routed by Host; visitor IP preserved via `X-Forwarded-For` |
| `tls` | TLS services you don't want terminated (passthrough) | dedicated `server:port` |
| `stcp` | Invite-only services | no public endpoint; reached via a visitor |

## Application status — what the console really shows

| State | Meaning |
| --- | --- |
| 设备离线 / Device offline | the device has no live control connection |
| 配置未生效 / Config syncing | server pushed a change; device hasn't acknowledged yet |
| 运行中 / Running | forwarding active **and** the latest local health check succeeded |
| 本地应用无响应 / Local app not answering | forwarding is up but the application itself doesn't answer the health probe — look at your device, not the server |
| 已暂停 / Paused | disabled; public port closed |
| 错误 / Error | client reported a failure; details expand |

These are measured facts (health checks dial the local application on
a schedule), not optimistic guesses.

## Health checks

Enabled by default for new apps (interval 30s). The client dials the
local address; results are reported to the server and drive the status
above. Disable for apps that don't accept bare TCP probes (rare; e.g.
UDP-only services currently rely on traffic-based state).

## Bandwidth limits

Optional per-connection cap in Mbps, **enforced on the server** — a
misbehaving client cannot bypass it. Use it to keep a big file transfer
from crowding out a game server on the same box. Per-device and
aggregate limits are on the roadmap.

## Common templates

The console ships with port templates for common services (Minecraft
25565/TCP, Terraria 7777/TCP, web 80/HTTP, RDP 3389/TCP, SSH 22/TCP,
local AI services) — always verify against the actual service
configuration; templates are convenience defaults, not gospel.
