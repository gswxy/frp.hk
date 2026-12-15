package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestBrowserDirect uses an installed Chromium and Playwright. It deliberately
// does not substitute a mock ICE transport when the browser is unavailable.
func TestBrowserDirect(t *testing.T) {
	if os.Getenv("FRPHK_BROWSER") != "1" {
		t.Skip("set FRPHK_BROWSER=1 with Playwright and Chrome installed")
	}
	env := newEnv(t)
	env.setup("correct-horse-battery")
	asset := bytes.Repeat([]byte("0123456789abcdef"), 65536)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			fmt.Fprint(w, "<!doctype html><html><head><title>Direct test</title></head><body>Direct test</body></html>")
			return
		}
		http.ServeContent(w, r, "check.bin", time.Time{}, bytes.NewReader(asset))
	}))
	defer origin.Close()
	d := env.enrollClient("origin")
	out := env.createApp(d, "site", "http", strings.TrimPrefix(origin.URL, "http://"), map[string]any{"domains": []string{"test.localhost"}, "p2p_enabled": true})
	id := appID(out["app"].(map[string]any))
	env.waitAppAccessible(id, 10*time.Second)
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "browser.cjs", "http://"+strings.Replace(env.httpVhost, "127.0.0.1", "test.localhost", 1)+"/", fmt.Sprintf("%x", sha256.Sum256(asset)))
	msg, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("browser: %v %s", err, msg)
	}
	t.Log(string(msg))
	stats := env.mustAPI("GET", "/api/stats/direct", nil, 200)["web"].(map[string]any)[id].(map[string]any)
	if toFloat(stats["bytes_direct"]) < float64(len(asset)) || toFloat(stats["sessions"]) < 1 {
		t.Fatalf("missing device report: %v", stats)
	}
}
