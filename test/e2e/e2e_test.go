package e2e

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestTCPProxy publishes a local TCP echo through the server and exercises
// it like a real user would.
func TestTCPProxy(t *testing.T) {
	env := newEnv(t)
	env.setup("correct-horse-battery")

	echoAddr, echoConns, stopEcho := tcpEcho(t)
	defer stopEcho()

	devID := env.enrollClient("home-server")

	created := env.createApp(devID, "echo", "tcp", echoAddr, nil)
	app, _ := created["app"].(map[string]any)
	if app == nil {
		t.Fatalf("no app in create response: %v", created)
	}
	port := int(toFloat(app["remote_port"]))
	if port == 0 {
		t.Fatal("no remote port assigned")
	}
	env.waitAppAccessible(appID(app), 10*time.Second)

	for i := 0; i < 5; i++ {
		payload := fmt.Sprintf("hello-%d", i)
		got := dialWriteRead(t, fmt.Sprintf("127.0.0.1:%d", port), payload)
		if got != payload {
			t.Fatalf("roundtrip %d: got %q want %q", i, got, payload)
		}
	}
	// Accepts race with data flowing; poll briefly for the counter.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && echoConns.get() < 5 {
		time.Sleep(50 * time.Millisecond)
	}
	if got := echoConns.get(); got != 5 {
		t.Fatalf("echo server saw %d connections, want 5", got)
	}

	// Stats must reflect real traffic (accounted live, polled briefly).
	stDeadline := time.Now().Add(2 * time.Second)
	var st map[string]any
	for time.Now().Before(stDeadline) {
		st = env.appStatus(appID(app))
		if bi, _ := toFloatE(st["bytes_in"]); bi > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if bi, _ := toFloatE(st["bytes_in"]); bi <= 0 {
		t.Fatalf("bytes_in not counted: %v", st)
	}

	// Disable the app: the public port must stop answering.
	env.mustAPI("POST", fmt.Sprintf("/api/apps/%s/disable", appID(app)), nil, 200)
	time.Sleep(300 * time.Millisecond)
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 2*time.Second)
	if err == nil {
		conn.Close()
		t.Fatal("disabled app still accepts connections")
	}

	// Re-enable and confirm recovery.
	env.mustAPI("POST", fmt.Sprintf("/api/apps/%s/enable", appID(app)), nil, 200)
	reDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(reDeadline) {
		if got := dialWriteRead(t, fmt.Sprintf("127.0.0.1:%d", port), "back"); got == "back" {
			return // success
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("app did not recover after enable")
}

func appID(app map[string]any) string {
	id, _ := app["id"].(string)
	return id
}

func toFloat(v any) float64 {
	f, _ := toFloatE(v)
	return f
}

func toFloatE(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int64:
		return float64(n), true
	case int:
		return float64(n), true
	default:
		return 0, false
	}
}

// TestUDPOProxy publishes a local UDP echo.
func TestUDPProxy(t *testing.T) {
	env := newEnv(t)
	env.setup("correct-horse-battery")

	echoAddr, echoCount, stopEcho := udpEcho(t)
	defer stopEcho()

	devID := env.enrollClient("nas")
	created := env.createApp(devID, "game-udp", "udp", echoAddr, nil)
	app, _ := created["app"].(map[string]any)
	port := int(toFloat(app["remote_port"]))
	env.waitAppAccessible(appID(app), 10*time.Second)

	srvAddr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: port}
	conn, err := net.DialUDP("udp", nil, srvAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for i := 0; i < 5; i++ {
		payload := fmt.Sprintf("pkt-%d", i)
		if _, err := conn.Write([]byte(payload)); err != nil {
			t.Fatalf("udp write: %v", err)
		}
		buf := make([]byte, 512)
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, err := conn.Read(buf)
		if err != nil {
			t.Fatalf("udp read %d: %v", i, err)
		}
		if string(buf[:n]) != payload {
			t.Fatalf("udp roundtrip %d: got %q want %q", i, string(buf[:n]), payload)
		}
	}
	if got := echoCount.get(); got < 5 {
		t.Fatalf("udp echo saw %d packets, want >= 5", got)
	}
}

