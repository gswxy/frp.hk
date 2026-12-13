package client

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gswxy/frp.hk/internal/mesh"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/punch"
	"github.com/gswxy/frp.hk/internal/transport"
	"github.com/quic-go/quic-go"
)

// peerManager owns every direct device-to-device path: negotiation with
// the server, UDP hole punching, QUIC links, relay fallback and health
// reporting. One manager serves both consumers (private access and the
// mesh), sharing the authorization and transport machinery.
type peerManager struct {
	c       *Client
	mu      sync.Mutex
	links   map[string]*peerLink   // peerID → link
	want    map[string]string      // peerID → purpose being established
	allow   map[string]*allowEntry // grantID → provider-side allowlist entry
	punchMu sync.Mutex             // one punch at a time (shared socket)
	// meshSink receives established links for the mesh engine.
	meshSink func(peerID string, conn mesh.PeerConn)
	stopped  atomic.Bool
}

// allowEntry authorizes inbound direct streams from one peer.
type allowEntry struct {
	peerID  string
	appID   string
	purpose string
	expires time.Time
}

// peerLink is one live or pending path to a peer.
type peerLink struct {
	peerID  string
	purpose string
	mode    string // "direct" | "relay"
	conn    *quic.Conn
	relay   net.Conn // mesh relay stream (nil in direct mode)
	relayID string

	rttMs      atomic.Int64
	bytesIn    atomic.Int64
	bytesOut   atomic.Int64
	state      atomic.Value // string: "up" | "down" | "fallback"
	failReason atomic.Value // string

	cancel context.CancelFunc
}

func (l *peerLink) Path() string {
	if l.mode == "direct" {
		return "direct"
	}
	return "relay"
}

func (l *peerLink) Healthy() bool {
	if s, ok := l.state.Load().(string); ok {
		return s == "up" || s == "fallback"
	}
	return false
}

func newPeerManager(c *Client) *peerManager {
	return &peerManager{
		c:     c,
		links: map[string]*peerLink{},
		want:  map[string]string{},
		allow: map[string]*allowEntry{},
	}
}

// SetMeshSink routes established mesh links into the mesh engine.
func (m *peerManager) SetMeshSink(fn func(peerID string, conn mesh.PeerConn)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.meshSink = fn
}

// Run starts periodic health reporting; exits with ctx.
func (m *peerManager) Run(ctx context.Context, sess transport.Link) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.reportStates(sess)
		}
	}
}

func (m *peerManager) reportStates(sess transport.Link) {
	rep := protocol.PathStateReport{}
	m.mu.Lock()
	for _, l := range m.links {
		st := protocol.PeerState{
			PeerID:   l.peerID,
			Purpose:  l.purpose,
			Path:     l.Path(),
			RTTms:    int(l.rttMs.Load()),
			BytesIn:  l.bytesIn.Load(),
			BytesOut: l.bytesOut.Load(),
		}
		if s, ok := l.state.Load().(string); ok {
			st.State = s
		}
		if r, ok := l.failReason.Load().(string); ok {
			st.Reason = r
		}
		rep.Peers = append(rep.Peers, st)
	}
	m.mu.Unlock()
	if len(rep.Peers) > 0 {
		if err := sess.Send(protocol.TypePeerState, &rep); err != nil {
			m.c.log.Debug("peer state report failed", "err", err)
		}
	}
}

// Reset re-arms the manager for a fresh control session: links and
// negotiations from the previous session are gone, so grants arriving on
// the new session must be honored again.
func (m *peerManager) Reset() {
	m.stopped.Store(false)
}

// Shutdown tears all links down (control session lost).
func (m *peerManager) Shutdown() {
	m.stopped.Store(true)
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, l := range m.links {
		l.teardown()
		delete(m.links, id)
	}
	m.allow = map[string]*allowEntry{}
	m.want = map[string]string{}
}

func (l *peerLink) teardown() {
	if l.cancel != nil {
		l.cancel()
	}
	if l.conn != nil {
		_ = l.conn.CloseWithError(0, "shutdown")
	}
	if l.relay != nil {
		_ = l.relay.Close()
	}
	l.state.Store("down")
}

