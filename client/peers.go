package client

import (
	"context"
	"crypto/ed25519"
	"encoding/binary"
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

// A private-access grant and a mesh grant authorize different flows.
// They must never overwrite or reuse each other's transports.
type linkKey struct{ peerID, purpose, appID string }

// peerManager owns every direct device-to-device path: negotiation with
// the server, UDP hole punching, QUIC links, relay fallback and health
// reporting. One manager serves both consumers (private access and the
// mesh), sharing the authorization and transport machinery.
type peerManager struct {
	c     *Client
	mu    sync.Mutex
	links map[linkKey]*peerLink
	want  map[linkKey]bool // negotiations in flight
	// meshSink receives established links for the mesh engine.
	meshSink func(peerID string, conn mesh.PeerConn)
	stopped  atomic.Bool
}

// peerLink is one live or pending path to a peer.
type peerLink struct {
	linkKey
	expires time.Time // STCP grant lifetime for opening new streams
	mode    string    // "direct" | "relay"
	conn    *quic.Conn
	relay   net.Conn // mesh relay stream (nil in direct mode)
	relayID string
	relayMu sync.Mutex // serializes data and keepalives through flow-control stalls

	rttMs      atomic.Int64
	bytesIn    atomic.Int64
	bytesOut   atomic.Int64
	state      atomic.Value // string: "up" | "down" | "fallback"
	failReason atomic.Value // string

	closeOnce sync.Once
	cancel    context.CancelFunc
}

func (l *peerLink) Path() string {
	if l.mode == "direct" {
		return "direct"
	}
	return "relay"
}

func (l *peerLink) Healthy() bool {
	if l.purpose == "stcp" && !time.Now().Before(l.expires) {
		return false
	}
	if s, ok := l.state.Load().(string); ok {
		return s == "up" || s == "fallback"
	}
	return false
}

func newPeerManager(c *Client) *peerManager {
	return &peerManager{
		c:     c,
		links: map[linkKey]*peerLink{},
		want:  map[linkKey]bool{},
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
	links := m.links
	m.links = map[linkKey]*peerLink{}
	m.want = map[linkKey]bool{}
	m.mu.Unlock()
	for _, l := range links {
		l.teardown()
	}
}

func (l *peerLink) teardown() {
	l.closeOnce.Do(func() {
		l.state.Store("down")
		if l.cancel != nil {
			l.cancel()
		}
		if l.conn != nil {
			_ = l.conn.CloseWithError(0, "shutdown")
		}
		if l.relay != nil {
			_ = l.relay.Close()
		}
	})
}

// RequestLink ensures a path to the peer exists (negotiating with the
// server when needed). It returns the live link or nil when none is up
// yet; callers fall back to the relayed path.
func (m *peerManager) RequestLink(ctx context.Context, peerID, purpose, appID string) *peerLink {
	if ctx.Err() != nil {
		return nil
	}
	key := linkKey{peerID, purpose, appID}
	m.mu.Lock()
	if l := m.links[key]; l != nil && l.Healthy() {
		m.mu.Unlock()
		return l
	}
	if m.want[key] {
		m.mu.Unlock() // negotiation already in flight
		return nil
	}
	m.want[key] = true
	m.mu.Unlock()

	sess := m.c.link.Load()
	if sess == nil {
		m.forgetWant(key)
		return nil
	}
	err := (*sess).Send(protocol.TypePeerNegotiate, &protocol.PeerNegotiate{
		PeerID: peerID, Purpose: purpose, AppID: appID,
	})
	if err != nil {
		m.forgetWant(key)
		return nil
	}
	return nil
}

func (m *peerManager) forgetWant(key linkKey) {
	m.mu.Lock()
	delete(m.want, key)
	m.mu.Unlock()
}

func grantKey(g *protocol.PeerGrant) linkKey {
	return linkKey{g.PeerID, g.Purpose, g.AppID}
}

// HandleGrant processes a server grant: punch, relay or denial.
func (m *peerManager) HandleGrant(ctx context.Context, sess transport.Link, g *protocol.PeerGrant) {
	if g == nil || ctx.Err() != nil || m.stopped.Load() {
		return
	}
	// A duplicate grant cannot extend the lifetime of a different path.
	key := grantKey(g)
	if (g.Purpose == "stcp" && g.AppID == "") ||
		(g.Purpose == "mesh" && g.AppID != "") ||
		(g.Purpose != "mesh" && g.Purpose != "stcp") ||
		!time.Now().Before(time.Unix(g.ExpiresAt, 0)) {
		m.forgetWant(key)
		return
	}
	m.mu.Lock()
	l := m.links[key]
	if l != nil && l.Healthy() {
		delete(m.want, key)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()

	switch g.Mode {
	case "deny":
		m.c.log.Info("peer direct denied", "peer", g.PeerID, "reason", g.Reason)
		m.forgetWant(grantKey(g))
		return
	case "relay":
		m.startRelay(ctx, sess, g)
		return
	case "direct":
		m.startDirect(ctx, sess, g)
	default:
		m.forgetWant(grantKey(g))
	}
}

// startDirect punches and upgrades to QUIC.
func (m *peerManager) startDirect(ctx context.Context, sess transport.Link, g *protocol.PeerGrant) {
	if m.stopped.Load() {
		return
	}
	peerKey := ed25519.PublicKey(g.PeerPubKey)
	if len(peerKey) != 32 {
		m.c.log.Warn("grant without peer key", "peer", g.PeerID)
		m.forgetWant(grantKey(g))
		return
	}
	// Socket lookup and handoff must both be serialized with probing.
	m.c.path.use.Lock()
	if ctx.Err() != nil || m.stopped.Load() {
		m.c.path.use.Unlock()
		return
	}
	sock, err := m.c.path.socket()
	if err != nil {
		m.c.path.use.Unlock()
		m.failWant(g, "socket: "+err.Error())
		return
	}
	targets := append([]string(nil), g.PeerCandidates...)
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
		m.c.path.use.Unlock()
		m.failWant(g, "punch: "+err.Error())
		// Fall back to relayed operation immediately.
		m.c.log.Info("direct punch failed; staying on relay", "peer", g.PeerID, "err", err)
		if ctx.Err() == nil && g.Purpose == "mesh" {
			m.startRelay(ctx, sess, g)
		}
		return
	}
	// Success: the QUIC connection now owns the socket; make the path
	// agent create a fresh one for future probes/punches.
	m.c.path.adoptSocket()
	context.AfterFunc(res.Conn.Context(), func() { _ = sock.Close() })
	m.c.path.use.Unlock()

	l := &peerLink{
		linkKey: grantKey(g),
		expires: time.Unix(g.ExpiresAt, 0),
		mode:    "direct",
		conn:    res.Conn,
	}
	lctx2, cancel2 := context.WithCancel(ctx)
	l.cancel = cancel2
	l.state.Store("up")
	l.rttMs.Store(res.Elapsed.Milliseconds())
	if !m.installLink(sess, l) {
		return
	}
	m.c.log.Info("direct link established", "peer", g.PeerID, "purpose", g.Purpose,
		"remote", fmt.Sprint(res.RemoteUDP), "rtt_ms", l.rttMs.Load())

	go m.drainDirect(lctx2, l)
	if g.Purpose == "stcp" {
		go m.acceptStreamsFrom(lctx2, l)
	}
}

// installLink rejects late grants from a previous control session and
// redundant negotiations that finished after a working path was installed.
func (m *peerManager) installLink(sess transport.Link, l *peerLink) bool {
	key := l.linkKey
	m.mu.Lock()
	current := m.c.link.Load()
	if current == nil || *current != sess || m.stopped.Load() {
		m.mu.Unlock()
		l.teardown()
		return false
	}
	delete(m.want, key)
	old := m.links[key]
	if !l.Healthy() || (old != nil && old.Healthy()) {
		m.mu.Unlock()
		l.teardown()
		return false
	}
	m.links[key] = l
	sink := m.meshSink
	m.mu.Unlock()
	if old != nil {
		old.teardown()
	}
	if sink != nil && l.purpose == "mesh" {
		sink(l.peerID, l)
	}
	return true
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
				sent := time.Unix(0, int64(binary.BigEndian.Uint64(data[1:9])))
				l.rttMs.Store(time.Since(sent).Milliseconds())
			}
		default:
			l.bytesIn.Add(int64(len(data)))
			if m.c.mesh != nil && l.purpose == "mesh" {
				m.c.mesh.Inject(l.peerID, l, data)
			}
		}
	}
}

