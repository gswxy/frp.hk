package client

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/transport"
	"github.com/pion/webrtc/v4"
)

// webProvider is the device side of browser "smart direct" acceleration:
// it answers WebRTC offers relayed by the server and serves authorized
// HTTP requests for its OWN published website over an encrypted
// DataChannel. The browser sends a server-issued HMAC token; the provider
// verifies it locally, so the server never sees accelerated traffic.
//
// Security properties:
//   - Only GET/HEAD requests are served over the channel.
//   - Requests go exclusively to the local origin of the app that enabled
//     acceleration — the channel can never be used as a generic proxy,
//     SSRF ladder or internal-network scanner.
//   - Tokens are short-lived, bound to (session, app) and signed with the
//     server-distributed key.
//   - Per-channel concurrency and request counts are capped.
type webProvider struct {
	c    *Client
	log  *slog.Logger
	mu   sync.Mutex
	pcs  map[string]*webSessionConn // sessionID → live connection
	key  []byte                     // server web_p2p key (from config)

	// counters (cumulative per process; console reads deltas via reports)
	sessions   atomic.Int64
	failed     atomic.Int64
	bytesSent  atomic.Int64
	activeCh   atomic.Int64
	lastFall   atomic.Value // string
	running    atomic.Bool
}

type webSessionConn struct {
	id       string
	appID    string
	pc       *webrtc.PeerConnection
	dc       *webrtc.DataChannel
	inflight chan struct{} // semaphore
	reqCount atomic.Int64
	closed   atomic.Bool
}

func newWebProvider(c *Client) *webProvider {
	return &webProvider{c: c, log: c.log, pcs: map[string]*webSessionConn{}}
}

// SetKey installs the server-distributed token-signing key.
func (w *webProvider) SetKey(key []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.key = key
}

// Run reports stats periodically while the control session lives.
func (w *webProvider) Run(ctx context.Context) {
	w.running.Store(true)
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			w.closeAll()
			return
		case <-t.C:
			w.report()
		}
	}
}

func (w *webProvider) report() {
	apps := w.appsInUse()
	for _, app := range apps {
		rep := &protocol.WebStat{
			AppID:       app,
			Sessions:    w.sessions.Load(),
			Failed:      w.failed.Load(),
			Active:      int(w.activeCh.Load()),
			BytesDirect: w.bytesSent.Load(),
		}
		if f, ok := w.lastFall.Load().(string); ok {
			rep.LastFallback = f
		}
		if lp := w.c.link.Load(); lp != nil {
			if err := (*lp).Send(protocol.TypeWebStat, rep); err != nil {
				return
			}
		}
	}
}

func (w *webProvider) appsInUse() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, s := range w.pcs {
		if !seen[s.appID] {
			seen[s.appID] = true
			out = append(out, s.appID)
		}
	}
	return out
}

// stunURL derives this device's self-hosted STUN endpoint from the
// server address (same host, probe port).
func (w *webProvider) stunURL() string {
	host, _, err := splitHost(w.c.cfg.Server)
	if err != nil {
		return ""
	}
	port := w.c.probePort()
	if port <= 0 {
		return ""
	}
	return "stun:" + net_JoinHostPort(host, port)
}