// RequestLink ensures a path to the peer exists (negotiating with the
// server when needed). It returns the live link or nil when none is up
// yet; callers fall back to the relayed path.
func (m *peerManager) RequestLink(ctx context.Context, peerID, purpose, appID string) *peerLink {
	m.mu.Lock()
	if l := m.links[peerID]; l != nil && l.Healthy() {
		m.mu.Unlock()
		return l
	}
	if m.want[peerID] == purpose {
		m.mu.Unlock() // negotiation already in flight
		return nil
	}
	m.want[peerID] = purpose
	m.mu.Unlock()

	sess := m.c.link.Load()
	if sess == nil {
		m.forgetWant(peerID)
		return nil
	}
	err := (*sess).Send(protocol.TypePeerNegotiate, &protocol.PeerNegotiate{
		PeerID: peerID, Purpose: purpose, AppID: appID,
	})
	if err != nil {
		m.forgetWant(peerID)
		return nil
	}
	return nil
}

func (m *peerManager) forgetWant(peerID string) {
	m.mu.Lock()
	delete(m.want, peerID)
	m.mu.Unlock()
}

// HandleGrant processes a server grant: punch, relay or denial.
func (m *peerManager) HandleGrant(ctx context.Context, sess transport.Link, g *protocol.PeerGrant) {
	if g == nil {
		return
	}
	// A healthy mesh link already serves this peer: ignore redundant
	// grants ( renegotiations, the peer's self-heal) instead of re-running
	// the punch dance — a fresh punch reuses the shared UDP socket and
	// would kill a live direct QUIC link, dropping both sides back to
	// relay mid-traffic.
	if g.Purpose == "mesh" {
		m.mu.Lock()
		l := m.links[g.PeerID]
		healthy := l != nil && l.purpose == "mesh" && l.Healthy()
		m.mu.Unlock()
		if healthy {
			m.forgetWant(g.PeerID)
			return
		}
	}
	// Provider-side allowlist for inbound direct streams.
	if g.Purpose == "stcp" && g.AppID != "" {
		m.mu.Lock()
		m.allow[g.GrantID] = &allowEntry{
			peerID: g.PeerID, appID: g.AppID,
			purpose: g.Purpose, expires: time.Unix(g.ExpiresAt, 0),
		}
		m.mu.Unlock()
	}

	switch g.Mode {
	case "deny":
		m.c.log.Info("peer direct denied", "peer", g.PeerID, "reason", g.Reason)
		m.forgetWant(g.PeerID)
		return
	case "relay":
		m.startRelay(ctx, sess, g)
		return
	default:
		m.startDirect(ctx, g)
	}
}

