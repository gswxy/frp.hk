// Package e2e runs the full stack in one process: server, two enrolled
// clients and real TCP/UDP/HTTP/private-access traffic through 127.0.0.1.
//
// These tests exercise exactly what a real deployment exercises: TLS with
// fingerprint pinning, ed25519 device authentication, config push, public
// listeners, multiplexed forwarding and the management API.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"regexp"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/gswxy/frp.hk/client"
	"github.com/gswxy/frp.hk/server"
)

type testEnv struct {
	t         *testing.T
	srv       *server.Server
	cancel    context.CancelFunc
	logs      *threadBuffer
	apiBase   string // http://127.0.0.1:<apiport>
	ctrlAddr  string // 127.0.0.1:<ctrlport>
	httpVhost string // 127.0.0.1:<vhostport>
	hc        *http.Client
}

type threadBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *threadBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *threadBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	logs := &threadBuffer{}
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	log := slog.New(slog.NewTextHandler(logs, nil))

	cfg := server.DefaultConfig()
	ctrl := freePort(t)
	api := freePort(t)
	vhost := freePort(t)
	tmp := t.TempDir()
	cfg.Server.Bind = fmt.Sprintf("127.0.0.1:%d", ctrl)
	cfg.Server.WebBind = fmt.Sprintf("127.0.0.1:%d", api)
	cfg.Server.VhostHTTPBind = fmt.Sprintf("127.0.0.1:%d", vhost)
	cfg.Server.DataDir = tmp
	cfg.Server.SubdomainHost = "vhost.example.test"
	cfg.Server.TCPPortRange = [2]int{20000, 21000}
	cfg.Server.UDPPortRange = [2]int{20000, 21000}

	srv, err := server.New(cfg, log)
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = srv.Run(ctx) }()
	srv.SetConfigPath(tmp + "/server.toml")

	// Wait for the API to answer.
	apiBase := fmt.Sprintf("http://127.0.0.1:%d", api)
	waitOK(t, apiBase+"/api/health", 10*time.Second)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	env := &testEnv{
		t: t, srv: srv, cancel: cancel, logs: logs,
		apiBase:   apiBase,
		ctrlAddr:  fmt.Sprintf("127.0.0.1:%d", ctrl),
		httpVhost: fmt.Sprintf("127.0.0.1:%d", vhost),
		hc:        &http.Client{Jar: jar, Timeout: 30 * time.Second},
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("server log:\n%s", logs.String())
		}
		cancel()
		srv.Close()
	})
	return env
}

func waitOK(t *testing.T, url string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("server did not become healthy at %s", url)
}

func (e *testEnv) api(method, path string, body any) (int, map[string]any) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.apiBase+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != "GET" {
		req.Header.Set("X-FRPHK-Requested-By", "console")
	}
	resp, err := e.hc.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			e.t.Fatalf("%s %s: bad json %q", method, path, string(raw))
		}
	}
	return resp.StatusCode, out
}

func (e *testEnv) mustAPI(method, path string, body any, wantStatus int) map[string]any {
	e.t.Helper()
	status, out := e.api(method, path, body)
	if status != wantStatus {
		e.t.Fatalf("%s %s: status %d (want %d): %v", method, path, status, wantStatus, out)
	}
	return out
}

