package server

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gswxy/frp.hk/server/store"
)

// Browser SDK assets, embedded so the server binary is self-contained.
//
//go:embed webaccel/boot.js webaccel/sw.js
var webAssets embed.FS

const (
	bootJSPath = "/.frphk/boot.js"
	swJSPath   = "/.frphk/sw.js"
	sessionAPI = "/.frphk/api/session"
	offerAPI   = "/.frphk/api/offer"
	answerAPI  = "/.frphk/api/answer"
)

// serveSDK handles the fixed asset endpoints. Same-origin by design, so
// the injected script never fights the site's CSP unless the site
// explicitly forbids same-origin scripts (injection is skipped then).
func (w *WebAccel) serveSDK(hh http.HandlerFunc) http.HandlerFunc {
	return func(wr http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case bootJSPath:
			wr.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			wr.Header().Set("Cache-Control", "no-cache")
			data, _ := webAssets.ReadFile("webaccel/boot.js")
			_, _ = wr.Write(data)
			return
		case swJSPath:
			wr.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			// The worker claims scope "/" from a nested path; browsers
			// require this header to allow it.
			wr.Header().Set("Service-Worker-Allowed", "/")
			wr.Header().Set("Cache-Control", "no-cache")
			data, _ := webAssets.ReadFile("webaccel/sw.js")
			_, _ = wr.Write(data)
			return
		default:
			hh(wr, r)
		}
	}
}

// HandleBrowserAPI serves the signaling endpoints on a vhost request.
// These are public (visitors have no console session) but strictly
// rate-limited and bound to the app that enabled smart direct.
func (s *Server) HandleBrowserAPI(hh http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || !strings.EqualFold(u.Host, r.Host) || (u.Scheme != "http" && u.Scheme != "https") || (u.Scheme == "https") != (r.TLS != nil) {
				http.Error(w, "origin refused", http.StatusForbidden)
				return
			}
		}
		switch r.URL.Path {
		case sessionAPI:
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			app := appFromContext(r)
			if app == nil || !app.P2PEnabled || app.P2PHideOrigin {
				http.Error(w, "not enabled", http.StatusNotFound)
				return
			}
			ip := clientIP(r)
			if !s.webaccel.allowSession(ip) {
				http.Error(w, "too many sessions", http.StatusTooManyRequests)
				return
			}
			sid, token, err := s.webaccel.NewSession(app, r)
			if err != nil {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			writeJSONFor(w, http.StatusOK, map[string]any{
				"sid": sid, "token": token, "stun": s.webaccel.StunURL(),
				"expires_in": 90,
			})
			return
		case offerAPI:
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			app := appFromContext(r)
			if app == nil || !app.P2PEnabled {
				http.Error(w, "not enabled", http.StatusNotFound)
				return
			}
			var req struct {
				SID string `json:"sid"`
				SDP string `json:"sdp"`
			}
			if err := readJSONBodyFor(r, &req, 128<<10); err != nil || req.SDP == "" {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			if err := s.webaccel.QueueOffer(r, req.SID, req.SDP); err != nil {
				http.Error(w, "offer refused", http.StatusConflict)
				return
			}
			writeJSONFor(w, http.StatusOK, map[string]any{"queued": true})
			return
		case answerAPI:
			if r.Method != http.MethodGet {
				http.Error(w, "method not allowed", 405)
				return
			}
			ans, err := s.webaccel.WaitAnswer(r, r.URL.Query().Get("sid"), 20*time.Second)
			if err == context.DeadlineExceeded {
				writeJSONFor(w, 200, map[string]bool{"pending": true})
				return
			}
			if err != nil {
				http.Error(w, "answer refused", 403)
				return
			}
			writeJSONFor(w, 200, map[string]string{"sdp": ans})
			return
		default:
			hh(w, r)
		}
	}
}