// startDirect punches and upgrades to QUIC.
func (m *peerManager) startDirect(ctx context.Context, g *protocol.PeerGrant) {
	if m.stopped.Load() {
		return
	}
	peerKey := ed25519.PublicKey(g.PeerPubKey)
	if len(peerKey) != 32 {
		m.c.log.Warn("grant without peer key", "peer", g.PeerID)
		m.forgetWant(g.PeerID)
		return
	}
	m.punchMu.Lock()
	sock, err := m.c.path.socket()
	if err != nil {
		m.punchMu.Unlock()
		m.failWant(g, "socket: "+err.Error())
		return
	}
	// The punch socket IS the probe socket: same mapping, so the peer
	// aims at the port the server observed for us.
	m.c.path.use.Lock()
	defer m.c.path.use.Unlock()

	targets := append([]string(nil), g.PeerCandidates...)
	targets = append(targets, g.MyObserved...)
	selfID := m.c.st.DeviceID
	lctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	res, err := punch.Exchange(lctx, sock, selfID, m.c.ident.Priv, punch.Params{
		GrantID:   g.GrantID,
		PeerID:    g.PeerID,
		PeerKey:   peerKey,
		Targets:   dedupe(targets),
		Initiator: punch.Initiator(selfID, g.PeerID),
	}, 10*time.Second)
	cancel()
	if err != nil {
		m.punchMu.Unlock()
		m.failWant(g, "punch: "+err.Error())
		// Fall back to relayed operation immediately.
		m.c.log.Info("direct punch failed; staying on relay", "peer", g.PeerID, "err", err)
		if sess := m.c.link.Load(); sess != nil && g.Purpose == "mesh" {
			m.startRelay(context.Background(), *sess, g)
		}
		return
	}
	// Success: the QUIC connection now owns the socket; make the path
	// agent create a fresh one for future probes/punches. The single
	// deferred use.Unlock still releases the probe mutex on return.
	m.c.path.adoptSocket()
	m.punchMu.Unlock()

	l := &peerLink{
		peerID:  g.PeerID,
		purpose: g.Purpose,
		mode:    "direct",
		conn:    res.Conn,
	}
	lctx2, cancel2 := context.WithCancel(ctx)
	l.cancel = cancel2
	l.state.Store("up")
	l.rttMs.Store(res.Elapsed.Milliseconds())
	m.mu.Lock()
	m.links[g.PeerID] = l
	delete(m.want, g.PeerID)
	sink := m.meshSink
	m.mu.Unlock()
	m.c.log.Info("direct link established", "peer", g.PeerID, "purpose", g.Purpose,
		"remote", fmt.Sprint(res.RemoteUDP), "rtt_ms", l.rttMs.Load())

	go m.drainDirect(lctx2, l)
	// Provider side: inbound QUIC streams from this peer (stcp direct).
	go m.acceptStreamsFrom(lctx2, l)
	if sink != nil && g.Purpose == "mesh" {
		sink(g.PeerID, &quicPeerConn{link: l})
	}
}

// drainDirect consumes datagrams (mesh packets and pings) from the link.
func (m *peerManager) drainDirect(ctx context.Context, l *peerLink) {
	for {
		data, err := l.conn.ReceiveDatagram(ctx)
		if err != nil {
			m.linkDown(l, "datagram read: "+err.Error())
			return
		}
		if len(data) == 0 {
			continue
		}
		switch data[0] {
		case 0x01: // ping
			l.bytesIn.Add(int64(len(data)))
			_ = l.conn.SendDatagram(append([]byte{0x02}, data[1:]...))
		case 0x02: // pong
			if len(data) >= 9 {
				sent := time.Unix(0, int64(le64(data[1:9])))
				l.rttMs.Store(time.Since(sent).Milliseconds())
			}
		default:
			l.bytesIn.Add(int64(len(data)))
			m.mu.Lock()
			sink := m.meshSink
			m.mu.Unlock()
			if sink == nil {
				continue
			}
			// Wrap: mesh sink expects a PeerConn per peer; deliver via the
			// manager's mesh bridge.
			if m.c.mesh != nil {
				m.c.mesh.Inject(l.peerID, data)
			}
		}
	}
}

func le64(b []byte) uint64 {
	var v uint64
	for i := 7; i >= 0; i-- {
		v = v<<8 | uint64(b[i])
	}
	return v
}

func be64(v uint64) []byte {
	b := make([]byte, 8)
	for i := 0; i < 8; i++ {
		b[7-i] = byte(v >> (8 * i))
	}
	return b
}

// startRelay opens the persistent relay stream (mesh purpose).
func (m *peerManager) startRelay(ctx context.Context, sess transport.Link, g *protocol.PeerGrant) {
	if g.Purpose != "mesh" || g.RelayID == "" {
		m.forgetWant(g.PeerID)
		return
	}
	stream, err := sess.OpenStream(&protocol.DataHeader{Peer: g.PeerID, RelayID: g.RelayID, Mesh: true})
	if err != nil {
		m.failWant(g, "relay stream: "+err.Error())
		return
	}
	l := &peerLink{
		peerID:  g.PeerID,
		purpose: g.Purpose,
		mode:    "relay",
		relay:   stream,
		relayID: g.RelayID,
	}
	lctx, cancel := context.WithCancel(ctx)
	l.cancel = cancel
	l.state.Store("fallback")
	m.mu.Lock()
	m.links[g.PeerID] = l
	delete(m.want, g.PeerID)
	sink := m.meshSink
	m.mu.Unlock()
	m.c.log.Info("peer relay stream attached", "peer", g.PeerID)
	go m.drainRelay(lctx, l)
	if sink != nil {
		sink(g.PeerID, &relayPeerConn{link: l})
	}
}

