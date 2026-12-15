//go:build !android && !ios && !frphk_mobile

// Only service-publishing devices may act as browser WebRTC providers.
package client

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gswxy/frp.hk/internal/limiter"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/transport"
	"github.com/pion/webrtc/v4"
)

// The provider receives only a token digest over its authenticated control
// link. Possession of a digest does not authorize another browser session.
type webProvider struct {
	c     *Client
	slots chan struct{}
	mu    sync.Mutex
	stats map[string]*protocol.WebStat
}

type webSessionConn struct {
	ctx      context.Context
	cancel   context.CancelFunc
	app      *appRuntime
	proof    []byte
	host     string
	dc       *webrtc.DataChannel
	sendMu   sync.Mutex
	mu       sync.Mutex
	requests map[string]context.CancelFunc
	started  int
}

func newWebProvider(c *Client) *webProvider {
	return &webProvider{c: c, slots: make(chan struct{}, 128), stats: make(map[string]*protocol.WebStat)}
}

func (w *webProvider) record(id string, update func(*protocol.WebStat)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stats[id] == nil {
		w.stats[id] = &protocol.WebStat{AppID: id}
	}
	update(w.stats[id])
}

func (w *webProvider) Run(ctx context.Context, sess transport.Link) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.c.mu.Lock()
			w.mu.Lock()
			reports := make([]protocol.WebStat, 0, len(w.stats))
			for id, rep := range w.stats {
				if rt := w.c.active[id]; rt == nil || !rt.spec.P2PEnabled {
					delete(w.stats, id)
					continue
				}
				reports = append(reports, *rep)
			}
			w.mu.Unlock()
			w.c.mu.Unlock()
			for _, rep := range reports {
				if err := sess.Send(protocol.TypeWebStat, &rep); err != nil {
					return
				}
			}
		}
	}
}

// Reserve capacity before starting ICE or spawning an offer goroutine.
func (w *webProvider) HandleSignal(ctx context.Context, sess transport.Link, sig *protocol.WebSignal) {
	if sig.Kind != "offer" {
		return
	}
	w.c.mu.Lock()
	rt := w.c.active[sig.AppID]
	w.c.mu.Unlock()
	if rt == nil || rt.spec.Kind != "http" || !rt.spec.P2PEnabled || len(sig.TokenHash) != sha256.Size || sig.ExpiresAt <= time.Now().Unix() {
		w.answer(sess, sig, "", "app unavailable")
		return
	}
	select {
	case w.slots <- struct{}{}:
	default:
		w.answer(sess, sig, "", "busy")
		return
	}
	go func() {
		defer func() { <-w.slots }()
		if err := w.connect(ctx, sess, sig, rt); err != nil && ctx.Err() == nil {
			w.record(sig.AppID, func(st *protocol.WebStat) { st.Failed++; st.LastFallback = err.Error() })
			w.answer(sess, sig, "", err.Error())
		}
	}()
}

func (w *webProvider) answer(sess transport.Link, sig *protocol.WebSignal, sdp, reason string) {
	kind := "answer"
	if reason != "" {
		kind = "error"
	}
	if err := sess.Send(protocol.TypeWebSignal, &protocol.WebSignal{
		Kind: kind, AppID: sig.AppID, SessionID: sig.SessionID, SDP: sdp, Error: reason,
	}); err != nil {
		w.c.log.Debug("send browser answer", "err", err)
	}
}

