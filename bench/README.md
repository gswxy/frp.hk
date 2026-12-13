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

Two tools:

- `go run ./bench` — full stack in one process (quick sanity numbers).
- `python3 bench/run-bench.py --mb 512` — **real binaries, separate
  processes**, per-process RSS from `/proc` (what a deployment looks
  like). Requires `make build` first.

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

## Recorded results (2026-12-13, commit at that date, i7-8700, Linux)

Command: `python3 bench/run-bench.py --mb 512 --idle-sec 5` (8 parallel
connections, 512 MiB total, loopback, real binaries as separate
processes). Raw JSON: [results/2026-12-13-i78700-linux.json](results/2026-12-13-i78700-linux.json).

| Metric | Value |
| --- | --- |
| frphk-client idle RSS | **10.4 MB** |
| frphk-client RSS under 8-conn load | 14.1 MB |
| frphk-server idle RSS | 82.2 MB (above our exploratory 30 MB target — the pure-Go SQLite driver dominates; honest note, optimization pending) |
| frphk-server RSS under load | 88.4 MB |
| TCP loopback throughput (full path, 8 conns) | **7.6 Gbps** |

Reading guide: loopback throughput characterizes the software data path
only. Idle RSS is the number that matters for "can it run on a small
box". These are single-machine developer-workstation numbers, not
VPS numbers — reproduce on your hardware and send the JSON.

Cross-project comparisons (frp, rathole, EasyTier) are still **not
claimed**; the comparison harness is future work.