func (m *peerManager) drainRelay(ctx context.Context, l *peerLink) {
	for {
		pkt, err := punch.ReadRelayDatagram(l.relay)
		if err != nil {
			m.linkDown(l, "relay read: "+err.Error())
			return
		}
		if len(pkt) == 0 {
			continue
		}
		if pkt[0] == 0x01 {
			l.bytesIn.Add(int64(len(pkt)))
			_ = punch.WriteRelayDatagram(l.relay, append([]byte{0x02}, pkt[1:]...))
			continue
		}
		if pkt[0] == 0x02 {
			if len(pkt) >= 9 {
				sent := time.Unix(0, int64(le64(pkt[1:9])))
				l.rttMs.Store(time.Since(sent).Milliseconds())
			}
			continue
		}
		l.bytesIn.Add(int64(len(pkt)))
		if m.c.mesh != nil {
			m.c.mesh.Inject(l.peerID, pkt)
		}
	}
}

func (m *peerManager) linkDown(l *peerLink, reason string) {
	m.mu.Lock()
	if cur := m.links[l.peerID]; cur == l {
		delete(m.links, l.peerID)
	}
	m.mu.Unlock()
	l.teardown()
	l.failReason.Store(reason)
	m.c.log.Info("peer link down", "peer", l.peerID, "reason", reason)
	if m.c.mesh != nil {
		m.c.mesh.PeerLinkDown(l.peerID)
		// Mesh links self-heal: re-request instead of staying dark until
		// the next config push. RequestLink is a no-op while a healthy
		// link exists.
		if l.purpose == "mesh" && !m.stopped.Load() {
			go func() {
				time.Sleep(2 * time.Second)
				if m.c.mesh.Active() {
					m.RequestLink(context.Background(), l.peerID, "mesh", "")
				}
			}()
		}
	}
}

func (m *peerManager) failWant(g *protocol.PeerGrant, reason string) {
	m.forgetWant(g.PeerID)
	m.c.log.Warn("peer link failed", "peer", g.PeerID, "reason", reason)
}

// Ping measures RTT on every link (used by stats reporting).
func (m *peerManager) pingLoop(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.mu.Lock()
			links := make([]*peerLink, 0, len(m.links))
			for _, l := range m.links {
				links = append(links, l)
			}
			m.mu.Unlock()
			for _, l := range links {
				payload := append([]byte{0x01}, be64(uint64(time.Now().UnixNano()))...)
				if l.mode == "direct" && l.conn != nil {
					_ = l.conn.SendDatagram(payload)
				} else if l.relay != nil {
					_ = punch.WriteRelayDatagram(l.relay, payload)
				}
			}
		}
	}
}

// ---- outbound consumer APIs -------------------------------------------------

// qstreamConn adapts *quic.Stream to net.Conn. Close() fully closes both
// directions (Close alone only sends the FIN on the send side).
type qstreamConn struct {
	*quic.Stream
	l *peerLink
}

func (q qstreamConn) LocalAddr() net.Addr  { return q.l.conn.LocalAddr() }
func (q qstreamConn) RemoteAddr() net.Addr { return q.l.conn.RemoteAddr() }

// CloseWrite sends the QUIC FIN (stream Close semantics) without touching
// the receive direction, enabling half-close echo flows.
func (q qstreamConn) CloseWrite() error { return q.Stream.Close() }

// Close fully tears the stream down (FIN + stop reading).
func (q qstreamConn) Close() error {
	q.Stream.CancelRead(0)
	return q.Stream.Close()
}