// writeRelay serializes the entire datagram, including smux frame and
// window splits. A single Write can yield halfway through to other writers.
// Never append a new frame after a partial write.
func (l *peerLink) writeRelay(packet []byte) error {
	l.relayMu.Lock()
	defer l.relayMu.Unlock()
	if !l.Healthy() {
		return io.ErrClosedPipe
	}
	err := l.relay.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if err == nil {
		err = punch.WriteRelayDatagram(l.relay, packet)
	}
	if err != nil {
		l.teardown() // unblock drainRelay and let it request a fresh grant
	}
	return err
}

// startRelay opens the persistent relay stream (mesh purpose).
func (m *peerManager) startRelay(ctx context.Context, sess transport.Link, g *protocol.PeerGrant) {
	if g.Purpose != "mesh" || g.RelayID == "" {
		m.forgetWant(grantKey(g))
		return
	}
	stream, err := sess.OpenStream(&protocol.DataHeader{Peer: g.PeerID, RelayID: g.RelayID, Mesh: true})
	if err != nil {
		m.failWant(g, "relay stream: "+err.Error())
		return
	}
	l := &peerLink{
		linkKey: grantKey(g),
		expires: time.Unix(g.ExpiresAt, 0),
		mode:    "relay",
		relay:   stream,
		relayID: g.RelayID,
	}
	lctx, cancel := context.WithCancel(ctx)
	l.cancel = cancel
	l.state.Store("fallback")
	if !m.installLink(sess, l) {
		return
	}
	m.c.log.Info("peer relay stream attached", "peer", g.PeerID)
	go m.drainRelay(lctx, l)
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
			if err := l.writeRelay(append([]byte{0x02}, pkt[1:]...)); err != nil {
				m.linkDown(l, "relay pong: "+err.Error())
				return
			}
			continue
		}
		if pkt[0] == 0x02 {
			if len(pkt) >= 9 {
				sent := time.Unix(0, int64(binary.BigEndian.Uint64(pkt[1:9])))
				l.rttMs.Store(time.Since(sent).Milliseconds())
			}
			continue
		}
		l.bytesIn.Add(int64(len(pkt)))
		if m.c.mesh != nil {
			m.c.mesh.Inject(l.peerID, l, pkt)
		}
	}
}

