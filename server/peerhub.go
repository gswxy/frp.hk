package server

import (
	"fmt"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/util"
)

// PeerHub coordinates direct connections between devices: it authorizes
// pairings, hands both sides punch coordinates and pre-provisions relay
// bridges for fallback. The data itself never touches the hub in direct
// mode; in relay mode the hub only bridges two opaque streams.
type PeerHub struct {
	srv *Server
	log *slog.Logger

	mu     sync.Mutex
	relays map[string]*relayBridge // RelayID → bridge state
	pairs  map[string]*relayBridge // device-pair key → live bridge (newest wins)
	grants map[string]*activeGrant // GrantID → grant (observability + expiry)
}

// activeGrant is one live coordination decision.
type activeGrant struct {
	a, b    string // device ids
	purpose string
	appID   string
	expires time.Time
}

// relayBridge matches the two device-side streams of one relayed path.
type relayBridge struct {
	relayID   string
	first     net.Conn
	firstDev  string
	second    net.Conn // set when paired; both closed on supersede
	secondDev string
	created   time.Time
}

// close tears a bridge down (superseded by a newer path).
func (br *relayBridge) close() {
	if br.first != nil {
		_ = br.first.Close()
	}
	if br.second != nil {
		_ = br.second.Close()
	}
}

// NewPeerHub creates the hub.
func NewPeerHub(s *Server) *PeerHub {
	return &PeerHub{
		srv:    s,
		log:    s.log,
		relays: map[string]*relayBridge{},
		pairs:  map[string]*relayBridge{},
		grants: map[string]*activeGrant{},
	}
}

// grantTTL bounds how long a device may accept direct peer traffic for
// one negotiation; renewed automatically by repeated negotiations.
const grantTTL = 5 * time.Minute

// HandleNegotiate processes one device's request for a direct path.
func (h *PeerHub) HandleNegotiate(ds *deviceSession, f *protocol.Frame) {
	var req protocol.PeerNegotiate
	if err := protocol.Unmarshal(f.Body, &req); err != nil {
		return
	}
	h.log.Info("peer negotiate", "device", ds.deviceID, "peer", req.PeerID, "purpose", req.Purpose, "app", req.AppID)

	deny := func(reason string) {
		h.sendGrant(ds, &protocol.PeerGrant{
			GrantID:   "g-" + util.RandomID(8),
			PeerID:    req.PeerID,
			Purpose:   req.Purpose,
			Mode:      "deny",
			Reason:    reason,
			ExpiresAt: time.Now().Add(grantTTL).Unix(),
		})
	}

	if req.PeerID == "" || req.PeerID == ds.deviceID {
		deny("invalid peer")
		return
	}
	peer := h.srv.sessions.Get(req.PeerID)
	if peer == nil {
		deny("peer offline")
		return
	}

	// Authorization is purpose-specific and mirrors the relayed path's
	// checks: direct links must not become a policy bypass.
	switch req.Purpose {
	case "stcp":
		if !h.authorizeSTCP(ds, req) {
			deny("visitor not authorized for this app")
			return
		}
	case "mesh":
		if !h.authorizeMesh(ds, req.PeerID) {
			deny("mesh disabled or peer not in network")
			return
		}
	default:
		deny("unknown purpose")
		return
	}

	grantID := "g-" + util.RandomID(8)
	relayID := "r-" + util.RandomID(8)
	expires := time.Now().Add(grantTTL)

	// Relay mode when either side cannot punch (no observed endpoint) or
	// the administrator forced relay.
	mode := "direct"
	reason := ""
	selfReport := h.srv.paths.Get(ds.deviceID)
	peerReport := h.srv.paths.Get(req.PeerID)
	if h.srv.cfg.Server.RelayOnly {
		mode, reason = "relay", "server policy: relay only"
	} else if !h.canPunch(selfReport) || !h.canPunch(peerReport) {
		mode, reason = "relay", "one side has no usable UDP endpoint"
	}

	h.mu.Lock()
	h.grants[grantID] = &activeGrant{a: ds.deviceID, b: req.PeerID, purpose: req.Purpose, appID: req.AppID, expires: expires}
	h.mu.Unlock()

	selfKey := h.devicePubKey(ds.deviceID)
	peerKey := h.devicePubKey(req.PeerID)
	if selfKey == nil || peerKey == nil {
		deny("device keys unavailable")
		return
	}

	// Candidate lists combine the OTHER device's server-observed public
	// mapping(s) and its local interface addresses. The observed address
	// is the piece that actually crosses NATs: interfaces behind NAT or
	// on cloud EIPs never show the reachable address locally.
	peerTargets := append(h.candidatesOf(peerReport), h.observedOf(req.PeerID)...)
	selfTargets := append(h.candidatesOf(selfReport), h.observedOf(ds.deviceID)...)

	// Initiator grant → the requester.
	h.sendGrant(ds, &protocol.PeerGrant{
		GrantID:        grantID,
		PeerID:         req.PeerID,
		Purpose:        req.Purpose,
		AppID:          req.AppID,
		Mode:           mode,
		Reason:         reason,
		PeerPubKey:     peerKey,
		PeerCandidates: peerTargets,
		MyObserved:     h.observedOf(ds.deviceID),
		RelayID:        relayID,
		ExpiresAt:      expires.Unix(),
	})
	// Peer grant → the other side. The peer learns the app allowlist via
	// the AppID field and trusts direct streams only within the TTL.
	h.sendGrant(peer, &protocol.PeerGrant{
		GrantID:        grantID,
		PeerID:         ds.deviceID,
		Purpose:        req.Purpose,
		AppID:          req.AppID,
		Mode:           mode,
		Reason:         reason,
		PeerPubKey:     selfKey,
		PeerCandidates: selfTargets,
		MyObserved:     h.observedOf(req.PeerID),
		RelayID:        relayID,
		ExpiresAt:      expires.Unix(),
	})
}

