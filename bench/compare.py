#!/usr/bin/env python3
"""Compare two authorized TCP echo routes using a fixed payload. See README.md."""

import argparse
import hashlib
import json
import select
import socket
import statistics
import sys
import time

CHUNK = 64 * 1024
SHORT_BYTES = 64


class EchoError(Exception):
    """Only fixed diagnostic codes go in reports."""


class Parser(argparse.ArgumentParser):
    def error(self, message):
        # argparse's error messages can include raw command-line arguments.
        print(json.dumps({"ok": False, "error": "invalid_arguments"}))
        self.exit(2)


def endpoint(value):
    host, _, port = value.rpartition(":")
    if host.startswith("[") and host.endswith("]"):
        host = host[1:-1]
    elif ":" in host:
        raise ValueError
    if not host or not port.isdecimal() or not 1 <= int(port) <= 65535:
        raise ValueError
    return host, int(port)


def options():
    parser = Parser(description=__doc__, allow_abbrev=False)
    for name in ("a", "b"):
        parser.add_argument("--" + name, required=True, type=endpoint, metavar="HOST:PORT")
    parser.add_argument("--bytes", type=int, default=1 << 20, help="Bytes per bulk echo, 1 to 67108864")
    parser.add_argument("--rounds", type=int, default=3, help="Rounds per route, 1 to 100")
    parser.add_argument("--timeout", type=float, default=30, help="Seconds per connection, 0.01 to 300")
    args = parser.parse_args()
    if not (1 <= args.bytes <= 64 << 20 and 1 <= args.rounds <= 100 and 0.01 <= args.timeout <= 300):
        parser.error("invalid range")
    return args


def exchange(address, payload, expected, timeout):
    """Send while draining replies to avoid stalling on full TCP buffers."""
    family, socktype, proto, _, peer = address
    source = memoryview(payload)
    digest = hashlib.sha256()
    sent = received = 0
    with socket.socket(family, socktype, proto) as conn:
        conn.settimeout(timeout)
        start = time.monotonic()
        deadline = start + timeout
        conn.connect(peer)
        connected = time.monotonic()
        conn.setblocking(False)
        while received < len(source):
            left = deadline - time.monotonic()
            if left <= 0:
                raise TimeoutError
            writable = [conn] if sent < len(source) else []
            ready, writable, _ = select.select([conn], writable, [], left)
            if ready:
                try:
                    data = conn.recv(CHUNK)
                except BlockingIOError:
                    continue
                if not data:
                    raise EchoError("premature_eof")
                received += len(data)
                if received > sent:
                    raise EchoError("unexpected_data")
                digest.update(data)
            if writable:
                try:
                    size = conn.send(source[sent:sent + CHUNK])
                except BlockingIOError:
                    continue
                if not size:
                    raise EchoError("short_write")
                sent += size
        finished = time.monotonic()
    if digest.hexdigest() != expected:
        raise EchoError("sha256_mismatch")
    return connected - start, finished - connected, digest.hexdigest()


def compare(args):
    payload = hashlib.shake_256(b"frphk-tcp-echo-v1").digest(args.bytes)
    probe = hashlib.shake_256(b"frphk-tcp-probe-v1").digest(SHORT_BYTES)
    checksum = hashlib.sha256(payload).hexdigest()
    probe_checksum = hashlib.sha256(probe).hexdigest()
    samples = {"A": [], "B": []}
    order = "".join("AB" if i % 2 == 0 else "BA" for i in range(args.rounds))
    phase, iteration = "resolve", 0
    addresses = {}
    try:
        # Resolve once before timing. Keep the same destination throughout.
        for name, target in (("A", args.a), ("B", args.b)):
            addresses[name] = socket.getaddrinfo(*target, type=socket.SOCK_STREAM)[0]
        for i, name in enumerate(order):
            iteration = i // 2 + 1
            address = addresses[name]
            phase = "short"
            setup, echo, _ = exchange(address, probe, probe_checksum, args.timeout)
            phase = "bulk"
            connect, elapsed, received = exchange(address, payload, checksum, args.timeout)
            samples[name].append({
                "round": iteration,
                "short_rtt_ms": round((setup + echo) * 1000, 6),
                "short_echo_ms": round(echo * 1000, 6),
                "bulk_connect_ms": round(connect * 1000, 6),
                "bulk_ms": round(elapsed * 1000, 6),
                "bulk_mbps": round(8 * len(payload) / elapsed / 1e6, 6),
                "received_sha256": received,
            })
    except (OSError, UnicodeError, EchoError) as exc:
        if isinstance(exc, EchoError):
            code = str(exc)
        elif isinstance(exc, (TimeoutError, socket.timeout)):
            code = "timeout"
        elif phase == "resolve":
            code = "resolution_failed"
        else:
            code = "connection_failed"
        # A failed comparison has no valid aggregate. Never print OS errors.
        return {"ok": False, "target": name, "round": iteration, "phase": phase, "error": code}

    report = {
        "test": "tcp-echo-v1",
        "ok": True,
        "order": order,
        "rounds": args.rounds,
        "timeout_s": args.timeout,
        "short_bytes": SHORT_BYTES,
        "bytes": len(payload),
        "payload_sha256": checksum,
        "targets": {},
    }
    for name, rows in samples.items():
        median = {key: statistics.median(row[key] for row in rows)
                  for key in ("short_rtt_ms", "short_echo_ms", "bulk_connect_ms", "bulk_ms", "bulk_mbps")}
        report["targets"][name] = {"median": median, "samples": rows}
    return report


if __name__ == "__main__":
    result = compare(options())
    print(json.dumps(result, indent=2))
    sys.exit(0 if result["ok"] else 1)
