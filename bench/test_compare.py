"""Loopback integration checks for the comparison CLI. No external services."""

import contextlib
import hashlib
import json
from pathlib import Path
import socketserver
import statistics
import subprocess
import sys
import threading
import unittest


@contextlib.contextmanager
def echo_server(name, calls, behavior="echo"):
    class Handler(socketserver.BaseRequestHandler):
        def handle(self):
            self.request.settimeout(5)
            # Record the accept order. EOF on A may arrive after B has begun.
            record = [name, 0]
            calls.append(record)
            while data := self.request.recv(16384):
                record[1] += len(data)
                if behavior == "stall":
                    continue
                if behavior == "corrupt_bulk" and record[1] > 64:
                    data = bytes([data[0] ^ 1]) + data[1:]
                self.request.sendall(data)

    with socketserver.TCPServer(("127.0.0.1", 0), Handler) as server:
        thread = threading.Thread(target=server.serve_forever, args=(0.02,))
        thread.start()
        try:
            yield "127.0.0.1:%d" % server.server_address[1]
        finally:
            server.shutdown()
            thread.join()


class CompareTest(unittest.TestCase):
    def run_cli(self, a, b, *flags, status=0):
        cmd = [sys.executable, str(Path(__file__).with_name("compare.py")), "--a", a, "--b", b, *flags]
        run = subprocess.run(cmd, capture_output=True, text=True, timeout=15)
        self.assertEqual(run.returncode, status, run.stderr)
        self.assertEqual(run.stderr, "")
        self.assertNotIn("127.0.0.1", run.stdout)
        self.assertNotIn(a, run.stdout)
        self.assertNotIn(b, run.stdout)
        return json.loads(run.stdout)

    def test_default(self):
        calls = []
        with echo_server("A", calls) as a, echo_server("B", calls) as b:
            result = self.run_cli(a, b)
        self.assertTrue(result["ok"])
        self.assertEqual(result["order"], "ABBAAB")
        self.assertEqual(calls, [[name, size] for name in result["order"] for size in (64, 1 << 20)])
        digest = hashlib.sha256(hashlib.shake_256(b"frphk-tcp-echo-v1").digest(1 << 20)).hexdigest()
        self.assertEqual(result["payload_sha256"], digest)
        for name in ("A", "B"):
            target = result["targets"][name]
            self.assertEqual([x["round"] for x in target["samples"]], [1, 2, 3])
            for sample in target["samples"]:
                self.assertEqual(sample["received_sha256"], digest)
                self.assertGreater(sample["short_rtt_ms"], 0)
                self.assertGreaterEqual(sample["short_rtt_ms"], sample["short_echo_ms"])
                self.assertAlmostEqual(sample["bulk_ms"] * sample["bulk_mbps"], 8 * (1 << 20) / 1000, delta=0.1)
            for field, value in target["median"].items():
                self.assertEqual(value, statistics.median(row[field] for row in target["samples"]))

    def test_uneven_size(self):
        calls = []
        with echo_server("A", calls) as a, echo_server("B", calls) as b:
            result = self.run_cli(a, b, "--bytes", "65537", "--rounds", "2")
        self.assertEqual(result["bytes"], 65537)
        self.assertEqual(result["order"], "ABBA")

    def test_reject_bad_echo(self):
        with echo_server("A", []) as a, echo_server("B", [], "corrupt_bulk") as b:
            result = self.run_cli(a, b, "--bytes", "8192", status=1)
        self.assertEqual(result, {"ok": False, "phase": "bulk", "target": "B", "round": 1, "error": "sha256_mismatch"})

    def test_timeout(self):
        with echo_server("A", [], "stall") as a, echo_server("B", []) as b:
            result = self.run_cli(a, b, "--timeout", "0.1", status=1)
        self.assertEqual(result["error"], "timeout")
        self.assertEqual(result["phase"], "short")

    def test_bad_arguments(self):
        result = self.run_cli("invalid.example:99999", "example.com:1", status=2)
        self.assertEqual(result, {"ok": False, "error": "invalid_arguments"})


if __name__ == "__main__":
    unittest.main()
