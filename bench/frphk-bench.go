// frphk-bench measures FRP.HK resource usage and loopback forwarding
// throughput with the real server + client stack (in-process, same code
// paths as a production deployment).
//
// Output is machine-readable JSON on stdout so scripts and CI can
// reproduce the numbers. Loopback numbers characterize the software
// data path only — they say nothing about real-network behavior.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/gswxy/frp.hk/client"
	"github.com/gswxy/frp.hk/server"
)

type result struct {
	IdleRSSKB      map[string]int `json:"idle_rss_kb"`
	ThroughputMbps float64        `json:"tcp_loopback_mbps"`
	Conns          int            `json:"concurrency"`
	LoadedRSSKB    map[string]int `json:"loaded_rss_kb"`
	DurationSec    float64        `json:"measurement_seconds"`
	HeapAllocMB    float64        `json:"heap_alloc_mb"`
	Note           string         `json:"note"`
	Extra          map[string]int `json:"extra_rss_kb,omitempty"`
}

func targetArg() *string { return flag.String("listen", "127.0.0.1:0", "sink mode: listen address") }

func push(target string, conns, megabytes int) {
	totalBytes := int64(megabytes) << 20
	perConn := totalBytes / int64(conns)
	payload := make([]byte, 64*1024)
	start := time.Now()
	done := make(chan error, conns)
	for i := 0; i < conns; i++ {
		go func() {
			c, err := net.Dial("tcp", target)
			if err != nil {
				done <- err
				return
			}
			defer c.Close()
			var written int64
			for written < perConn {
				n, err := c.Write(payload)
				if err != nil {
					done <- err
					return
				}
				written += int64(n)
			}
			done <- nil
		}()
	}
	var firstErr error
	for i := 0; i < conns; i++ {
		if err := <-done; err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		panic(firstErr)
	}
	elapsed := time.Since(start).Seconds()
	out, _ := json.MarshalIndent(map[string]any{
		"target":            target,
		"conns":             conns,
		"mb":                megabytes,
		"seconds":           elapsed,
		"tcp_loopback_mbps": float64(totalBytes) * 8 / elapsed / 1e6,
	}, "", "  ")
	fmt.Println(string(out))
}

func rssKB() int {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", os.Getpid()))
	if err != nil {
		return -1
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			n, _ := strconv.Atoi(strings.Fields(line)[1])
			return n
		}
	}
	return -1
}

func freePort() int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// apiClient talks to the management API like the console does.
type apiClient struct {
	hc   *http.Client
	base string
}

func newAPI(api int) *apiClient {
	jar, _ := cookiejar.New(nil)
	return &apiClient{
		hc:   &http.Client{Jar: jar, Timeout: 10 * time.Second},
		base: fmt.Sprintf("http://127.0.0.1:%d", api),
	}
}