// TestHTTPProxy routes by Host through the vHTTP front door and preserves
// the visitor IP.
func TestHTTPProxy(t *testing.T) {
	env := newEnv(t)
	env.setup("correct-horse-battery")

	helloAddr, stopHello := httpHello(t)
	defer stopHello()

	devID := env.enrollClient("blog-box")
	created := env.createApp(devID, "blog", "http", helloAddr, map[string]any{"subdomain": "diary"})
	app, _ := created["app"].(map[string]any)
	env.waitAppAccessible(appID(app), 10*time.Second)

	req, err := http.NewRequest("GET", "http://"+env.httpVhost+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "diary.vhost.example.test"
	resp, err := env.hc.Do(req)
	if err != nil {
		t.Fatalf("vhost request: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "hello from diary.vhost.example.test") {
		t.Fatalf("unexpected body: %q", string(body))
	}
	if !strings.Contains(string(body), "xff=127.0.0.1") {
		t.Fatalf("visitor IP not forwarded: %q", string(body))
	}

	// An unregistered host must get the polite 404 page.
	req2, _ := http.NewRequest("GET", "http://"+env.httpVhost+"/", nil)
	req2.Host = "stranger.vhost.example.test"
	resp2, err := env.hc.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Fatalf("unregistered host status = %d, want 404", resp2.StatusCode)
	}
}

// TestPrivateAccess publishes an STCP app on one device and reaches it via
// a visitor on another device, brokered by the server.
func TestPrivateAccess(t *testing.T) {
	env := newEnv(t)
	env.setup("correct-horse-battery")

	echoAddr, _, stopEcho := tcpEcho(t)
	defer stopEcho()

	provider := env.enrollClient("home-nas")
	visitorDev := env.enrollClient("office-pc")

	created := env.createApp(provider, "private-files", "stcp", echoAddr, nil)
	app, _ := created["app"].(map[string]any)
	env.waitAppAccessible(appID(app), 10*time.Second)
	secret, _ := created["secret"].(string)
	if secret == "" {
		t.Fatal("stcp create must return a secret")
	}
	if appID(app) == "" {
		t.Fatal("missing app id")
	}

	denied := map[string]any{"device_id": visitorDev, "target_device_id": provider, "target_app_id": appID(app), "local_port": freePort(t)}
	env.mustAPI("POST", "/api/visitors", denied, 403)
	denied["secret"] = secret + "x"
	env.mustAPI("POST", "/api/visitors", denied, 403)
	denied["secret"] = secret
	denied["local_port"] = 70000
	env.mustAPI("POST", "/api/visitors", denied, 400)
	// Create a visitor on the second device pointing at the private app.
	vres := env.mustAPI("POST", "/api/visitors", map[string]any{
		"device_id":        visitorDev,
		"secret":           created["secret"],
		"name":             "office access",
		"target_device_id": provider,
		"target_app_id":    appID(app),
		"local_port":       freePort(t),
	}, 200)

	// The visitor config is pushed asynchronously; poll the overview until
	// the visitor shows up, then connect through its local port.
	var visitorPort int
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		_, out := env.api("GET", "/api/overview", nil)
		visitors, _ := out["visitors"].([]any)
		if len(visitors) >= 1 {
			v, _ := visitors[0].(map[string]any)
			visitorPort = int(toFloat(v["local_port"]))
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if visitorPort == 0 {
		t.Fatalf("visitor never appeared: %v", vres)
	}

	// Wait briefly for the visitor listener to start on the client.
	var lastErr error
	for i := 0; i < 30; i++ {
		got := dialWriteRead(t, fmt.Sprintf("127.0.0.1:%d", visitorPort), "secret-op")
		if got == "secret-op" {
			lastErr = nil
			break
		}
		lastErr = fmt.Errorf("got %q", got)
		time.Sleep(200 * time.Millisecond)
	}
	if lastErr != nil {
		t.Fatalf("private access failed: %v", lastErr)
	}
}

// TestDeviceRevoke verifies a revoked device is cut off and stays out.
func TestDeviceRevoke(t *testing.T) {
	env := newEnv(t)
	env.setup("correct-horse-battery")

	devID := env.enrollClient("rogue-device")
	env.mustAPI("POST", fmt.Sprintf("/api/devices/%s/revoke", devID), nil, 200)

	// The live session is closed promptly.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		_, out := env.api("GET", "/api/overview", nil)
		devices, _ := out["devices"].([]any)
		online := false
		for _, d := range devices {
			dv, _ := d.(map[string]any)
			if dv["id"] == devID {
				online = dv["online"] == true
			}
		}
		if !online {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("revoked device still shows online")
}

// TestConfigPush edits an app and verifies the new settings reach the
// device (applied version catches up).
func TestConfigPush(t *testing.T) {
	env := newEnv(t)
	env.setup("correct-horse-battery")

	echoAddr, _, stopEcho := tcpEcho(t)
	defer stopEcho()
	devID := env.enrollClient("push-target")

	created := env.createApp(devID, "cfg-app", "tcp", echoAddr, map[string]any{"max_mbps": 10})
	app, _ := created["app"].(map[string]any)
	env.waitAppAccessible(appID(app), 10*time.Second)

	// Bandwidth limit: writes should be capped (10 Mbps ≈ 1.25 MB/s).
	// 8 MiB is large enough to saturate kernel sockets and the mux stream
	// window, so throttling becomes observable. Bounds are generous to
	// stay stable on loaded CI machines.
	port := int(toFloat(app["remote_port"]))
	payload := bytes.Repeat([]byte("A"), 8<<20)
	start := time.Now()
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		io.Copy(io.Discard, conn) //nolint:errcheck
	}()
	_, err = conn.Write(payload)
	if err != nil {
		t.Fatalf("throttled write: %v", err)
	}
	conn.Close()
	<-done
	elapsed := time.Since(start)
	if elapsed < 2*time.Second {
		t.Fatalf("8MiB at 10Mbps took %v; limiter not enforced", elapsed)
	}
	if elapsed > 30*time.Second {
		t.Fatalf("8MiB at 10Mbps took %v; limiter absurdly slow", elapsed)
	}

	// Update the app: new settings push to the device and applied_version
	// must catch up with config_version.
	env.mustAPI("POST", fmt.Sprintf("/api/apps/%s", appID(app)), map[string]any{"max_mbps": 0}, 200)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		_, out := env.api("GET", "/api/overview", nil)
		devices, _ := out["devices"].([]any)
		ok := false
		for _, d := range devices {
			dv, _ := d.(map[string]any)
			if dv["id"] == devID {
				cv, _ := toFloatE(dv["config_version"])
				av, _ := toFloatE(dv["applied_version"])
				if cv > 0 && cv == av {
					ok = true
				}
			}
		}
		if ok {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("applied_version never caught up with config_version")
}
