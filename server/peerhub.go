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
	grants map[string]*activeGrant // RelayID → authorized pairing
}

// activeGrant is one live coordination decision.
type activeGrant struct {
	a, b    string // device ids
	purpose string
	mode    string
	expires time.Time
	used    bool
}

// relayBridge matches the two device-side streams of one relayed path.
type relayBridge struct {
	relayID   string
	first     net.Conn
	firstDev  string
	second    net.Conn // set when paired; both closed on supersede
	secondDev string
	timer     *time.Timer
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
			AppID:     req.AppID,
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
	relayOnly := h.srv.cfg.Server.RelayOnly
	switch req.Purpose {
	case "stcp":
		if !h.authorizeSTCP(ds, req) {
			deny("visitor not authorized for this app")
			return
		}
	case "mesh":
		allowed, meshRelay := h.srv.meshMgr.pairPolicy(ds.deviceID, req.PeerID)
		relayOnly = relayOnly || meshRelay
		if !allowed {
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
	if relayOnly {
		mode, reason = "relay", "relay only"
	} else if !h.canPunch(ds.deviceID, selfReport) || !h.canPunch(req.PeerID, peerReport) {
		mode, reason = "relay", "one side has no usable UDP endpoint"
	}

	selfKey := h.devicePubKey(ds.deviceID)
	peerKey := h.devicePubKey(req.PeerID)
	if selfKey == nil || peerKey == nil {
		deny("device keys unavailable")
		return
	}

	// Both members may request the same mesh link on a config push.
	// Send one grant to both to prevent crossed pairs of half-streams.
	h.mu.Lock()
	now := time.Now()
	for id, g := range h.grants {
		if !now.Before(g.expires) {
			delete(h.grants, id)
			continue
		}
		if req.Purpose == "mesh" && g.purpose == "mesh" && !g.used && g.mode == mode &&
			g.a == req.PeerID && g.b == ds.deviceID && g.expires.Sub(now) > grantTTL-time.Second {
			h.mu.Unlock()
			return
		}
	}
	if len(h.grants) >= 4096 {
		h.mu.Unlock()
		deny("peer grant table full")
		return
	}
	h.grants[relayID] = &activeGrant{a: ds.deviceID, b: req.PeerID, purpose: req.Purpose, mode: mode, expires: expires}
	h.mu.Unlock()

	// Candidate lists combine the OTHER device's server-observed public
	// mapping(s) and its local interface addresses. The observed address
	// is the piece that actually crosses NATs: interfaces behind NAT or
	// on cloud EIPs never show the reachable address locally.
	var peerTargets, selfTargets, peerObserved, selfObserved []string
	if mode == "direct" {
		peerObserved, selfObserved = h.observedOf(req.PeerID), h.observedOf(ds.deviceID)
		peerTargets = append(h.candidatesOf(peerReport), peerObserved...)
		selfTargets = append(h.candidatesOf(selfReport), selfObserved...)
	}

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
		MyObserved:     selfObserved,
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
		MyObserved:     peerObserved,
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
		if app.DeviceID != req.PeerID || v.TargetDeviceID != app.DeviceID ||
			v.SecretHash == "" || v.SecretHash != app.SecretHash {
			continue
		}
		return true
	}
	return false
}

// canPunch decides whether a device has any usable UDP surface: either a
// server-observed mapping or a public address of its own.
func (h *PeerHub) canPunch(deviceID string, rep *protocol.PathReport) bool {
	if rep == nil {
		return false
	}
	if rep.PublicV4 != "" || rep.PublicV6 != "" {
		return true
	}
	if _, ok := h.srv.udp.Observed(deviceID); ok {
		return true
	}
	return false
}

func (h *PeerHub) candidatesOf(rep *protocol.PathReport) []string {
	if rep == nil {
		return nil
	}
	return append([]string(nil), rep.Candidates...)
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
	g := h.grants[relayID]
	if g == nil || g.used || g.purpose != "mesh" || !time.Now().Before(g.expires) ||
		(deviceID != g.a && deviceID != g.b) {
		h.mu.Unlock()
		_ = stream.Close()
		return
	}
	br := h.relays[relayID]
	if br == nil {
		br = &relayBridge{relayID: relayID, first: stream, firstDev: deviceID}
		h.relays[relayID] = br
		br.timer = time.AfterFunc(30*time.Second, func() { h.expireRelay(br) })
		h.mu.Unlock()
		return
	}
	if br.firstDev == deviceID {
		h.mu.Unlock()
		// A duplicate attachment must not cancel the legitimate half.
		_ = stream.Close()
		return
	}
	br.timer.Stop()
	delete(h.relays, relayID)
	g.used = true

	// Renegotiations (link churn, re-applied configs) create fresh relay
	// IDs; a live bridge for the same device pair is superseded so
	// exactly one path carries traffic and stale half-open bridges
	// cannot loop or leak.
	pairKey := pairKey(br.firstDev, deviceID)
	old := h.pairs[pairKey]
	br.second = stream
	br.secondDev = deviceID
	h.pairs[pairKey] = br
	h.mu.Unlock()
	if old != nil {
		old.close()
		h.log.Info("peer relay superseded", "old", old.relayID, "new", relayID, "devices", br.firstDev+"/"+deviceID)
	}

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
func (h *PeerHub) expireRelay(br *relayBridge) {
	h.mu.Lock()
	if h.relays[br.relayID] != br {
		h.mu.Unlock()
		return
	}
	delete(h.relays, br.relayID)
	delete(h.grants, br.relayID)
	h.mu.Unlock()
	br.close()
}

// DeviceOffline cleans up both active and parked paths for a device.
func (h *PeerHub) DeviceOffline(deviceID string) { h.removeLinks(deviceID, false) }

// removeMeshLinks revokes outstanding grants on leave or disable. An empty
// device ID removes the entire mesh without affecting private access.
func (h *PeerHub) removeMeshLinks(deviceID string) { h.removeLinks(deviceID, true) }

func (h *PeerHub) removeLinks(deviceID string, meshOnly bool) {
	var closing []*relayBridge
	h.mu.Lock()
	for id, g := range h.grants {
		if meshOnly && g.purpose != "mesh" {
			continue
		}
		if deviceID == "" || g.a == deviceID || g.b == deviceID {
			delete(h.grants, id)
			if br := h.relays[id]; br != nil {
				delete(h.relays, id)
				br.timer.Stop()
				closing = append(closing, br)
			}
		}
	}
	for key, br := range h.pairs {
		if deviceID == "" || br.firstDev == deviceID || br.secondDev == deviceID {
			delete(h.pairs, key)
			closing = append(closing, br)
		}
	}
	h.mu.Unlock()
	for _, br := range closing {
		br.close()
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