func (h *PeerHub) sendGrant(ds *deviceSession, g *protocol.PeerGrant) {
	if err := ds.sess.Send(protocol.TypePeerGrant, g); err != nil {
		h.log.Debug("peer grant send failed", "device", ds.deviceID, "peer", g.PeerID, "err", err)
	}
}

func (h *PeerHub) devicePubKey(deviceID string) []byte {
	dev, err := h.srv.st.GetDevice(deviceID)
	if err != nil {
		return nil
	}
	return dev.PubKey
}

// authorizeSTCP mirrors handleVisitorOpen's checks for the pair level.
func (h *PeerHub) authorizeSTCP(ds *deviceSession, req protocol.PeerNegotiate) bool {
	if req.AppID == "" {
		return false
	}
	visitors, err := h.srv.st.ListVisitorsByDevice(ds.deviceID)
	if err != nil {
		return false
	}
	for _, v := range visitors {
		if !v.Enabled || v.TargetAppID != req.AppID {
			continue
		}
		app, err := h.srv.st.GetApp(v.TargetAppID)
		if err != nil || app.Kind != config.KindSTCP || !app.Enabled || appSpec(app).Validate() != nil {
			continue
		}
		if app.DeviceID != req.PeerID {
			continue
		}
		return true
	}
	return false
}

// authorizeMesh checks both devices are in the enabled mesh network.
func (h *PeerHub) authorizeMesh(ds *deviceSession, peerID string) bool {
	if !h.srv.meshMgr.Enabled() {
		return false
	}
	if !h.srv.meshMgr.HasDevice(ds.deviceID) || !h.srv.meshMgr.HasDevice(peerID) {
		return false
	}
	return true
}

// canPunch decides whether a device has any usable UDP surface: either a
// server-observed mapping or a public address of its own.
func (h *PeerHub) canPunch(rep *protocol.PathReport) bool {
	if rep == nil {
		return false
	}
	if rep.PublicV4 != "" || rep.PublicV6 != "" {
		return true
	}
	if _, ok := h.srv.udp.Observed(""); ok {
		return true
	}
	return false
}

func (h *PeerHub) candidatesOf(rep *protocol.PathReport) []string {
	if rep == nil {
		return nil
	}
	return rep.Candidates
}

func (h *PeerHub) observedOf(deviceID string) []string {
	if addr, ok := h.srv.udp.Observed(deviceID); ok && addr != "" {
		return []string{addr}
	}
	if rep := h.srv.paths.Get(deviceID); rep != nil {
		var out []string
		if rep.PublicV4 != "" {
			out = append(out, rep.PublicV4)
		}
		if rep.PublicV6 != "" {
			out = append(out, rep.PublicV6)
		}
		return out
	}
	return nil
}

