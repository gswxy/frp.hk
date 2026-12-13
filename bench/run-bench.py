#!/usr/bin/env python3
"""FRP.HK per-process benchmark orchestrator.

Starts the real frphk-server and frphk-client binaries as separate
processes (like a production deployment), measures each process's RSS at
idle and under load, and pushes traffic through the full forwarding path.

Usage:
  python3 bench/run-bench.py [--bin-dir DIR] [--mb N] [--idle-sec N] [--out FILE]

Requires the binaries to be built:  make build
"""
import argparse
import json
import os
import re
import signal
import socket
import subprocess
import sys
import threading
import time
import urllib.request
from http.cookiejar import CookieJar


def free_port():
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    p = s.getsockname()[1]
    s.close()
    return p


def rss_kb(pid):
    try:
        with open(f"/proc/{pid}/status") as f:
            for line in f:
                if line.startswith("VmRSS:"):
                    return int(line.split()[1])
    except OSError:
        return -1
    return -1


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--bin-dir", default="bin")
    ap.add_argument("--mb", type=int, default=256)
    ap.add_argument("--idle-sec", type=int, default=5)
    ap.add_argument("--out", default="")
    args = ap.parse_args()

    srv_bin = os.path.join(args.bin_dir, "frphk-server")
    cli_bin = os.path.join(args.bin_dir, "frphk-client")
    for b in (srv_bin, cli_bin):
        if not os.path.exists(b):
            sys.exit(f"missing {b}; run `make build` first")

    tmp = os.path.abspath("bench-run-data")
    os.makedirs(os.path.join(tmp, "srv"), exist_ok=True)
    os.makedirs(os.path.join(tmp, "cli"), exist_ok=True)

    ctrl, api = free_port(), free_port()
    with open(os.path.join(tmp, "server.toml"), "w") as f:
        f.write(f"""[server]
bind = "127.0.0.1:{ctrl}"
web_bind = "127.0.0.1:{api}"
vhost_http_bind = ""
vhost_https_bind = ""
data_dir = "{tmp}/srv"
tcp_port_range = [22000, 23000]
udp_port_range = [22000, 23000]

[log]
level = "warn"
""")

    log_path = os.path.join(tmp, "srv.log")
    logf = open(log_path, "w")
    srv = subprocess.Popen([srv_bin, "run", "--config", os.path.join(tmp, "server.toml")],
                           stdout=logf, stderr=subprocess.STDOUT)
    code = ""
    deadline = time.time() + 10
    while time.time() < deadline and srv.poll() is None:
        try:
            with open(log_path) as f:
                m = re.search(r"setup_code=(\S+)", f.read())
            if m:
                code = m.group(1)
                break
        except OSError:
            pass
        time.sleep(0.05)
    if not code:
        sys.exit("server did not print a setup code")

    cj = CookieJar()
    op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj))

    def call(method, path, body=None):
        req = urllib.request.Request(f"http://127.0.0.1:{api}{path}",
                                     data=json.dumps(body).encode() if body is not None else None,
                                     method=method)
        req.add_header("Content-Type", "application/json")
        if method != "GET":
            req.add_header("X-FRPHK-Requested-By", "console")
        with op.open(req, timeout=10) as r:
            return json.loads(r.read() or b"{}")

    call("POST", "/api/setup", {"code": code, "password": "bench-not-a-secret"})
    fp = call("GET", "/api/state")["fingerprint"]
    token = call("POST", "/api/devices/token", {})["token"]

    # Local echo sink: the "published application".
    sink = socket.socket()
    sink.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    sink.bind(("127.0.0.1", 0))
    sink.listen(16)
    sink_port = sink.getsockname()[1]
    stop = threading.Event()

    def sink_loop():
        sink.settimeout(0.5)
        while not stop.is_set():
            try:
                c, _ = sink.accept()
            except socket.timeout:
                continue
            except OSError:
                return
            threading.Thread(target=serve, args=(c,), daemon=True).start()

    def serve(c):
        # Discard sink: the benchmark only measures the forward path, and a
        # reflective sink would deadlock a writer that never reads back.
        try:
            while True:
                if not c.recv(65536):
                    break
        except OSError:
            pass
        finally:
            c.close()

    threading.Thread(target=sink_loop, daemon=True).start()

    cli = subprocess.Popen([cli_bin, "enroll", "--server", f"127.0.0.1:{ctrl}",
                            "--token", token, "--fingerprint", fp,
                            "--name", "bench", "--state-dir", os.path.join(tmp, "cli")],
                           stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    out, _ = cli.communicate(timeout=15)
    dev = re.search(r"device (\S+)", out).group(1)
    cli_run = subprocess.Popen([cli_bin, "run", "--config", os.path.join(tmp, "cli", "client.toml")],
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    online = False
    for _ in range(50):
        if call("GET", "/api/overview")["devices"][0]["online"]:
            online = True
            break
        time.sleep(0.2)
    if not online:
        sys.exit("client never came online")

    app = call("POST", "/api/apps", {"device_id": dev, "name": "bench", "kind": "tcp",
                                     "local_addr": f"127.0.0.1:{sink_port}"})
    pub_port = app["app"]["remote_port"]

    # Wait until the route answers.
    for _ in range(50):
        try:
            probe = socket.create_connection(("127.0.0.1", pub_port), timeout=0.5)
            probe.close()
            break
        except OSError:
            time.sleep(0.2)

    time.sleep(args.idle_sec)
    idle = {"frphk-server": rss_kb(srv.pid), "frphk-client": rss_kb(cli_run.pid)}

    # Throughput: 8 parallel connections.
    conns, total_mb = 8, args.mb
    payload = b"A" * 65536
    per_conn = (total_mb << 20) // conns
    errs = []

    def push():
        try:
            s = socket.create_connection(("127.0.0.1", pub_port), timeout=60)
            sent = 0
            while sent < per_conn:
                sent += s.send(payload)
            s.close()
        except OSError as e:
            errs.append(e)

    t0 = time.time()
    threads = [threading.Thread(target=push) for _ in range(conns)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    elapsed = time.time() - t0
    if errs:
        sys.exit(f"throughput errors: {errs[0]}")

    time.sleep(2)
    loaded = {"frphk-server": rss_kb(srv.pid), "frphk-client": rss_kb(cli_run.pid)}
    mbps = (total_mb << 20) * 8 / elapsed / 1e6

    result = {
        "date": time.strftime("%Y-%m-%d"),
        "note": "loopback; real binaries, separate processes; RSS from /proc VmRSS",
        "idle_rss_kb": idle,
        "loaded_rss_kb": loaded,
        "concurrency": conns,
        "mb_pushed": total_mb,
        "seconds": round(elapsed, 3),
        "tcp_loopback_mbps": round(mbps, 1),
    }
    print(json.dumps(result, indent=2))
    if args.out:
        with open(args.out, "w") as f:
            json.dump(result, f, indent=2)

    cli_run.send_signal(signal.SIGTERM)
    srv.send_signal(signal.SIGTERM)
    cli_run.wait(timeout=5)
    srv.wait(timeout=5)
    stop.set()
    sink.close()


if __name__ == "__main__":
    main()
