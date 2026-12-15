package e2e

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

// sinkEcho starts a server that reads EVERYTHING until EOF (it only
// finishes when the upload's half-close arrives intact), then replies
// with the payload's SHA-256 and byte count and closes. Any lost or
// premature EOF in the forwarding chain makes the reply never arrive or
// disagree — the strictest half-close check there is.
func sinkEcho(t *testing.T) (addr string, stop func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				h := sha256.New()
				n, _ := io.Copy(h, c) // drains until the FIN arrives
				fmt.Fprintf(c, "%x %d\n", h.Sum(nil), n)
			}(conn)
		}
	}()
	return ln.Addr().String(), func() {
		ln.Close()
		<-done
	}
}

// halfCloseRound sends payload, shuts down its write side and expects the
// sink reply. It fails on truncation, corruption or a stalled download.
func halfCloseRound(t *testing.T, addr string, payload []byte) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
	want := sha256.Sum256(payload)
	reply, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	wantReply := fmt.Sprintf("%x %d\n", want, len(payload))
	if string(reply) != wantReply {
		t.Fatalf("sink mismatch: got %q want %q", reply, wantReply)
	}
}

// TestPublicTCPHalfClose pushes a multi-megabyte payload through a public
// TCP app with a write-side shutdown and verifies the origin saw all of
// it. On transports without stream half-close the download used to die
// the moment the upload finished.
func TestPublicTCPHalfClose(t *testing.T) {
	env := newEnv(t)
	env.setup("correct-horse-battery")

	echoAddr, stopEcho := sinkEcho(t)
	defer stopEcho()

	dev := env.enrollClient("home-nas")
	created := env.createApp(dev, "sink", "tcp", echoAddr, nil)
	app, _ := created["app"].(map[string]any)
	env.waitAppAccessible(appID(app), 10*time.Second)

	payload := bytes.Repeat([]byte("frphk-halfclose."), 128*1024) // 2 MiB
	port := int(toFloat(app["remote_port"]))
	halfCloseRound(t, fmt.Sprintf("127.0.0.1:%d", port), payload)
}

// TestRelayHalfClose does the same through an stcp visitor on the
// server-relayed path (both devices without P2P), where half-close has
// no native transport support: the pair protocol must deliver the EOF.
func TestRelayHalfClose(t *testing.T) {
	env := newEnv(t)
	env.setup("correct-horse-battery")

	echoAddr, stopEcho := sinkEcho(t)
	defer stopEcho()

	provider := env.enrollClient("home-nas")
	visitorDev := env.enrollClient("office-pc")

	created := env.createApp(provider, "sink", "stcp", echoAddr, nil)
	app, _ := created["app"].(map[string]any)
	env.waitAppAccessible(appID(app), 10*time.Second)

	env.mustAPI("POST", "/api/visitors", map[string]any{
		"device_id":        visitorDev,
		"secret":           created["secret"],
		"name":             "office access",
		"target_device_id": provider,
		"target_app_id":    appID(app),
		"local_port":       freePort(t),
	}, 200)

	// Wait for the visitor listener, then hammer the relayed pair path.
	addr := ""
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		_, out := env.api("GET", "/api/overview", nil)
		visitors, _ := out["visitors"].([]any)
		if len(visitors) >= 1 {
			v, _ := visitors[0].(map[string]any)
			addr = fmt.Sprintf("127.0.0.1:%d", int(toFloat(v["local_port"])))
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if addr == "" {
		t.Fatal("visitor never appeared")
	}
	// The listener may need a moment after the config sync lands.
	var lastErr error
	for i := 0; i < 30; i++ {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			conn.Close()
			lastErr = nil
			break
		}
		lastErr = err
		time.Sleep(200 * time.Millisecond)
	}
	if lastErr != nil {
		t.Fatalf("visitor listener never came up: %v", lastErr)
	}

	payload := bytes.Repeat([]byte("relay-halfclose."), 128*1024) // ~2 MiB
	halfCloseRound(t, addr, payload)
	// A second round on a fresh connection: pair joining must be
	// per-connection, never cross-wired.
	halfCloseRound(t, addr, []byte("second-connection-check"))
}
