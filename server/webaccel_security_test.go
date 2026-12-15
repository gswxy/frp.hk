package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/transport"
	"github.com/gswxy/frp.hk/server/store"
)

type webOfferRecorder struct {
	transport.Link
	offers []protocol.WebSignal
}

func (l *webOfferRecorder) Send(kind protocol.MsgType, payload any) error {
	if kind != protocol.TypeWebSignal {
		return errors.New("unexpected control frame")
	}
	l.offers = append(l.offers, *payload.(*protocol.WebSignal))
	return nil
}

func browserOffer(t *testing.T, app *store.App) (*WebAccel, *webOfferRecorder, *http.Request, string) {
	t.Helper()
	rec := &webOfferRecorder{}
	s := &Server{sessions: NewSessionRegistry()}
	s.sessions.Replace(newDeviceSession(rec, app.DeviceID, 0))
	w := NewWebAccel(s)
	r := httptest.NewRequest(http.MethodPost, "https://Site.Example.com"+offerAPI, nil)
	r = r.WithContext(context.WithValue(r.Context(), ctxKeyApp{}, app))
	sid, token, err := w.NewSession(app, r)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("X-FRPHK-Token", token)
	return w, rec, r, sid
}

func TestWebSessionBrowserBinding(t *testing.T) {
	app := testApp(true, false)
	w, rec, r, sid := browserOffer(t, app)
	other := *app
	other.DeviceID = "other"
	for _, tc := range []struct {
		name string
		edit func(*http.Request)
	}{
		{"host", func(r *http.Request) { r.Host = "other.example.com" }},
		{"port", func(r *http.Request) { r.Host += ":8888" }},
		{"ip", func(r *http.Request) { r.RemoteAddr = "192.0.2.27:4567" }},
		{"missing token", func(r *http.Request) { r.Header.Del("X-FRPHK-Token") }},
		{"changed provider", func(r *http.Request) {
			*r = *r.WithContext(context.WithValue(r.Context(), ctxKeyApp{}, &other))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := r.Clone(r.Context())
			tc.edit(bad)
			if err := w.QueueOffer(bad, sid, "offer"); err == nil {
				t.Fatal("accepted a mismatched browser request")
			}
		})
	}
	r.RemoteAddr = clientIP(r) + ":7654"
	r.Host = strings.ToLower(r.Host)
	if err := w.QueueOffer(r, sid, "offer"); err != nil {
		t.Fatal(err)
	}
	if w.QueueOffer(r, sid, "duplicate") == nil || len(rec.offers) != 1 {
		t.Fatal("offer must reach the provider exactly once")
	}
	got := rec.offers[0]
	proof := sha256.Sum256([]byte(r.Header.Get("X-FRPHK-Token")))
	if got.Kind != "offer" || got.AppID != app.ID || got.SessionID != sid || got.Host != r.Host ||
		got.ExpiresAt != w.sessions[sid].expires.Unix() || !bytes.Equal(got.TokenHash, proof[:]) {
		t.Fatal("provider did not receive the scoped session proof")
	}
}

func TestWebAnswerSingleUse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := testApp(true, false)
		w, _, r, sid := browserOffer(t, app)
		submit := func(device, id, sdp string) {
			w.SubmitAnswer(device, &protocol.WebSignal{Kind: "answer", AppID: id, SessionID: sid, SDP: sdp})
		}
		submit(app.DeviceID, app.ID, "too early")
		if err := w.QueueOffer(r, sid, "offer"); err != nil {
			t.Fatal(err)
		}
		submit("other", app.ID, "wrong device")
		submit(app.DeviceID, "other", "wrong app")
		submit(app.DeviceID, app.ID, "")
		submit(app.DeviceID, app.ID, strings.Repeat("a", (128<<10)+1))
		if _, err := w.WaitAnswer(r, sid, time.Second); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("unexpected response to invalid answers: %v", err)
		}
		bad := r.Clone(r.Context())
		bad.Header.Del("X-FRPHK-Token")
		if _, err := w.WaitAnswer(bad, sid, time.Second); err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("unauthenticated poll was not rejected immediately")
		}

		done := make(chan struct{})
		go func() {
			defer close(done)
			if answer, err := w.WaitAnswer(r, sid, time.Second); err != nil || answer != "first" {
				t.Errorf("answer = %q, err = %v", answer, err)
			}
		}()
		synctest.Wait()
		if _, err := w.WaitAnswer(r, sid, time.Second); err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("concurrent poll was not rejected immediately")
		}
		submit(app.DeviceID, app.ID, "first")
		submit(app.DeviceID, app.ID, "second")
		<-done
		if _, err := w.WaitAnswer(r, sid, time.Second); err == nil || w.VerifyToken(r.Header.Get("X-FRPHK-Token"), sid, app.ID) {
			t.Fatal("consumed session still usable")
		}
	})
}

func TestWebSessionExpirationAndCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := testApp(true, false)
		w, _, r, sid := browserOffer(t, app)
		if err := w.QueueOffer(r, sid, "offer"); err != nil {
			t.Fatal(err)
		}
		for i := 1; i < maxWebSessions; i++ {
			w.sessions[strconv.Itoa(i)] = &webSession{expires: time.Now().Add(2 * webSessionTTL)}
		}
		if _, _, err := w.NewSession(app, r); err == nil {
			t.Fatal("session cap ignored")
		}
		start := time.Now()
		if _, err := w.WaitAnswer(r, sid, 2*webSessionTTL); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != webSessionTTL {
			t.Fatalf("poll exceeded session lifetime or failed early: %v", err)
		}
		w.SubmitAnswer(app.DeviceID, &protocol.WebSignal{Kind: "answer", AppID: app.ID, SessionID: sid, SDP: "late"})
		if w.sessions[sid].done || w.VerifyToken(r.Header.Get("X-FRPHK-Token"), sid, app.ID) {
			t.Fatal("expired session accepted an answer or token")
		}
		if _, _, err := w.NewSession(app, r); err != nil || w.sessions[sid] != nil || len(w.sessions) != maxWebSessions {
			t.Fatalf("expired slot not reclaimed: %v", err)
		}
	})
}

func TestBrowserSessionOrigin(t *testing.T) {
	s, _ := newTestWebAccel(t)
	s.cfg.Server.PunchPort = 0
	handler := s.HandleBrowserAPI(http.NotFound)
	app := testApp(true, false)
	for _, tc := range []struct {
		origin string
		want   int
	}{
		{"https://other.example.com", http.StatusForbidden},
		{"http://site.example.com", http.StatusForbidden},
		{"https://site.example.com:8443", http.StatusForbidden},
		{"null", http.StatusForbidden},
		{"https://Site.Example.com", http.StatusOK},
	} {
		r := httptest.NewRequest(http.MethodPost, "https://site.example.com"+sessionAPI, nil)
		r.Header.Set("Origin", tc.origin)
		rec := httptest.NewRecorder()
		handler(rec, r.WithContext(context.WithValue(r.Context(), ctxKeyApp{}, app)))
		if rec.Code != tc.want || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("origin %q: got %d, want %d with no-store", tc.origin, rec.Code, tc.want)
		}
	}
}
