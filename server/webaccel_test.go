package server

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/server/store"
)

func testApp(p2p, hideOrigin bool) *store.App {
	return &store.App{
		ID: "app-t", DeviceID: "dev-t", Name: "t", Kind: config.KindHTTP,
		LocalAddr: "127.0.0.1:8080", Enabled: true,
		P2PEnabled: p2p, P2PHideOrigin: hideOrigin,
	}
}

// newTestWebAccel builds a minimal server on a throwaway SQLite store.
func newTestWebAccel(t *testing.T) (*Server, *WebAccel) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "frphk.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := &Server{
		cfg: DefaultConfig(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		st:  st,
	}
	s.stat = NewStats()
	s.sessions = NewSessionRegistry()
	s.paths = NewPathBook()
	s.webaccel = NewWebAccel(s)
	return s, s.webaccel
}

func TestWebTokenSignVerify(t *testing.T) {
	_, w := newTestWebAccel(t)
	r := httptest.NewRequest("POST", "/", nil)
	r.RemoteAddr = "203.0.113.9:4444"
	sid, token, err := w.NewSession(testApp(true, false), r)
	if err != nil {
		t.Fatal(err)
	}
	if !w.VerifyToken(token, sid, "app-t") {
		t.Fatal("valid token rejected")
	}
	if w.VerifyToken(token, sid, "app-other") {
		t.Fatal("token bound to another app accepted")
	}
	if w.VerifyToken(token, "ws-forged", "app-t") {
		t.Fatal("token bound to another session accepted")
	}
	if w.VerifyToken("t"+token[1:]+"x", sid, "app-t") {
		t.Fatal("tampered token accepted")
	}
	if w.VerifyToken("", sid, "app-t") {
		t.Fatal("empty token accepted")
	}
}

func TestWebSessionLimiter(t *testing.T) {
	_, w := newTestWebAccel(t)
	allowed := 0
	for i := 0; i < sessionBurst+10; i++ {
		if w.allowSession("198.51.100.7") {
			allowed++
		}
	}
	if allowed != sessionBurst {
		t.Fatalf("burst allowed %d, want %d", allowed, sessionBurst)
	}
	if !w.allowSession("198.51.100.8") {
		t.Fatal("different IP must have its own budget")
	}
}

func TestInjectScript(t *testing.T) {
	cases := []struct {
		name string
		html string
		want bool
	}{
		{"plain head", `<html><head><title>x</title></head><body></body></html>`, true},
		{"no head", `<html><body><p>hi</p></body></html>`, true},
		{"csp self allowed", `<html><head><meta http-equiv="Content-Security-Policy" content="script-src 'self'"></head><body></body></html>`, true},
		{"csp restrictive", `<html><head><meta http-equiv="Content-Security-Policy" content="script-src 'nonce-abc'"></head><body></body></html>`, false},
		{"already injected", `<html><head><script src="/.frphk/boot.js"></script></head></html>`, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := injectScript([]byte(c.html))
			if c.want && out == nil {
				t.Fatal("expected injection, got none")
			}
			if !c.want && out != nil {
				t.Fatalf("expected no injection, got %q", out)
			}
			if c.want && out != nil && !strings.Contains(string(out), "/.frphk/boot.js") {
				t.Fatalf("injection missing script tag: %q", out)
			}
		})
	}
	// Oversized documents are never buffered.
	big := make([]byte, 5<<20+10)
	if injectScript(big) != nil {
		t.Fatal("oversized document must not be injected")
	}
}

func TestWebStatAggregation(t *testing.T) {
	_, w := newTestWebAccel(t)
	w.RecordStat("dev-x", nil) // nil report must not panic
	w.RecordStat("dev-x", &protocol.WebStat{
		AppID: "app-t", Sessions: 5, Failed: 1, BytesDirect: 1024, Active: 2, RTTms: 12,
		LastFallback: "no direct candidates",
	})
	// Later reports may carry lower cumulative counters (process restart);
	// gauges like Active reflect the latest report.
	w.RecordStat("dev-x", &protocol.WebStat{AppID: "app-t", Sessions: 3, Active: 2})
	got := w.StatsFor("app-t")
	if got.Sessions != 5 || got.Failed != 1 || got.BytesDirect != 1024 || got.Active != 2 || got.RTTms != 12 {
		t.Fatalf("aggregate mismatch: %+v", got)
	}
	if got.LastFallback != "no direct candidates" {
		t.Fatalf("fallback reason lost: %+v", got)
	}
}

func TestSDKAssetsEmbedded(t *testing.T) {
	for _, name := range []string{"webaccel/boot.js", "webaccel/sw.js"} {
		if _, err := webAssets.ReadFile(name); err != nil {
			t.Fatalf("asset %s missing: %v", name, err)
		}
	}
}