// HandleSignal processes one browser offer relayed by the server.
func (w *webProvider) HandleSignal(ctx context.Context, sess transport.Link, sig *protocol.WebSignal) {
	if sig.Kind != "offer" {
		return
	}
	// The accelerated app must exist here, be an HTTP app and have smart
	// direct enabled in the live configuration.
	w.c.mu.Lock()
	rt := w.c.active[sig.AppID]
	w.c.mu.Unlock()
	if rt == nil || rt.spec.Kind != "http" || !rt.spec.P2PEnabled {
		w.answer(sess, sig.SessionID, sig.AppID, "", "smart direct not enabled for this app")
		w.failed.Add(1)
		w.lastFall.Store("provider disabled")
		return
	}

	stun := w.stunURL()
	cfg := webrtc.Configuration{ICEServers: []webrtc.ICEServer{}}
	if stun != "" {
		cfg.ICEServers = append(cfg.ICEServers, webrtc.ICEServer{URLs: []string{stun}})
	}
	pc, err := webrtc.NewPeerConnection(cfg)
	if err != nil {
		w.answer(sess, sig.SessionID, sig.AppID, "", "create peer connection: "+err.Error())
		w.failed.Add(1)
		w.lastFall.Store("provider error")
		return
	}

	conn := &webSessionConn{id: sig.SessionID, appID: sig.AppID, pc: pc, inflight: make(chan struct{}, 6)}
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		conn.dc = dc
		w.activeCh.Add(1)
		w.sessions.Add(1)
		dc.OnMessage(func(m webrtc.DataChannelMessage) {
			if m.IsString {
				return // control plane is binary
			}
			conn.handleFrame(w, dc, m.Data)
		})
		dc.OnClose(func() {
			w.activeCh.Add(-1)
			w.dropConn(conn)
		})
	})
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		if s == webrtc.PeerConnectionStateFailed || s == webrtc.PeerConnectionStateClosed || s == webrtc.PeerConnectionStateDisconnected {
			w.activeCh.Add(-1)
			w.dropConn(conn)
		}
	})

	var offer webrtc.SessionDescription
	if err := json.Unmarshal([]byte(sig.SDP), &offer); err != nil {
		_ = pc.Close()
		w.answer(sess, sig.SessionID, sig.AppID, "", "bad offer")
		return
	}
	if err := pc.SetRemoteDescription(offer); err != nil {
		_ = pc.Close()
		w.answer(sess, sig.SessionID, sig.AppID, "", "set remote: "+err.Error())
		w.failed.Add(1)
		w.lastFall.Store("negotiation failed")
		return
	}
	ans, err := pc.CreateAnswer(nil)
	if err != nil {
		_ = pc.Close()
		w.answer(sess, sig.SessionID, sig.AppID, "", "create answer: "+err.Error())
		return
	}
	gather := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(ans); err != nil {
		_ = pc.Close()
		w.answer(sess, sig.SessionID, sig.AppID, "", "set local: "+err.Error())
		return
	}
	select {
	case <-gather:
	case <-time.After(5 * time.Second):
		// Answer with whatever candidates exist; the browser falls back to
		// the relayed HTTP path if ICE never completes.
	}

	w.mu.Lock()
	if len(w.pcs) > 128 {
		w.mu.Unlock()
		_ = pc.Close()
		w.answer(sess, sig.SessionID, sig.AppID, "", "too many sessions")
		return
	}
	w.pcs[sig.SessionID] = conn
	w.mu.Unlock()

	if ld := pc.LocalDescription(); ld != nil {
		raw, _ := json.Marshal(ld)
		w.answer(sess, sig.SessionID, sig.AppID, string(raw), "")
		w.log.Info("web direct session answered", "session", sig.SessionID, "app", sig.AppID)
	}
}

func (w *webProvider) answer(sess transport.Link, sessionID, appID, sdp, errMsg string) {
	kind := "answer"
	if errMsg != "" {
		kind = "error"
	}
	if err := sess.Send(protocol.TypeWebSignal, &protocol.WebSignal{
		SessionID: sessionID, AppID: appID, Kind: kind, SDP: sdp, Error: errMsg,
	}); err != nil {
		w.log.Debug("web answer send failed", "err", err)
	}
}

func (w *webProvider) dropConn(conn *webSessionConn) {
	conn.closed.Store(true)
	w.mu.Lock()
	if w.pcs[conn.id] == conn {
		delete(w.pcs, conn.id)
	}
	w.mu.Unlock()
	_ = conn.pc.Close()
}

func (w *webProvider) closeAll() {
	w.running.Store(false)
	w.mu.Lock()
	conns := make([]*webSessionConn, 0, len(w.pcs))
	for _, c := range w.pcs {
		conns = append(conns, c)
	}
	w.pcs = map[string]*webSessionConn{}
	w.mu.Unlock()
	for _, c := range conns {
		_ = c.pc.Close()
	}
}