// sessionRate limits browser session creation per visitor IP.
type sessionLimiter struct {
	mu   sync.Mutex
	seen map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newSessionLimiter() *sessionLimiter {
	return &sessionLimiter{seen: map[string]*bucket{}}
}

const (
	sessionRatePerMin = 12 // new sessions per IP per minute
	sessionBurst      = 4
	sessionCachePurge = 10 * time.Minute
)

func (l *sessionLimiter) allow(key string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.seen[key]
	if b == nil {
		// Purge stale entries occasionally.
		if len(l.seen) >= 4096 {
			for k, v := range l.seen {
				if now.Sub(v.last) > sessionCachePurge {
					delete(l.seen, k)
				}
			}
		}
		if len(l.seen) >= 4096 {
			return false
		}
		b = &bucket{tokens: sessionBurst, last: now}
		l.seen[key] = b
	}
	elapsedMin := now.Sub(b.last).Minutes()
	b.tokens += elapsedMin * sessionRatePerMin
	if b.tokens > sessionBurst {
		b.tokens = sessionBurst
	}
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true
	}
	return false
}

// allowSession checks the per-IP budget.
func (w *WebAccel) allowSession(ip string) bool {
	w.limiterOnce.Do(func() { w.limiter = newSessionLimiter() })
	return w.limiter.allow(ip)
}

// ---- HTML injection ---------------------------------------------------------

const injectTag = `<script src="/.frphk/boot.js" defer></script>`

// injectScript inserts the smart-direct loader into an HTML document.
// It refuses (returns nil) when the document already disables same-origin
// scripts via CSP or when it looks too large to buffer.
func injectScript(html []byte) []byte {
	if len(html) > 4<<20 {
		return nil
	}
	lower := bytes.ToLower(html)
	// Respect Content-Security-Policy: only inject when same-origin
	// scripts are allowed ('self', the origin itself, or no script-src).
	if csp := findMetaCSP(lower); csp >= 0 {
		directive := extractScriptSrc(lower[csp:])
		if len(directive) > 0 &&
			!bytes.Contains(directive, []byte("'self'")) &&
			!bytes.Contains(directive, []byte("*")) &&
			!bytes.Contains(directive, []byte("http")) {
			return nil
		}
	}
	// Already injected (e.g. upstream test page)?
	if bytes.Contains(lower, []byte("/.frphk/boot.js")) {
		return html
	}
	idx := bytes.Index(lower, []byte("</head>"))
	tag := []byte(injectTag)
	if idx >= 0 {
		out := make([]byte, 0, len(html)+len(tag))
		out = append(out, html[:idx]...)
		out = append(out, tag...)
		out = append(out, html[idx:]...)
		return out
	}
	idx = bytes.Index(lower, []byte("<body"))
	if idx >= 0 {
		out := make([]byte, 0, len(html)+len(tag)+1)
		out = append(out, tag...)
		out = append(out, '\n')
		out = append(out, html...)
		return out
	}
	return nil
}

func findMetaCSP(lower []byte) int {
	return bytes.Index(lower, []byte("http-equiv=\"content-security-policy\""))
}

func extractScriptSrc(from []byte) []byte {
	end := bytes.IndexByte(from, '>')
	if end < 0 {
		return nil
	}
	tag := from[:end]
	i := bytes.Index(tag, []byte("script-src"))
	if i < 0 {
		return nil
	}
	rest := tag[i+len("script-src"):]
	// Directives end at the next directive separator or the attribute's
	// closing quote; single quotes are part of token values ('self').
	j := bytes.IndexAny(rest, `;"`)
	if j < 0 {
		return bytes.TrimSpace(rest)
	}
	return bytes.TrimSpace(rest[:j])
}

// helpers kept tiny; mirrors of api.go helpers but for public responses.
func writeJSONFor(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSONBodyFor(r *http.Request, v any, limit int64) error {
	defer r.Body.Close()
	return json.NewDecoder(io.LimitReader(r.Body, limit)).Decode(v)
}

// appFromContext fetches the matched app stashed by the vhost handler.
func appFromContext(r *http.Request) *store.App {
	if v, ok := r.Context().Value(ctxKeyApp{}).(*store.App); ok {
		return v
	}
	return nil
}

type ctxKeyApp struct{}