func (w *webProvider) connect(parent context.Context, sess transport.Link, sig *protocol.WebSignal, rt *appRuntime) error {
	var offer webrtc.SessionDescription
	if json.Unmarshal([]byte(sig.SDP), &offer) != nil || offer.Type != webrtc.SDPTypeOffer {
		return errors.New("invalid offer")
	}
	ctx, cancel := context.WithDeadline(parent, minTime(time.Unix(sig.ExpiresAt, 0), time.Now().Add(90*time.Second)))
	defer cancel()
	cfg := webrtc.Configuration{}
	if host, _, err := net.SplitHostPort(w.c.cfg.Server); err == nil && w.c.probePort() > 0 {
		cfg.ICEServers = []webrtc.ICEServer{{URLs: []string{"stun:" + net.JoinHostPort(host, strconv.Itoa(w.c.probePort()))}}}
	}
	pc, err := webrtc.NewPeerConnection(cfg)
	if err != nil {
		return errors.New("cannot initialize WebRTC")
	}
	defer pc.Close()
	opened := make(chan *webrtc.DataChannel, 1)
	var claimed atomic.Bool
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() != "frphk" || !claimed.CompareAndSwap(false, true) {
			_ = dc.Close()
			return
		}
		s := &webSessionConn{ctx: ctx, cancel: cancel, app: rt, host: sig.Host, proof: sig.TokenHash, dc: dc, requests: make(map[string]context.CancelFunc)}
		dc.OnClose(cancel)
		dc.OnMessage(func(m webrtc.DataChannelMessage) {
			if !m.IsString {
				s.handleFrame(w, m.Data)
			}
		})
		dc.OnOpen(func() {
			select {
			case opened <- dc:
			case <-ctx.Done():
			}
		})
	})
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		switch state {
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed, webrtc.PeerConnectionStateDisconnected:
			cancel()
		}
	})
	if pc.SetRemoteDescription(offer) != nil {
		return errors.New("invalid browser description")
	}
	desc, err := pc.CreateAnswer(nil)
	if err != nil {
		return errors.New("cannot create answer")
	}
	gather := webrtc.GatheringCompletePromise(pc)
	if pc.SetLocalDescription(desc) != nil {
		return errors.New("cannot set answer")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-gather:
	case <-time.After(5 * time.Second):
	}
	raw, err := json.Marshal(pc.LocalDescription())
	if err != nil {
		return errors.New("cannot encode answer")
	}
	w.answer(sess, sig, string(raw), "")
	select {
	case <-opened:
		w.record(sig.AppID, func(st *protocol.WebStat) { st.Sessions++; st.Active++ })
		defer w.record(sig.AppID, func(st *protocol.WebStat) { st.Active-- })
	case <-ctx.Done():
		return errors.New("negotiation closed")
	case <-time.After(15 * time.Second):
		return errors.New("ICE timeout")
	}
	<-ctx.Done()
	return nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// Every ordered DataChannel message is a complete frame. Control payloads
// are JSON. A chunk begins with a one-byte ID length and the request ID,
// so interleaved concurrent downloads can be demultiplexed without copying
// file contents through a JSON encoder.
const (
	frameRequest  = 1
	frameCancel   = 2
	frameResponse = 3
	frameChunk    = 4
	frameEnd      = 5
	frameError    = 6
	maxAssetBytes = 32 << 20
)

type channelRequest struct {
	ID     string `json:"id"`
	Token  string `json:"token"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Range  string `json:"range,omitempty"`
}

func (s *webSessionConn) send(kind byte, payload []byte) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if len(payload) > 60<<10 {
		return errors.New("frame too large")
	}
	for s.dc.BufferedAmount() > 1<<20 {
		select {
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	buf := make([]byte, 5+len(payload))
	buf[0] = kind
	binary.BigEndian.PutUint32(buf[1:5], uint32(len(payload)))
	copy(buf[5:], payload)
	if err := s.dc.Send(buf); err != nil {
		s.cancel()
		return err
	}
	return nil
}
func (s *webSessionConn) sendJSON(kind byte, msg any) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return s.send(kind, data)
}
func (s *webSessionConn) fail(id, why string) {
	if err := s.sendJSON(frameError, map[string]string{"id": id, "error": why}); err != nil {
		s.cancel()
	}
}

var requestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
var byteRange = regexp.MustCompile(`^bytes=([0-9]{1,19}-[0-9]{0,19}|-[0-9]{1,19})$`)
var staticAsset = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp|avif|bmp|ico|mp4|webm|mkv|mov|m4v|mp3|ogg|flac|wav|opus|woff2?|ttf|otf|eot|zip|tar|gz|bz2|xz|7z|rar|iso|pdf|apk|dmg|exe|msi|bin)$`)
var protectedPath = regexp.MustCompile(`(?i)/([.]|admin/|wp-admin/|wp-login[.]|login/|logout/|signin/|signup/|auth/|api/|graphql/|pay/|payment/|checkout/|account/|private/|ws/)`)

// Only public assets are eligible. Reject absolute/network-path references,
// ambiguous escaping, query credentials and traversal before contacting the app.
func validAssetPath(raw string) bool {
	if len(raw) > 4096 || !strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "?#") {
		return false
	}
	u, err := url.ParseRequestURI(raw)
	if err != nil || u.IsAbs() || u.Host != "" || u.User != nil {
		return false
	}
	p := u.Path
	return path.Clean(p) == p && !strings.ContainsAny(p, "\\%?#;\x00\r\n") && !protectedPath.MatchString(p) && staticAsset.MatchString(p)
}