// ---- DataChannel protocol ---------------------------------------------------
//
// Binary frames: [type(1)][len(4)][payload].
//
//	types: 1 request header (JSON)   browser → provider
//	       2 cancel request          browser → provider
//	       3 response header (JSON)  provider → browser
//	       4 body chunk              provider → browser
//	       5 response end (trailer)  provider → browser
//	       6 error                   provider → browser

const (
	frameRequest  = 1
	frameCancel   = 2
	frameResponse = 3
	frameChunk    = 4
	frameEnd      = 5
	frameError    = 6
)

type channelRequest struct {
	ID     string            `json:"id"`
	Token  string            `json:"token"`
	Method string            `json:"method"`
	Path   string            `json:"path"`
	Range  string            `json:"range,omitempty"`
}

type channelResponse struct {
	ID          string      `json:"id"`
	Status      int         `json:"status"`
	Headers     http.Header `json:"headers"`
	ContentType string      `json:"content_type,omitempty"`
	Length      int64       `json:"length,omitempty"`
}

type channelTrailer struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256,omitempty"`
	Sent   int64  `json:"sent"`
}

func writeFrame(dc *webrtc.DataChannel, t byte, payload []byte) error {
	hdr := make([]byte, 5)
	hdr[0] = t
	binary.BigEndian.PutUint32(hdr[1:5], uint32(len(payload)))
	if err := dc.Send(hdr); err != nil {
		return err
	}
	if len(payload) == 0 {
		return nil
	}
	// Chunk large payloads: DataChannel messages above ~256KB risk SCTP
	// fragmentation issues; 64KB keeps behavior predictable.
	const maxMsg = 64 * 1024
	for len(payload) > 0 {
		n := len(payload)
		if n > maxMsg {
			n = maxMsg
		}
		if err := dc.Send(payload[:n]); err != nil {
			return err
		}
		payload = payload[n:]
	}
	return nil
}

// handleFrame routes one protocol frame from the browser.
func (s *webSessionConn) handleFrame(w *webProvider, dc *webrtc.DataChannel, data []byte) {
	if len(data) < 5 || s.closed.Load() {
		return
	}
	typ := data[0]
	n := binary.BigEndian.Uint32(data[1:5])
	if int(n) > len(data)-5 {
		return
	}
	payload := data[5 : 5+n]
	switch typ {
	case frameRequest:
		var req channelRequest
		if err := json.Unmarshal(payload, &req); err != nil {
			_ = writeFrame(dc, frameError, []byte(`{"error":"bad request frame"}`))
			return
		}
		select {
		case s.inflight <- struct{}{}:
		default:
			_ = writeFrame(dc, frameError, []byte(`{"error":"busy","id":"`+req.ID+`"}`))
			return
		}
		go func() {
			defer func() { <-s.inflight }()
			s.serveRequest(w, dc, &req)
		}()
	case frameCancel:
		// Cancellation is best-effort v1: in-flight fetches finish fast
		// because bodies stream in bounded chunks.
	default:
	}
}