func (m *peerManager) linkDown(l *peerLink, reason string) {
	key := l.linkKey
	m.mu.Lock()
	current := m.links[key] == l
	if current {
		delete(m.links, key)
	}
	m.mu.Unlock()
	l.teardown()
	if !current {
		return
	}
	l.failReason.Store(reason)
	m.c.log.Info("peer link down", "peer", l.peerID, "reason", reason)
	if m.c.mesh != nil && l.purpose == "mesh" {
		m.c.mesh.PeerLinkDown(l.peerID, l)
		// Mesh links self-heal: re-request instead of staying dark until
		// the next config push. RequestLink is a no-op while a healthy
		// link exists.
		sess := m.c.link.Load()
		if sess != nil && !m.stopped.Load() {
			time.AfterFunc(2*time.Second, func() {
				if !m.stopped.Load() && m.c.link.Load() == sess && m.c.mesh.hasPeer(l.peerID) {
					m.RequestLink(context.Background(), l.peerID, "mesh", "")
				}
			})
		}
	}
}

func (m *peerManager) failWant(g *protocol.PeerGrant, reason string) {
	m.forgetWant(grantKey(g))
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
				payload := binary.BigEndian.AppendUint64([]byte{0x01}, uint64(time.Now().UnixNano()))
				if l.mode == "direct" && l.conn != nil {
					_ = l.conn.SendDatagram(payload)
				} else if l.relay != nil {
					if err := l.writeRelay(payload); err != nil {
						m.c.log.Debug("relay ping failed", "peer", l.peerID, "err", err)
					}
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
// The provider authenticates each stream against the active grant.
func (m *peerManager) stcpDirectDial(peerID, appID string) (net.Conn, bool) {
	m.mu.Lock()
	l := m.links[linkKey{peerID, "stcp", appID}]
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
	if !m.authorizeInbound(l, h) {
		m.c.log.Warn("inbound direct stream denied", "peer", l.peerID, "app", h.App)
		_ = qstream.Close()
		return
	}
	m.c.serveSTCPDirect(h.App, qstreamConn{Stream: qstream, l: l})
}

// authorizeInbound binds the stream to the current, unexpired grant for
// this exact app and peer. The peer identity was pinned during TLS.
func (m *peerManager) authorizeInbound(l *peerLink, h stcpStreamHeader) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return l.purpose == "stcp" && l.appID != "" && h.App == l.appID &&
		h.Sender == l.peerID && m.links[l.linkKey] == l && l.Healthy()
}

// SendPacket keeps a single transport identity from installation through
// teardown, so stale callbacks cannot remove its replacement.
func (l *peerLink) SendPacket(packet []byte) error {
	var err error
	if l.mode == "direct" {
		err = l.conn.SendDatagram(packet)
	} else {
		err = l.writeRelay(packet)
	}
	if err == nil {
		l.bytesOut.Add(int64(len(packet)))
	}
	return err
}

func (l *peerLink) Close() error {
	l.teardown()
	return nil
}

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

var _ mesh.PeerConn = (*peerLink)(nil)