func (s *webSessionConn) handleFrame(w *webProvider, data []byte) {
	if len(data) < 5 || len(data) > 8192 || int(binary.BigEndian.Uint32(data[1:5])) != len(data)-5 || s.ctx.Err() != nil {
		return
	}
	var req channelRequest
	if json.Unmarshal(data[5:], &req) != nil || !requestID.MatchString(req.ID) {
		return
	}
	s.mu.Lock()
	if data[0] == frameCancel {
		if cancel := s.requests[req.ID]; cancel != nil {
			cancel()
		}
		s.mu.Unlock()
		return
	}
	if data[0] != frameRequest || s.requests[req.ID] != nil {
		s.mu.Unlock()
		return
	}
	s.started++
	if s.started > 4096 || len(s.requests) >= 6 {
		s.mu.Unlock()
		s.fail(req.ID, "quota")
		return
	}
	hash := sha256.Sum256([]byte(req.Token))
	if !hmac.Equal(s.proof, hash[:]) {
		s.mu.Unlock()
		s.fail(req.ID, "unauthorized")
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, 60*time.Second)
	s.requests[req.ID] = cancel
	s.mu.Unlock()
	go func() {
		defer func() { cancel(); s.mu.Lock(); delete(s.requests, req.ID); s.mu.Unlock() }()
		if err := s.serveRequest(ctx, w, &req); err != nil && ctx.Err() == nil {
			s.fail(req.ID, err.Error())
		}
	}()
}

var assetHTTP = &http.Client{
	Timeout:       60 * time.Second,
	Transport:     &http.Transport{Proxy: nil, DisableCompression: true, MaxResponseHeaderBytes: 32 << 10, MaxIdleConns: 32, IdleConnTimeout: 30 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (s *webSessionConn) serveRequest(ctx context.Context, w *webProvider, req *channelRequest) error {
	if req.Method != "GET" || !validAssetPath(req.Path) || (req.Range != "" && !byteRange.MatchString(req.Range)) {
		return errors.New("use HTTP")
	}
	w.c.mu.Lock()
	active := w.c.active[s.app.spec.ID] == s.app
	w.c.mu.Unlock()
	if !active {
		return errors.New("app changed")
	}
	origin := strings.TrimSuffix(s.app.spec.Local, "/")
	if !strings.Contains(origin, "://") {
		origin = "http://" + origin
	}
	r, err := http.NewRequestWithContext(ctx, "GET", origin+req.Path, nil)
	if err != nil {
		return errors.New("invalid origin")
	}
	r.Host = s.host
	if req.Range != "" {
		r.Header.Set("Range", req.Range)
	}
	resp, err := assetHTTP.Do(r)
	if err != nil {
		return errors.New("origin unavailable")
	}
	defer resp.Body.Close()
	cache := strings.ToLower(resp.Header.Get("Cache-Control"))
	if resp.StatusCode != 200 && resp.StatusCode != 206 || resp.ContentLength > maxAssetBytes || resp.Header.Get("Content-Encoding") != "" || resp.Header.Get("Set-Cookie") != "" || strings.Contains(cache, "private") || strings.Contains(cache, "no-store") || strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
		return errors.New("use HTTP")
	}
	headers := map[string]string{}
	for _, h := range []string{"Content-Type", "Content-Range", "Content-Disposition", "Accept-Ranges", "Last-Modified", "ETag", "Cache-Control", "Cross-Origin-Resource-Policy", "X-Content-Type-Options"} {
		if v := resp.Header.Get(h); v != "" {
			headers[h] = v
		}
	}
	if err := s.sendJSON(frameResponse, map[string]any{"id": req.ID, "status": resp.StatusCode, "headers": headers, "length": resp.ContentLength}); err != nil {
		return errors.New("header")
	}
	reader := limiter.New(s.app.spec.MaxMbps).Reader(resp.Body)
	digest := sha256.New()
	sent := 0
	prefix := 1 + len(req.ID)
	buf := make([]byte, 32<<10)
	buf[0] = byte(len(req.ID))
	copy(buf[1:], req.ID)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, err := reader.Read(buf[prefix:])
		if n > 0 {
			sent += n
			if sent > maxAssetBytes {
				return errors.New("use HTTP")
			}
			digest.Write(buf[prefix : prefix+n])
			if s.send(frameChunk, buf[:prefix+n]) != nil {
				return errors.New("channel closed")
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return errors.New("stream failed")
		}
	}
	if err := s.sendJSON(frameEnd, map[string]any{"id": req.ID, "sha256": hex.EncodeToString(digest.Sum(nil)), "sent": sent}); err != nil {
		return fmt.Errorf("send trailer: %w", err)
	}
	w.record(s.app.spec.ID, func(st *protocol.WebStat) { st.BytesDirect += int64(sent) })
	return nil
}