// stcpDirectDial opens one stream to the provider over a direct link.
// The returned conn is already authenticated by the grant allowlist on
// the peer. ok=false means "no direct link; use the relayed path".
func (m *peerManager) stcpDirectDial(peerID, appID string) (net.Conn, bool) {
	m.mu.Lock()
	l := m.links[peerID]
	m.mu.Unlock()
	if l == nil || l.conn == nil || !l.Healthy() {
		return nil, false
	}
	qstream, err := l.conn.OpenStreamSync(context.Background())
	if err != nil {
		return nil, false
	}
	hdr, _ := json.Marshal(stcpStreamHeader{App: appID, Sender: m.c.st.DeviceID})
	if err := protocol.WriteFrame(qstream, protocol.TypeDataHeader, 0, hdr); err != nil {
		_ = qstream.Close()
		return nil, false
	}
	return qstreamConn{Stream: qstream, l: l}, true
}

// stcpStreamHeader authenticates an inbound direct stream.
type stcpStreamHeader struct {
	App    string `json:"app"`
	Sender string `json:"sender"`
}

// serveDirectStreams accepts inbound QUIC streams from peers (we are the
// provider for stcp apps).
func (m *peerManager) serveDirectStreams(ctx context.Context) {
	m.mu.Lock()
	links := make([]*peerLink, 0)
	for _, l := range m.links {
		if l.mode == "direct" {
			links = append(links, l)
		}
	}
	m.mu.Unlock()
	for _, l := range links {
		go m.acceptStreamsFrom(ctx, l)
	}
}

func (m *peerManager) acceptStreamsFrom(ctx context.Context, l *peerLink) {
	for {
		stream, err := l.conn.AcceptStream(ctx)
		if err != nil {
			return
		}
		go m.handleInboundStream(l, stream)
	}
}

// handleInboundStream validates one peer stream against the allowlist and
// bridges it to the local application.
func (m *peerManager) handleInboundStream(l *peerLink, qstream *quic.Stream) {
	f, err := protocol.ReadFrame(qstream)
	if err != nil || f.Type != protocol.TypeDataHeader {
		_ = qstream.Close()
		return
	}
	var h stcpStreamHeader
	if err := json.Unmarshal(f.Body, &h); err != nil {
		_ = qstream.Close()
		return
	}
	if !m.authorizeInbound(l.peerID, h.App) {
		m.c.log.Warn("inbound direct stream denied", "peer", l.peerID, "app", h.App)
		_ = qstream.Close()
		return
	}
	m.c.serveSTCPDirect(h.App, qstreamConn{Stream: qstream, l: l})
}

// authorizeInbound checks the provider-side allowlist.
func (m *peerManager) authorizeInbound(peerID, appID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for _, a := range m.allow {
		if a.peerID == peerID && a.appID == appID && now.Before(a.expires) {
			return true
		}
	}
	return false
}

// ---- mesh PeerConn implementations ------------------------------------------

// quicPeerConn carries mesh packets over a direct QUIC link.
type quicPeerConn struct{ link *peerLink }

func (c *quicPeerConn) SendPacket(packet []byte) error {
	c.link.bytesOut.Add(int64(len(packet)))
	return c.link.conn.SendDatagram(packet)
}
func (c *quicPeerConn) Healthy() bool { return c.link.Healthy() }
func (c *quicPeerConn) Path() string  { return "direct" }
func (c *quicPeerConn) Close() error  { return c.link.conn.CloseWithError(0, "mesh close") }

// relayPeerConn carries mesh packets over the server relay stream.
type relayPeerConn struct{ link *peerLink }

func (c *relayPeerConn) SendPacket(packet []byte) error {
	c.link.bytesOut.Add(int64(len(packet)))
	return punch.WriteRelayDatagram(c.link.relay, packet)
}
func (c *relayPeerConn) Healthy() bool { return c.link.Healthy() }
func (c *relayPeerConn) Path() string  { return "relay" }
func (c *relayPeerConn) Close() error  { return c.link.relay.Close() }

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

var errNoDirect = errors.New("no direct link")

// ensure interfaces satisfy expectations at compile time
var (
	_ mesh.PeerConn = (*quicPeerConn)(nil)
	_ mesh.PeerConn = (*relayPeerConn)(nil)
	_ io.Closer     = (*relayPeerConn)(nil)
)
