# Benchmarks

[简体中文](README.zh-CN.md) · [Overview](../README.md) · [Platform matrix](../docs/platforms.md)

## Compare two TCP echo routes

[compare.py](compare.py) measures two existing forwarding paths, A and B. Use two test endpoints you control. Both must forward to the same streaming TCP echo service, which sends back each chunk as it arrives. A discard sink or a service waiting for EOF will fail this test.

Use Python 3.9 or newer with the standard library. Run from the repository root. Replace the two loopback endpoints with your test listeners. DNS is resolved once per target before timing and the first result is reused. Prefer numeric addresses for repeatability.

```sh
python3 bench/compare.py --a 127.0.0.1:19001 --b 127.0.0.1:19002 \
  --bytes 1048576 --rounds 3 --timeout 30
```

- Defaults are 1 MiB per bulk transfer, three rounds per target and a 30-second deadline for each connection. Accepted ranges are 1–67,108,864 bytes, 1–100 rounds and 0.01–300 seconds. The connection deadline excludes DNS.
- Each round tests both targets sequentially and reverses the order on alternating rounds. Three rounds produce `ABBAAB`. Each letter represents two fresh TCP connections, one short exchange followed by one bulk transfer. The harness sends and receives concurrently within the bulk connection.
- Each target receives identical deterministic bytes. The default bulk payload has SHA-256 `c5f7a5369ea5a89e27ad22c2ff35242781724593e907aebd82331ae6471fcbaf`. Both exchanges require a full reply with the expected SHA-256. The benchmark measures exactly the requested byte count without waiting for EOF.

### Read the JSON

The CLI prints only the report on standard output, with A and B in place of endpoint addresses. Keep your endpoint mapping private. On success, compare `targets.A.median` and `targets.B.median` and inspect each `samples` array.

| Field | Definition |
| --- | --- |
| `short_rtt_ms` | TCP connect through the last echoed byte of a 64-byte probe |
| `short_echo_ms` | The same probe after TCP connect. It includes application and forwarding delays |
| `bulk_connect_ms` | TCP connect for the separate bulk transfer |
| `bulk_ms` | Time after connect through receiving and hashing the full payload |
| `bulk_mbps` | Useful payload bits divided by bulk seconds and 1,000,000. Count the payload once, even though it travels in both directions |
| `received_sha256` | SHA-256 of the received bulk bytes. Compare with the top-level `payload_sha256` |

Exit code 0 means every measured exchange matched. The first error stops the run with exit code 1 and a redacted target, round, phase and reason. Invalid arguments exit with code 2. A failed run produces no aggregate. The output omits addresses, ports, raw exceptions and host metadata. Command-line arguments may still appear in local process listings or shell history.

### Test the harness locally

The [smoke test](test_compare.py) starts temporary echo servers on loopback. It checks ordering, byte counts, digests, timing calculations, non-aligned sizes, corruption, timeout and argument handling.

```sh
python3 -B bench/test_compare.py -v
```

### Interpret a comparison

Record both builds, hardware, OS, network path, encryption, compression, limits and background load. Match the origin, time window and transport settings wherever possible. Repeat with the labels swapped. A three-round sample describes that run only. The test does not measure memory usage, unidirectional peak bandwidth, mesh or browser direct downloads.

## Paired field sample · 2026-12-15

Both listeners were reached through the same SSH connection using local TCP port forwarding. On one cloud host, FRP.HK (A) and frps 0.72.0 (B) forwarded through their respective TLS connections to the same Python echo service. Use your own local forwarded ports to reproduce the workload.

```sh
python3 bench/compare.py --a 127.0.0.1:19001 --b 127.0.0.1:19002 \
  --bytes 1048576 --rounds 4 --timeout 30
```

The test ran in order `ABBAABBA`. All eight 1 MiB payloads matched SHA-256. Each timing and rate below is the median of four observations per route.

| Route | Short RTT | Bulk time | Echo throughput | Throughput range |
| --- | --- | --- | --- | --- |
| A · FRP.HK development build | 94.69 ms | 7,634.46 ms | 1.099 Mbps | 1.088–1.202 Mbps |
| B · frps 0.72.0 | 94.42 ms | 2,328.77 ms | 3.602 Mbps | 3.447–3.723 Mbps |

FRP.HK delivered lower bulk throughput in this sample despite similar short exchanges. The SSH hop, shared host and small sample constrain interpretation. This comparison does not isolate the cause or predict a direct public TCP path.

The FRP.HK server was already serving other test apps. The frps process was a temporary dedicated instance. Over a shared 40.265-second observation window, FRP.HK server RSS started at 88,460 KiB and reached a sampled maximum of 88,844 KiB, with 0.20 CPU seconds. Corresponding frps readings were 19,584 KiB, 22,528 KiB and 0.05 CPU seconds. These separate server-process observations exclude clients and SSH. The processes had different workloads and lifetimes, so they cannot establish per-transfer CPU cost or memory requirements.

## Local stack and memory checks

Use an isolated Linux host. Both local harnesses start services with test credentials and can open app or UDP listener ports. Keep test data and logs private. [run-bench.py](run-bench.py) writes state to `bench-run-data/`. Use a fresh working directory for each run.

```sh
go run ./bench -mb 512 -conns 1
go run ./bench -mb 512 -conns 16
make build
python3 bench/run-bench.py --mb 512 --idle-sec 5
```

- `go run ./bench` runs the server and client in one process. Use the combined RSS and heap readings. Its stack-mode JSON leaves the duration at zero.
- `run-bench.py` starts the built binaries as separate processes, sends data over eight parallel connections and samples each process's RSS through `/proc`. The second sample is taken after the send phase, so it can miss peak memory.
- Both local throughput checks measure writes to a discard path. Their timing excludes end-to-end echo verification and cannot be compared directly with `compare.py`.

### Archived loopback sample

The [2026-12-13 record](results/2026-12-13-i78700-linux.json) used the last command above on Linux, Go 1.26.x and an Intel Core i7-8700. Eight connections sent 512 MiB in total. This historical sample predates the current alpha.

| Metric | Client | Server |
| --- | --- | --- |
| Idle RSS | 10.4 MiB | 82.2 MiB |
| RSS after load | 14.1 MiB | 88.4 MiB |

The reported loopback write rate was 7,595.1 Mbps. These figures describe one workstation. Public-network performance and comparisons with other software require separate measurements.

## Alpha field records

[Samples](results/alpha1) include the [echo comparison](results/alpha1/echo-results.json), [process readings](results/alpha1/cpu-results.json), [mesh transfer](results/alpha1/mesh-transfer-proof.json), [browser](results/alpha1/browser.json) and [forwarding smoke test](results/alpha1/smoke-current.json). Process rows contain elapsed seconds followed by two pairs of CPU seconds and RSS in KiB, A then B. The browser used a forwarded localhost origin for the initial page and signaling. The asset passed over a direct DataChannel before testing HTTP fallback. The Linux mesh test isolated one endpoint in a network namespace with the TLS control stream forwarded to the remote server.

For [smoke.py](smoke.py), configure the seven environment variables in its module description with test endpoints you control. Both HTTP hosts should have browser acceleration enabled. TCP, UDP and private access must point to echo services. Run `python3 bench/smoke.py` and check the exit status and JSON.
