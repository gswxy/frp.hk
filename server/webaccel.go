package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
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

	mu       sync.Mutex
	sessions map[string]*webSession

	limiter     *sessionLimiter
	limiterOnce sync.Once
}

// webSession is one browser direct-connection negotiation.
type webSession struct {
	id        string
	appID     string
	deviceID  string
	created   time.Time
	expires   time.Time
	offer     json.RawMessage
	answer    json.RawMessage
	answerErr string
	answered  chan struct{}
	ip        string
	delivered bool
}

// webSessionTTL bounds the whole negotiation; browsers that never finish
// ICE fall back to normal HTTP long before this.
const webSessionTTL = 90 * time.Second

// NewWebAccel creates the accelerator.
func NewWebAccel(s *Server) *WebAccel {
	w := &WebAccel{srv: s, log: s.log, sessions: map[string]*webSession{}}
	go w.janitor()
	return w
}

func (w *WebAccel) janitor() {
	for {
		time.Sleep(time.Minute)
		w.mu.Lock()
		for id, s := range w.sessions {
			if time.Now().After(s.expires.Add(time.Minute)) {
				delete(w.sessions, id)
			}
		}
		w.mu.Unlock()
	}
}

// p2pKey returns (creating if needed) the server-wide HMAC key used for
// web session tokens. It is distributed to devices inside their encrypted
// config documents and never appears in any public response.
func (w *WebAccel) p2pKey() ([]byte, error) {
	raw, err := w.srv.st.Setting("web_p2p_key")
	if errors.Is(err, store.ErrNotFound) {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		raw = base64.RawStdEncoding.EncodeToString(key)
		if err := w.srv.st.SetSetting("web_p2p_key", raw); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	return base64.RawStdEncoding.DecodeString(raw)
}

// NewSession issues a direct-connection session for one app. The token
// authenticates the browser to the PROVIDER device (which verifies the
// HMAC locally), so the server never needs to see any accelerated byte.
func (w *WebAccel) NewSession(app *store.App, r *http.Request) (sid, token string, err error) {
	key, err := w.p2pKey()
	if err != nil {
		return "", "", err
	}
	sid = "ws-" + util.RandomID(12)
	exp := time.Now().Add(webSessionTTL).Unix()
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(sid))
	mac.Write([]byte(app.ID))
	var expb [8]byte
	binary.BigEndian.PutUint64(expb[:], uint64(exp))
	mac.Write(expb[:])
	token = "t" + base64.RawURLEncoding.EncodeToString(append(mac.Sum(nil), expb[:]...))

	w.mu.Lock()
	w.sessions[sid] = &webSession{
		id: sid, appID: app.ID, deviceID: app.DeviceID,
		created: time.Now(), expires: time.Now().Add(webSessionTTL),
		ip: clientIP(r), answered: make(chan struct{}),
	}
	w.mu.Unlock()
	return sid, token, nil
}

// VerifyToken checks a browser token against an app on the provider side
// path (server-side re-verification is used by tests and diagnostics;
// providers do the same computation locally).
func (w *WebAccel) VerifyToken(token, sid, appID string) bool {
	key, err := w.p2pKey()
	if err != nil || len(token) < 2 || token[0] != 't' {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(token[1:])
	if err != nil || len(raw) != 40 {
		return false
	}
	exp := int64(binary.BigEndian.Uint64(raw[32:]))
	if time.Now().Unix() > exp {
		return false
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(sid))
	mac.Write([]byte(appID))
	mac.Write(raw[32:])
	return hmac.Equal(mac.Sum(nil), raw[:32])
}

// QueueOffer stores the browser's SDP offer and forwards it to the
// provider device over its control channel.
func (w *WebAccel) QueueOffer(sid string, sdp []byte) error {
	w.mu.Lock()
	s := w.sessions[sid]
	if s == nil {
		w.mu.Unlock()
		return errors.New("webaccel: unknown session")
	}
	if s.offer != nil {
		w.mu.Unlock()
		return errors.New("webaccel: offer already set")
	}
	s.offer = sdp
	deviceID, appID := s.deviceID, s.appID
	w.mu.Unlock()

	ds := w.srv.sessions.Get(deviceID)
	if ds == nil {
		return errors.New("webaccel: provider offline")
	}
	return ds.sess.Send(protocol.TypeWebSignal, &protocol.WebSignal{
		SessionID: sid, AppID: appID, Kind: "offer", SDP: string(sdp),
	})
}

// SubmitAnswer stores the provider device's SDP answer.
func (w *WebAccel) SubmitAnswer(sig *protocol.WebSignal) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.sessions[sig.SessionID]
	if s == nil {
		return
	}
	if sig.Kind == "answer" {
		s.answer = json.RawMessage(sig.SDP)
	} else if sig.Kind == "error" {
		s.answerErr = sig.Error
	}
	select {
	case <-s.answered:
	default:
		close(s.answered)
	}
}

// WaitAnswer blocks until the provider answered or the timeout hits.
func (w *WebAccel) WaitAnswer(sid string, timeout time.Duration) ([]byte, string, bool) {
	deadline := time.Now().Add(timeout)
	for {
		w.mu.Lock()
		s := w.sessions[sid]
		if s == nil {
			w.mu.Unlock()
			return nil, "unknown session", false
		}
		if s.answer != nil || s.answerErr != "" {
			ans, errMsg := s.answer, s.answerErr
			w.mu.Unlock()
			return ans, errMsg, true
		}
		w.mu.Unlock()
		if time.Now().After(deadline) {
			return nil, "timeout", false
		}
		select {
		case <-s.answered:
		case <-time.After(200 * time.Millisecond):
		}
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
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		parts := strings.Split(fwd, ",")
		host = strings.TrimSpace(parts[0])
	}
	return host
}