// verifyToken checks the server-issued HMAC token locally.
func (w *webProvider) verifyToken(token, sid, appID string) bool {
	w.mu.Lock()
	key := w.key
	w.mu.Unlock()
	if len(key) == 0 {
		return false
	}
	if len(token) < 2 || token[0] != 't' {
		return false
	}
	raw, err := base64URLDecode(token[1:])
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

// serveRequest performs one authorized local fetch and streams it back.
func (s *webSessionConn) serveRequest(w *webProvider, dc *webrtc.DataChannel, req *channelRequest) {
	if !w.verifyToken(req.Token, s.id, s.appID) {
		_ = writeFrame(dc, frameError, []byte(`{"id":"`+esc(req.ID)+`","error":"unauthorized"}`))
		return
	}
	if req.Method != "GET" && req.Method != "HEAD" {
		_ = writeFrame(dc, frameError, []byte(`{"id":"`+esc(req.ID)+`","error":"method not allowed"}`))
		return
	}
	if s.reqCount.Add(1) > 4096 {
		_ = writeFrame(dc, frameError, []byte(`{"id":"`+esc(req.ID)+`","error":"quota"}`))
		return
	}

	w.c.mu.Lock()
	rt := w.c.active[s.appID]
	w.c.mu.Unlock()
	if rt == nil {
		_ = writeFrame(dc, frameError, []byte(`{"id":"`+esc(req.ID)+`","error":"app unavailable"}`))
		return
	}
	origin := strings.TrimSuffix(rt.spec.Local, "/")
	if !strings.Contains(origin, "://") {
		origin = "http://" + origin
	}
	target := origin + sanitizedPath(req.Path)

	httpReq, err := http.NewRequestWithContext(context.Background(), req.Method, target, nil)
	if err != nil {
		_ = writeFrame(dc, frameError, []byte(`{"id":"`+esc(req.ID)+`","error":"bad target"}`))
		return
	}
	if req.Range != "" {
		httpReq.Header.Set("Range", req.Range)
	}
	client := &http.Client{Timeout: 120 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse // redirects pass through verbatim
	}}
	resp, err := client.Do(httpReq)
	if err != nil {
		_ = writeFrame(dc, frameError, []byte(`{"id":"`+esc(req.ID)+`","error":"origin unreachable"}`))
		return
	}
	defer resp.Body.Close()

	// Strip hop-by-hop and security-sensitive headers before forwarding.
	safe := http.Header{}
	for k, v := range resp.Header {
		lk := strings.ToLower(k)
		switch lk {
		case "set-cookie", "www-authenticate", "proxy-authenticate", "server", "via", "alt-svc":
			continue
		}
		safe[k] = v
	}
	head := channelResponse{
		ID: req.ID, Status: resp.StatusCode, Headers: safe,
		ContentType: resp.Header.Get("Content-Type"), Length: resp.ContentLength,
	}
	hb, _ := json.Marshal(head)
	if err := writeFrame(dc, frameResponse, hb); err != nil {
		return
	}
	if req.Method == "HEAD" {
		_ = writeFrame(dc, frameEnd, mustJSON(&channelTrailer{ID: req.ID}))
		return
	}

	// Stream the body with backpressure: wait whenever the channel buffer
	// is saturated, and abort when the connection dies.
	hash := sha256.New()
	var sent int64
	buf := make([]byte, 64*1024)
	for {
		if s.closed.Load() || dc.ReadyState() != webrtc.DataChannelStateOpen {
			return
		}
		for dc.BufferedAmount() > 4*1024*1024 {
			time.Sleep(20 * time.Millisecond)
			if s.closed.Load() {
				return
			}
		}
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			hash.Write(buf[:n])
			sent += int64(n)
			if err := writeFrame(dc, frameChunk, buf[:n]); err != nil {
				return
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = writeFrame(dc, frameError, []byte(`{"id":"`+esc(req.ID)+`","error":"stream"}`))
			return
		}
	}
	w.bytesSent.Add(sent)
	_ = writeFrame(dc, frameEnd, mustJSON(&channelTrailer{
		ID: req.ID, SHA256: hex.EncodeToString(hash.Sum(nil)), Sent: sent,
	}))
}

// sanitizedPath blocks path traversal and absolute URL injection; the
// browser already sends origin-relative paths.
func sanitizedPath(p string) string {
	if p == "" || !strings.HasPrefix(p, "/") {
		return "/"
	}
	u, err := url.Parse(p)
	if err != nil || u.IsAbs() {
		return "/"
	}
	return u.RequestURI()
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func esc(s string) string {
	var b bytes.Buffer
	json.HTMLEscape(&b, []byte(s))
	return b.String()
}

func splitHost(hostport string) (string, string, error) {
	if i := strings.LastIndex(hostport, ":"); i > 0 {
		if !strings.Contains(hostport[i+1:], "]") {
			return hostport[:i], hostport[i+1:], nil
		}
	}
	return hostport, "", nil
}

func net_JoinHostPort(host string, port int) string {
	if strings.Contains(host, ":") {
		return fmt.Sprintf("[%s]:%d", host, port)
	}
	return fmt.Sprintf("%s:%d", host, port)
}

func base64URLDecode(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}