// AttachRelay matches one device-side relay stream with its counterpart.
// The first stream parks; the second pipes them together.
func (h *PeerHub) AttachRelay(deviceID string, relayID string, stream net.Conn) {
	h.mu.Lock()
	br := h.relays[relayID]
	if br == nil {
		if len(h.relays) > 4096 {
			h.mu.Unlock()
			_ = stream.Close()
			h.log.Warn("relay table full; refusing stream")
			return
		}
		h.relays[relayID] = &relayBridge{relayID: relayID, first: stream, firstDev: deviceID, created: time.Now()}
		h.mu.Unlock()
		go h.expireRelay(relayID)
		return
	}
	delete(h.relays, relayID)

	if br.firstDev == deviceID {
		h.mu.Unlock()
		// Both streams from the same device: refuse rather than loop.
		_ = br.first.Close()
		_ = stream.Close()
		return
	}

	// Renegotiations (link churn, re-applied configs) create fresh relay
	// IDs; a live bridge for the same device pair is superseded so
	// exactly one path carries traffic and stale half-open bridges
	// cannot loop or leak.
	pairKey := pairKey(br.firstDev, deviceID)
	if old := h.pairs[pairKey]; old != nil && old != br {
		delete(h.pairs, pairKey)
		old.close()
		h.log.Info("peer relay superseded", "old", old.relayID, "new", relayID, "devices", br.firstDev+"/"+deviceID)
	}
	br.second = stream
	br.secondDev = deviceID
	h.pairs[pairKey] = br
	h.mu.Unlock()

	h.log.Info("peer relay bridged", "relay", relayID, "devices", br.firstDev+"/"+deviceID)
	var ab, ba atomic.Int64
	cntA := &countConn{Conn: br.first, n: &ba} // reads from first = first→second
	cntB := &countConn{Conn: stream, n: &ab}
	pipeBidir(cntA, cntB, cntA, cntB, cntA, cntB, func(firstErr, secondErr error) {
		h.log.Info("peer relay ended", "relay", relayID, "bytes_each_way", fmt.Sprintf("%d/%d", ba.Load(), ab.Load()),
			"first_err", fmt.Sprint(firstErr), "second_err", fmt.Sprint(secondErr))
		h.bridgeEnded(br)
	})
}

// countConn counts bytes READ through it (diagnostics for relay bridges).
type countConn struct {
	net.Conn
	n *atomic.Int64
}

func (c *countConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.n.Add(int64(n))
	return n, err
}

func pairKey(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return a + "|" + b
}

// bridgeEnded clears the pair index when its bridge dies.
func (h *PeerHub) bridgeEnded(br *relayBridge) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pairs[pairKey(br.firstDev, br.secondDev)] == br {
		delete(h.pairs, pairKey(br.firstDev, br.secondDev))
	}
}

// expireRelay drops an unmatched half-bridge after a grace period.
func (h *PeerHub) expireRelay(relayID string) {
	time.Sleep(30 * time.Second)
	h.mu.Lock()
	defer h.mu.Unlock()
	if br := h.relays[relayID]; br != nil {
		delete(h.relays, relayID)
		_ = br.first.Close()
	}
}

// DeviceOffline cleans grants and parked relays of a device.
func (h *PeerHub) DeviceOffline(deviceID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, g := range h.grants {
		if g.a == deviceID || g.b == deviceID {
			delete(h.grants, id)
		}
	}
	for id, br := range h.relays {
		if br.firstDev == deviceID {
			delete(h.relays, id)
			_ = br.first.Close()
		}
	}
	for key, br := range h.pairs {
		if br.firstDev == deviceID || br.secondDev == deviceID {
			delete(h.pairs, key)
			br.close()
		}
	}
}

// StatsSnapshot returns live grant and relay counts for the console.
func (h *PeerHub) StatsSnapshot() (grants, relays int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	live := 0
	for _, g := range h.grants {
		if g.expires.After(now) {
			live++
		}
	}
	return live, len(h.relays)
}
