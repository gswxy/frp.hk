//go:build !android && !ios && !frphk_mobile

// Only service-publishing devices may act as browser WebRTC providers.
package client

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/transport"
)

func TestWebProviderAssetPaths(t *testing.T) {
	for _, p := range []string{"/images/cat.PNG", "/public/photos/a%20b.jpg", "/media/song.mp3", "/downloads/sample.zip"} {
		if !validAssetPath(p) {
			t.Errorf("public asset refused: %q", p)
		}
	}
	for _, p := range []string{
		"/", "image.png", "//example.com/image.png", "https://example.com/image.png",
		"/index.html", "/script.js", "/picture.svg", "/file.jpg?version=1", "/file.jpg#preview",
		"/admin/banner.png", "/nested/Api/file.pdf", "/.hidden/a.png", "/user/.avatar.png",
		"/account/name.pdf", "/wp-admin/icon.png", "/private/picture.jpg", "/auth/qr.png",
		"/%61dmin/banner.png", "/a/%2e%2e/b.png", "/a/%252e%252e/b.png", "/a/../b.png",
		"/a%5cb.png", "/a%00b.png", "/a%3fb.png", "/a%23b.png", "/a;b.png", "/a//b.png",
		"/" + strings.Repeat("a", 4092) + ".png",
	} {
		if validAssetPath(p) {
			t.Errorf("unsafe or unsupported path accepted: %.80q", p)
		}
	}
}

type webSignalRecorder struct {
	transport.Link
	reply protocol.WebSignal
}

func (r *webSignalRecorder) Send(kind protocol.MsgType, msg any) error {
	if kind == protocol.TypeWebSignal {
		r.reply = *msg.(*protocol.WebSignal)
	}
	return nil
}

func TestWebProviderOfferAdmission(t *testing.T) {
	rt := &appRuntime{spec: config.AppSpec{ID: "site", Kind: config.KindHTTP, P2PEnabled: true}}
	w := newWebProvider(&Client{active: map[string]*appRuntime{rt.spec.ID: rt}})
	// No test offer should start ICE, even if a validation check regresses.
	for len(w.slots) < cap(w.slots) {
		w.slots <- struct{}{}
	}
	for _, tc := range []struct {
		name   string
		size   int
		expiry time.Duration
		want   string
	}{
		{"expired", sha256.Size, -time.Minute, "app unavailable"},
		{"short proof", sha256.Size - 1, time.Minute, "app unavailable"},
		{"missing proof", 0, time.Minute, "app unavailable"},
		{"at capacity", sha256.Size, time.Minute, "busy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &webSignalRecorder{}
			sig := &protocol.WebSignal{
				AppID: rt.spec.ID, SessionID: "browser", Kind: "offer",
				TokenHash: make([]byte, tc.size), ExpiresAt: time.Now().Add(tc.expiry).Unix(),
			}
			w.HandleSignal(t.Context(), rec, sig)
			got := rec.reply
			if got.Kind != "error" || got.Error != tc.want || got.AppID != sig.AppID || got.SessionID != sig.SessionID || len(got.TokenHash) != 0 {
				t.Fatalf("expected scoped refusal %q, got %q", tc.want, got.Error)
			}
		})
	}
}

func TestWebProviderFrameLimits(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := &webSessionConn{ctx: t.Context(), requests: map[string]context.CancelFunc{"active": cancel}}
	frame := func(kind byte, id string) []byte {
		payload, err := json.Marshal(channelRequest{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		out := make([]byte, 5, len(payload)+5)
		out[0] = kind
		binary.BigEndian.PutUint32(out[1:], uint32(len(payload)))
		return append(out, payload...)
	}
	badLength := frame(frameRequest, "new")
	badLength[4]++
	oversized := append(frame(frameRequest, "new"), strings.Repeat(" ", 8192)...)
	binary.BigEndian.PutUint32(oversized[1:], uint32(len(oversized)-5))
	for _, data := range [][]byte{
		{frameRequest}, badLength, oversized, frame(frameRequest, strings.Repeat("a", 65)),
		frame(frameRequest, "active"), frame(frameCancel, "unknown"), frame(frameResponse, "new"),
	} {
		s.handleFrame(nil, data)
	}
	if s.started != 0 || len(s.requests) != 1 || ctx.Err() != nil {
		t.Fatal("invalid or duplicate frames affected the active request")
	}
	s.handleFrame(nil, frame(frameCancel, "active"))
	if ctx.Err() == nil {
		t.Fatal("matching cancellation did not stop the request")
	}
}

func TestWebProviderOriginRestrictions(t *testing.T) {
	var calls atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Host != "site.example.com" || r.Header.Get("Range") != "bytes=0-99" {
			t.Error("missing host or range on provider request")
		}
		switch r.URL.Path {
		case "/redirect.png":
			http.Redirect(w, r, "/target.png", http.StatusFound)
			return
		case "/target.png":
			t.Error("provider followed redirect")
			w.WriteHeader(http.StatusForbidden)
			return
		case "/large.png":
			w.Header().Set("Content-Length", strconv.Itoa(maxAssetBytes+1))
		case "/cookie.png":
			w.Header().Set("Set-Cookie", "mode=light")
		case "/private.png":
			w.Header().Set("Cache-Control", "Private, max-age=60")
		case "/nostore.png":
			w.Header().Set("Cache-Control", "no-store")
		case "/encoded.png":
			w.Header().Set("Content-Encoding", "gzip")
		case "/html.png":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		default:
			t.Error("ineligible request reached origin")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusPartialContent)
	}))
	defer origin.Close()
	rt := &appRuntime{spec: config.AppSpec{ID: "site", Local: origin.URL}}
	w := newWebProvider(&Client{active: map[string]*appRuntime{rt.spec.ID: rt}})
	s := &webSessionConn{app: rt, host: "site.example.com", ctx: t.Context()}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request := func(method, path, byteRange string, wantCalls int32) {
		t.Helper()
		before := calls.Load()
		req := channelRequest{ID: "image", Method: method, Path: path, Range: byteRange}
		if err := s.serveRequest(ctx, w, &req); err == nil || err.Error() != "use HTTP" {
			t.Errorf("%s %s range %q: expected HTTP fallback, got %v", method, path, byteRange, err)
		}
		if got := calls.Load() - before; got != wantCalls {
			t.Errorf("%s: got %d origin calls, want %d", path, got, wantCalls)
		}
	}
	request("POST", "/image.png", "", 0)
	request("GET", "/api/image.png", "", 0)
	request("GET", "/image.png", "bytes=0-1,4-6", 0)
	request("GET", "/image.png", "items=1-2", 0)
	for _, path := range []string{"/redirect.png", "/large.png", "/cookie.png", "/private.png", "/nostore.png", "/encoded.png", "/html.png"} {
		request("GET", path, "bytes=0-99", 1)
	}
	w.c.active[rt.spec.ID] = &appRuntime{spec: rt.spec}
	if err := s.serveRequest(ctx, w, &channelRequest{Method: "GET", Path: "/image.png"}); err == nil || err.Error() != "app changed" {
		t.Errorf("obsolete runtime still allowed: %v", err)
	}
}
