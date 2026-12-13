# Benchmarks

Methodology first, numbers second. Everything here is reproducible from
this repository; numbers without a reproduction command are not
accepted in this project — including our own.

## What is measured today

`go run ./bench` runs the **real server + client stack** in one process
(the same code paths a production deployment uses) on loopback:

- combined process RSS at idle (server + client + console, SQLite
  open, no apps) and under load,
- TCP loopback throughput through the full forwarding path
  (public listener → mux → device session → local sink),
- Go heap allocation after the run.

Loopback numbers characterize the **software data path** only. They do
not include network effects (RTT, jitter, loss) and must never be
quoted as "throughput" in the wild.

## Reproduce

```sh
go run ./bench -mb 512 -conns 1
go run ./bench -mb 512 -conns 16
```

Sample output (JSON on stdout):

```json
{
  "idle_rss_kb": { "combined_process": 0 },
  "tcp_loopback_mbps": 0,
  ...
}
```

`idle_rss_kb` values are filled by the tool; the JSON above is a
placeholder shape, not data.

## Comparison with other projects

A fair comparison must match: same hardware, same OS, same connection
count, same payload, same measurement window, full process tree RSS,
and comparable feature sets (a mesh VPN relaying encrypted packets is
not comparable to a single TCP proxy — and vice versa).

Until the comparison harness against frp/rathole is published here,
**no cross-project numbers are claimed**. The harness lives in
`bench/compare/` once it exists; see the roadmap in
[docs/platforms.md](../docs/platforms.md).

## Environment of recorded runs

| Field | Value |
| --- | --- |
| CPU | Intel Core i7-8700 (12 threads) |
| OS | Linux (dev workstation) |
| Go | 1.26.x, default GOGC |
| Kernel networking | loopback, defaults |

Numbers recorded with this tool are stored in `results/` with the exact
command line and commit hash, e.g. `results/2026-12-13-i78700.json`.
Everything else is noise.
