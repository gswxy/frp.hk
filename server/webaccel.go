package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/util"
	"github.com/gswxy/frp.hk/server/store"
)

// WebAccel implements the browser side of "smart direct" website
// acceleration: session tokens, WebRTC signaling relay, stats collection
// and the static SDK assets. The heavy lifting (ICE, DTLS, SCTP) happens
// between the browser and the provider device; this type only brokers
// the introduction and records the truth about what happened.
type WebAccel struct {
	srv *Server
	log *slog.Logger

	key      [32]byte
	mu       sync.Mutex
	sessions map[string]*webSession

	limiter     *sessionLimiter
	limiterOnce sync.Once
}

// webSession is one browser direct-connection negotiation.
type webSession struct {
	appID, deviceID, host, ip string
	expires                   time.Time
	offered, waiting, done    bool
	answer, answerErr         string
	answered                  chan struct{}
	proof                     [32]byte
}

// Sessions are short lived and never carry the server signing key to a device.
const webSessionTTL = 90 * time.Second
const maxWebSessions = 1024

func NewWebAccel(s *Server) *WebAccel {
	w := &WebAccel{srv: s, log: s.log, sessions: make(map[string]*webSession)}
	rand.Read(w.key[:])
	return w
}

// NewSession binds a short-lived token to one browser, host and application.
// Only its digest crosses the authenticated control link to the provider.
func (w *WebAccel) NewSession(app *store.App, r *http.Request) (sid, token string, err error) {
	now := time.Now()
	s := &webSession{appID: app.ID, deviceID: app.DeviceID, host: strings.ToLower(r.Host), ip: clientIP(r), expires: now.Add(webSessionTTL), answered: make(chan struct{})}
	sid = "ws-" + util.RandomID(16)
	mac := hmac.New(sha256.New, w.key[:])
	for _, field := range []string{sid, s.appID, s.host, s.ip} {
		mac.Write([]byte(field))
		mac.Write([]byte{0})
	}
	var exp [8]byte
	binary.BigEndian.PutUint64(exp[:], uint64(s.expires.Unix()))
	mac.Write(exp[:])
	token = base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	s.proof = sha256.Sum256([]byte(token))
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, old := range w.sessions {
		if !now.Before(old.expires) {
			delete(w.sessions, id)
		}
	}
	if len(w.sessions) >= maxWebSessions {
		return "", "", errors.New("too many browser sessions")
	}
	w.sessions[sid] = s
	return sid, token, nil
}

func (s *webSession) valid(token, appID string) bool {
	if s == nil || appID != s.appID || !time.Now().Before(s.expires) {
		return false
	}
	got := sha256.Sum256([]byte(token))
	return hmac.Equal(s.proof[:], got[:])
}

func (w *WebAccel) VerifyToken(token, sid, appID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.sessions[sid].valid(token, appID)
}

func (s *webSession) allows(r *http.Request, app *store.App) bool {
	return app != nil && s.valid(r.Header.Get("X-FRPHK-Token"), app.ID) && s.deviceID == app.DeviceID && s.host == strings.ToLower(r.Host) && s.ip == clientIP(r)
}

func (w *WebAccel) QueueOffer(r *http.Request, sid, sdp string) error {
	w.mu.Lock()
	s := w.sessions[sid]
	if !s.allows(r, appFromContext(r)) || s.offered {
		w.mu.Unlock()
		return errors.New("offer refused")
	}
	s.offered = true
	w.mu.Unlock()
	ds := w.srv.sessions.Get(s.deviceID)
	if ds == nil {
		return errors.New("provider offline")
	}
	return ds.sess.Send(protocol.TypeWebSignal, &protocol.WebSignal{
		SessionID: sid, AppID: s.appID, Kind: "offer", SDP: sdp, Host: s.host,
		TokenHash: s.proof[:], ExpiresAt: s.expires.Unix(),
	})
}

// Only the authenticated device that received the offer can complete it.
func (w *WebAccel) SubmitAnswer(deviceID string, sig *protocol.WebSignal) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.sessions[sig.SessionID]
	if s == nil || s.deviceID != deviceID || s.appID != sig.AppID || !s.offered || s.done || !time.Now().Before(s.expires) {
		return
	}
	switch sig.Kind {
	case "answer":
		if len(sig.SDP) == 0 || len(sig.SDP) > 128<<10 {
			return
		}
		s.answer = sig.SDP
	case "error":
		s.answerErr = "provider refused negotiation"
	default:
		return
	}
	s.done = true
	close(s.answered)
}

// WaitAnswer permits one outstanding poll. Successful reads consume the session.
func (w *WebAccel) WaitAnswer(r *http.Request, sid string, timeout time.Duration) (string, error) {
	w.mu.Lock()
	s := w.sessions[sid]
	if !s.allows(r, appFromContext(r)) || !s.offered || s.waiting {
		w.mu.Unlock()
		return "", errors.New("answer refused")
	}
	s.waiting = true
	w.mu.Unlock()
	defer func() { w.mu.Lock(); s.waiting = false; w.mu.Unlock() }()
	ctx, cancel := context.WithTimeout(r.Context(), min(timeout, time.Until(s.expires)))
	defer cancel()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-s.answered:
		w.mu.Lock()
		delete(w.sessions, sid)
		w.mu.Unlock()
		if s.answerErr != "" {
			return "", errors.New(s.answerErr)
		}
		return s.answer, nil
	}
}

// StunURL returns the self-hosted STUN endpoint for browsers, or "" when
// the UDP surface is off.
func (w *WebAccel) StunURL() string {
	port := w.srv.cfg.Server.PunchPort
	if port <= 0 {
		return ""
	}
	// The bind address is often private (cloud VPC); browsers on the
	// internet need the operator-declared public address.
	if ip := w.srv.cfg.Server.PublicIP; ip != "" {
		return "stun:" + net.JoinHostPort(ip, strconv.Itoa(port))
	}
	p1, _, _ := w.srv.udp.PublicProbeAddrs()
	if p1 == "" {
		return ""
	}
	return "stun:" + p1
}

// Stats ------------------------------------------------------------------

// RecordStat merges one device report into the aggregate.
func (w *WebAccel) RecordStat(deviceID string, rep *protocol.WebStat) {
	if rep == nil {
		return
	}
	w.srv.stat.WebStat(rep.AppID).Merge(rep)
}

// StatsFor returns the aggregated browser direct stats for an app.
func (w *WebAccel) StatsFor(appID string) *protocol.WebStat {
	return w.srv.stat.WebStat(appID).Snapshot()
}

func clientIP(r *http.Request) string {
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return host
}
