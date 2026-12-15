package core

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gswxy/frp.hk/server"
)

type setupLog struct {
	slog.Handler
	code chan string
}

func (l setupLog) Handle(_ context.Context, r slog.Record) error {
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "setup_code" {
			l.code <- a.Value.String()
		}
		return true
	})
	return nil
}

func (l setupLog) Enabled(context.Context, slog.Level) bool { return true }

func waitUntil(t *testing.T, description string, ready func() bool) {
	t.Helper()
	until := time.Now().Add(8 * time.Second)
	for time.Now().Before(until) {
		if ready() {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}

// TestMobileMeshRelay uses two platform packet adapters, real TLS enrollment,
// live admin configuration, multiplexed relays and device revocation. This
// does not require root, a /dev/net/tun device or an emulator.
func TestMobileMeshRelay(t *testing.T) {
	cfg := server.DefaultConfig()
	cfg.Server.DataDir = t.TempDir()
	cfg.Server.PunchPort = 0
	cfg.Server.RelayOnly = true
	var listeners []net.Listener
	for _, addr := range []*string{&cfg.Server.Bind, &cfg.Server.WebBind} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		must(t, err)
		*addr = ln.Addr().String()
		listeners = append(listeners, ln)
	}
	// Reserve distinct loopback ports until the server is ready to bind.
	log := setupLog{slog.DiscardHandler, make(chan string, 1)}
	srv, err := server.New(cfg, slog.New(log))
	must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	serverDone := make(chan error, 1)
	for _, ln := range listeners {
		must(t, ln.Close())
	}
	go func() { serverDone <- srv.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-serverDone; err != nil {
			t.Error(err)
		}
		srv.Close()
	})
	jar, err := cookiejar.New(nil)
	must(t, err)
	hc := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	base := "http://" + cfg.Server.WebBind + "/api/"
	waitUntil(t, "console", func() bool {
		r, err := hc.Get(base + "health")
		if err != nil {
			return false
		}
		r.Body.Close()
		return r.StatusCode == 200
	})
	call := func(method, path string, body any) map[string]any {
		t.Helper()
		data, err := json.Marshal(body)
		must(t, err)
		req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(data))
		must(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-FRPHK-Requested-By", "console")
		res, err := hc.Do(req)
		must(t, err)
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("unexpected %s response %d", path, res.StatusCode)
		}
		var obj map[string]any
		must(t, json.NewDecoder(res.Body).Decode(&obj))
		return obj
	}
	select {
	case code := <-log.code:
		call("POST", "setup", map[string]string{"code": code, "password": t.Name() + "-setup"})
	case <-time.After(2 * time.Second):
		t.Fatal("setup code unavailable")
	}
	call("POST", "mesh/enabled", map[string]bool{"enabled": true})
	enroll := func(name string) (*Engine, string) {
		t.Helper()
		dir := t.TempDir()
		token := call("POST", "devices/token", struct{}{})["token"].(string)
		e, err := New(dir)
		must(t, err)
		if e.Enroll(cfg.Server.Bind, token, strings.Repeat("0", 64), name) == nil {
			t.Fatal("wrong fingerprint accepted")
		}
		must(t, e.Enroll(cfg.Server.Bind, token, srv.Fingerprint(), name))
		id := snapshot(t, e).DeviceID
		if id == "" || strings.Contains(e.Status(), token) {
			t.Fatal("unsafe enrollment status")
		}
		e.Close()
		for _, file := range []string{"device.key", "state.json", "client.toml"} {
			data, err := os.ReadFile(filepath.Join(dir, file))
			must(t, err)
			if bytes.Contains(data, []byte(token)) {
				t.Fatal("enrollment token persisted")
			}
		}
		e, err = New(dir)
		must(t, err)
		t.Cleanup(e.Close)
		if s := snapshot(t, e); !s.Enrolled || s.DeviceID != id {
			t.Fatal("identity did not survive restart")
		}
		call("POST", "mesh/members", map[string]string{"device_id": id})
		return e, id
	}
	a, idA := enroll("adapter-a")
	b, idB := enroll("adapter-b")
	must(t, a.Start())
	if a.Start() != errBusy {
		t.Fatal("duplicate run accepted")
	}
	waitUntil(t, "first device", func() bool { return snapshot(t, a).MeshActive })
	must(t, b.Start())
	waitUntil(t, "second device", func() bool { return snapshot(t, b).MeshActive })
	left, right := snapshot(t, a), snapshot(t, b)
	if len(left.Routes) != 1 || left.Routes[0] != right.VirtualIP+"/32" {
		t.Fatal("wrong platform routes")
	}
	send := func(sender, receiver *Engine, pkt []byte) {
		t.Helper()
		waitUntil(t, "relayed packet", func() bool {
			must(t, sender.WritePacket(pkt))
			got, err := receiver.ReadPacket(125)
			must(t, err)
			return bytes.Equal(got, pkt)
		})
	}
	out := vpnPacket(left.VirtualIP, right.VirtualIP)
	send(a, b, out)
	send(b, a, vpnPacket(right.VirtualIP, left.VirtualIP))
	call("POST", "mesh/acls", map[string]any{"acls": []map[string]any{{"source_peer": idA, "proto": "udp", "port": 12345, "action": "deny"}}})
	waitUntil(t, "outbound ACL update", func() bool {
		must(t, a.WritePacket(out))
		return snapshot(t, a).Denied > 0
	})
	call("DELETE", "mesh/members/"+idB, nil)
	waitUntil(t, "membership withdrawal", func() bool { return !snapshot(t, b).MeshActive && len(snapshot(t, a).Routes) == 0 })
	if a.WritePacket(out) == nil || b.WritePacket(out) == nil {
		t.Fatal("departed device still reachable")
	}
	blocked := make(chan struct{})
	go func() { defer close(blocked); _, _ = b.ReadPacket(60000) }()
	b.Stop()
	select {
	case <-blocked:
	case <-time.After(time.Second):
		t.Fatal("Stop did not interrupt the packet reader")
	}
	must(t, b.Start())
	waitUntil(t, "session restart", func() bool { return snapshot(t, b).Connected })
	call("POST", "devices/"+idA+"/revoke", struct{}{})
	waitUntil(t, "revocation", func() bool { return !snapshot(t, a).Running })
	if snapshot(t, a).LastError != "device revoked" || snapshot(t, a).MeshActive || a.WritePacket(out) == nil {
		t.Fatal("revoked engine retained a live network")
	}
}