func (a *apiClient) call(method, path string, body any) map[string]any {
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, a.base+path, rd)
	if err != nil {
		panic(err)
	}
	req.Header.Set("X-FRPHK-Requested-By", "console")
	resp, err := a.hc.Do(req)
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		panic(fmt.Sprintf("%s %s -> %d: %s", method, path, resp.StatusCode, string(raw)))
	}
	out := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func main() {
	mode := flag.String("mode", "stack", "stack | sink | push")
	target := flag.String("target", "", "push mode: host:port of the published app")
	conns := flag.Int("conns", 1, "parallel connections for throughput")
	megabytes := flag.Int("mb", 256, "megabytes to push (total)")
	idleWait := flag.Int("idle-sec", 3, "seconds at idle before sampling RSS")
	flag.Parse()

	switch *mode {
	case "sink":
		ln, err := net.Listen("tcp", *targetArg())
		if err != nil {
			panic(err)
		}
		fmt.Println("sink listening on", ln.Addr())
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, _ = io.Copy(io.Discard, c)
				_ = c.Close()
			}()
		}
	case "push":
		push(*target, *conns, *megabytes)
		return
	}

	// The server logger doubles as the setup-code source: capture it in
	// a buffer while still mirroring to stderr.
	log := slog.New(slog.NewTextHandler(io.MultiWriter(setupCodeBuf, os.Stderr),
		&slog.HandlerOptions{Level: slog.LevelWarn}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := server.DefaultConfig()
	ctrl, api := freePort(), freePort()
	dataDir, _ := os.MkdirTemp("", "frphk-bench-*")
	defer os.RemoveAll(dataDir)
	cfg.Server.Bind = fmt.Sprintf("127.0.0.1:%d", ctrl)
	cfg.Server.WebBind = fmt.Sprintf("127.0.0.1:%d", api)
	cfg.Server.VhostHTTPBind = ""
	cfg.Server.DataDir = dataDir
	cfg.Server.TCPPortRange = [2]int{25000, 26000}
	srv, err := server.New(cfg, log)
	if err != nil {
		panic(err)
	}
	go srv.Run(ctx) //nolint:errcheck
	defer srv.Close()
	for i := 0; i < 100; i++ {
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", api), 500*time.Millisecond)
		if err == nil {
			c.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Local echo sink plays the "published application".
	sink, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go func() {
		for {
			c, err := sink.Accept()
			if err != nil {
				return
			}
			go func() {
				_, _ = io.Copy(io.Discard, c)
				_ = c.Close()
			}()
		}
	}()

	apiC := newAPI(api)

	// First-run setup using the code the server logged (captured above).
	code := setupCode()
	apiC.call("POST", "/api/setup", map[string]string{"code": code, "password": "bench-only-password"})

	tok := apiC.call("POST", "/api/devices/token", map[string]any{})
	token, _ := tok["token"].(string)
	fp, _ := apiC.call("GET", "/api/state", nil)["fingerprint"].(string)

	stateDir, _ := os.MkdirTemp("", "frphk-bench-client-*")
	defer os.RemoveAll(stateDir)
	cl, err := client.New(client.ClientConfig{
		Server: fmt.Sprintf("127.0.0.1:%d", ctrl), StateDir: stateDir, Name: "bench",
	}, log)
	if err != nil {
		panic(err)
	}
	if err := cl.Enroll(ctx, fmt.Sprintf("127.0.0.1:%d", ctrl), token, fp, "bench"); err != nil {
		panic(err)
	}
	go cl.Run(ctx) //nolint:errcheck

	// Device ID: poll overview.
	var devID string
	for i := 0; i < 100; i++ {
		ov := apiC.call("GET", "/api/overview", nil)
		if devs, _ := ov["devices"].([]any); len(devs) > 0 {
			if d, _ := devs[0].(map[string]any); d != nil {
				if id, _ := d["id"].(string); id != "" && d["online"] == true {
					devID = id
					break
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if devID == "" {
		panic("bench client never came online")
	}

	created := apiC.call("POST", "/api/apps", map[string]any{
		"device_id": devID, "name": "bench", "kind": "tcp",
		"local_addr": sink.Addr().String(),
	})
	app, _ := created["app"].(map[string]any)
	port := int(app["remote_port"].(float64))
	pubTarget := fmt.Sprintf("127.0.0.1:%d", port)

	res := result{Conns: *conns, Note: "loopback only; single host; server+client share one process; RSS is the combined process"}
	// Idle sample: stack is up, enrolled, app published, no traffic yet.
	time.Sleep(time.Duration(*idleWait) * time.Second)
	res.IdleRSSKB = map[string]int{"combined_process": rssKB()}

	push(pubTarget, *conns, *megabytes)
	time.Sleep(2 * time.Second) // let counters drain
	res.LoadedRSSKB = map[string]int{"combined_process": rssKB()}
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	res.HeapAllocMB = float64(ms.Alloc) / 1e6
	res.DurationSec = 0
	out, _ := json.MarshalIndent(res, "", "  ")
	fmt.Println(string(out))
}

// setupCode captures the one-time setup code from the server's startup
// log. The bench logger writes to a buffer we can read.
var setupCodeBuf = &bytes.Buffer{}

func setupCode() string {
	re := regexp.MustCompile(`setup_code=([A-Za-z0-9_-]+)`)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if m := re.FindStringSubmatch(setupCodeBuf.String()); m != nil {
			return m[1]
		}
		time.Sleep(50 * time.Millisecond)
	}
	panic("setup code not captured")
}