// setup completes first-run setup using the code from the server log.
func (e *testEnv) setup(password string) {
	e.t.Helper()
	re := regexp.MustCompile(`setup_code=([A-Za-z0-9_-]+)`)
	var code string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if m := re.FindStringSubmatch(e.logs.String()); m != nil {
			code = m[1]
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if code == "" {
		e.t.Fatal("setup code not found in server log")
	}
	e.mustAPI("POST", "/api/setup", map[string]string{"code": code, "password": password}, 200)
}

// enrollClient enrolls a new device via the real API and returns a running
// client.
func (e *testEnv) enrollClient(name string) string {
	e.t.Helper()
	tok := e.mustAPI("POST", "/api/devices/token", map[string]any{}, 200)
	token, _ := tok["token"].(string)
	if token == "" {
		e.t.Fatal("no token in response")
	}
	stateDir := e.t.TempDir()
	cfg := client.ClientConfig{
		Server:   e.ctrlAddr,
		StateDir: stateDir,
		Name:     name,
	}
	logs := &threadBuffer{}
	c, err := client.New(cfg, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		e.t.Fatalf("client.New(%s): %v", name, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.t.Cleanup(func() {
		if e.t.Failed() {
			e.t.Logf("client %s log:\n%s", name, logs.String())
		}
		cancel()
	})
	if err := c.Enroll(ctx, e.ctrlAddr, token, e.fingerprint(), name); err != nil {
		e.t.Fatalf("enroll %s: %v", name, err)
	}
	go func() { _ = c.Run(ctx) }()
	return e.waitOnline(name, 10*time.Second)
}

func (e *testEnv) fingerprint() string {
	e.t.Helper()
	st := e.mustAPI("GET", "/api/state", nil, 200)
	fp, _ := st["fingerprint"].(string)
	if fp == "" {
		e.t.Fatal("no fingerprint in /api/state")
	}
	return fp
}

func (e *testEnv) waitOnline(deviceName string, timeout time.Duration) string {
	e.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		_, out := e.api("GET", "/api/overview", nil)
		devices, _ := out["devices"].([]any)
		for _, d := range devices {
			dv, _ := d.(map[string]any)
			if dv["name"] == deviceName && dv["online"] == true {
				id, _ := dv["id"].(string)
				return id
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	e.t.Fatalf("device %s did not come online", deviceName)
	return ""
}

func (e *testEnv) createApp(deviceID, name, kind, local string, extra map[string]any) map[string]any {
	e.t.Helper()
	body := map[string]any{
		"device_id": deviceID, "name": name, "kind": kind, "local_addr": local,
	}
	for k, v := range extra {
		body[k] = v
	}
	return e.mustAPI("POST", "/api/apps", body, 200)
}

func (e *testEnv) appStatus(appID string) map[string]any {
	e.t.Helper()
	_, out := e.api("GET", "/api/stats/live", nil)
	apps, _ := out["apps"].(map[string]any)
	st, _ := apps[appID].(map[string]any)
	return st
}

func (e *testEnv) waitAppAccessible(appID string, timeout time.Duration) {
	e.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		st := e.appStatus(appID)
		if st != nil && st["state"] == "running" {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	e.t.Fatalf("app %s never reached running state; got %v", appID, e.appStatus(appID))
}

// ---- helpers for local test services ----

// tcpEcho accepts connections and echoes bytes back, counting them.
func tcpEcho(t *testing.T) (addr string, conns *int32c, stop func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	count := &int32c{}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			count.add(1)
			wg.Add(1)
			go func(c net.Conn) {
				defer c.Close()
				defer wg.Done()
				io.Copy(c, c) //nolint:errcheck
			}(conn)
		}
	}()
	return ln.Addr().String(), count, func() {
		ln.Close()
		wg.Wait()
	}
}

type int32c struct {
	mu sync.Mutex
	v  int32
}

func (c *int32c) add(n int32) {
	c.mu.Lock()
	c.v += n
	c.mu.Unlock()
}

func (c *int32c) get() int32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.v
}

// udpEcho replies datagrams verbatim.
func udpEcho(t *testing.T) (addr string, packets *int32c, stop func()) {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	count := &int32c{}
	go func() {
		buf := make([]byte, 65535)
		for {
			n, cli, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			count.add(1)
			if _, err := conn.WriteTo(buf[:n], cli); err != nil {
				return
			}
		}
	}()
	return conn.LocalAddr().String(), count, func() { conn.Close() }
}

// httpHello serves a tiny HTTP server that echoes the Host header and
// reports the X-Forwarded-For header.
func httpHello(t *testing.T) (addr string, stop func()) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "hello from %s (xff=%s)", r.Host, r.Header.Get("X-Forwarded-For"))
	})
	srv := &http.Server{Addr: "127.0.0.1:0", Handler: mux}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln) //nolint:errcheck
	return ln.Addr().String(), func() { srv.Close() }
}

func dialWriteRead(t *testing.T, addr string, payload string) string {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(conn, payload); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, buf); err != nil {
		dump := make([]byte, 1<<20)
		n := runtime.Stack(dump, true)
		t.Logf("=== GOROUTINE DUMP on read error ===\n%s", dump[:n])
		t.Fatalf("read: %v", err)
	}
	return string(buf)
}
