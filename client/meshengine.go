package client

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/mesh"
	"github.com/gswxy/frp.hk/internal/protocol"
)

// meshEngine drives the virtual network data plane on this device: the
// TUN device, address configuration and peer link requests. The heavy
// lifting (routing, ACLs) lives in internal/mesh; this type keeps the
// client lifecycle glued together.
type meshEngine struct {
	c    *Client
	mu   sync.Mutex
	node *mesh.Node
	stop chan struct{}
}

func newMeshEngine(c *Client) *meshEngine { return &meshEngine{c: c} }

// Apply starts, reconfigures or stops the mesh per spec.
func (e *meshEngine) Apply(spec *config.MeshSpec) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if spec == nil || !spec.Enabled {
		e.stopLocked()
		return nil
	}
	if e.c.packet != nil {
		if err := e.c.packet.Configure(spec); err != nil {
			e.stopLocked()
			return fmt.Errorf("mesh engine: platform VPN: %w", err)
		}
		if e.node == nil {
			e.startLocked(mesh.NewPacketNode(spec, e.c.st.DeviceID, e.c.log, e.c.packet))
		} else {
			e.node.Configure(spec)
		}
	} else if e.node == nil {
		// The TUN device name may be held briefly by a predecessor
		// process restarting (EBUSY until its fd drains). Retry so a
		// restart converges by itself instead of leaving the mesh off
		// until the next config push.
		var node *mesh.Node
		err := error(nil)
		for attempt := 0; ; attempt++ {
			node, err = mesh.New(spec, e.c.st.DeviceID, e.c.log)
			if err == nil {
				break
			}
			if attempt >= 10 || !strings.Contains(err.Error(), "busy") {
				return fmt.Errorf("mesh engine: %w", err)
			}
			e.c.log.Warn("mesh tun busy; retrying", "attempt", attempt+1)
			time.Sleep(1 * time.Second)
		}
		name, err := node.InterfaceName()
		if err != nil {
			node.Close()
			return fmt.Errorf("mesh engine: interface: %w", err)
		}
		if err := mesh.InterfaceAddress(name, spec.VirtualIP+"/"+cidrBits(spec.CIDR), node.MTU()); err != nil {
			node.Close()
			return fmt.Errorf("mesh engine: address: %w", err)
		}
		e.startLocked(node)
		e.c.log.Info("mesh network joined", "virtual_ip", spec.VirtualIP, "cidr", spec.CIDR, "iface", name)
	} else {
		e.node.Configure(spec)
	}
	// Establish peer links (direct first, relay fallback inside the
	// manager).
	for _, p := range spec.Peers {
		e.c.peers.RequestLink(context.Background(), p.DeviceID, "mesh", "")
	}
	return nil
}

func (e *meshEngine) startLocked(node *mesh.Node) {
	e.node = node
	stop := make(chan struct{})
	e.stop = stop
	go func() {
		if err := node.Run(stop); err != nil {
			e.c.log.Error("mesh node stopped", "err", err)
		}
	}()
}

// Inject hands an inbound packet from a peer to the TUN device.
func (e *meshEngine) Inject(peerID string, conn mesh.PeerConn, packet []byte) {
	e.mu.Lock()
	node := e.node
	e.mu.Unlock()
	if node != nil {
		node.Inject(peerID, conn, packet)
	}
}

// PeerLinkDown drops a dead link from the node's transport table.
func (e *meshEngine) PeerLinkDown(peerID string, conn mesh.PeerConn) {
	e.mu.Lock()
	node := e.node
	e.mu.Unlock()
	if node != nil {
		node.PeerLinkDown(peerID, conn)
	}
}

// SetPeerConn installs a live transport for a peer.
func (e *meshEngine) SetPeerConn(peerID string, conn mesh.PeerConn) {
	e.mu.Lock()
	node := e.node
	e.mu.Unlock()
	if node != nil {
		node.SetPeerConn(peerID, conn)
	} else {
		_ = conn.Close()
	}
}

func (e *meshEngine) hasPeer(peerID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.node != nil && e.node.HasPeer(peerID)
}

// Stats returns live mesh counters.
func (e *meshEngine) Stats() (rx, tx, dropped, aclDenied int64, ok bool) {
	e.mu.Lock()
	node := e.node
	e.mu.Unlock()
	if node == nil {
		return 0, 0, 0, 0, false
	}
	rx, tx, dropped, aclDenied = node.StatsSnapshot()
	return rx, tx, dropped, aclDenied, true
}

// Active reports whether the mesh runs on this device.
func (e *meshEngine) Active() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.node != nil
}

// VirtualIP returns this device's mesh address ("" when inactive).
func (e *meshEngine) VirtualIP() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.node == nil {
		return ""
	}
	return e.node.VirtualIP()
}

func (e *meshEngine) stopLocked() {
	if e.node == nil {
		return
	}
	close(e.stop)
	e.node.Close()
	e.node = nil
	e.c.log.Info("mesh network left")
}

// serveSTCPDirect bridges one authenticated inbound direct stream to a
// local application (private access provider side).
func (c *Client) serveSTCPDirect(appID string, stream net.Conn) {
	c.mu.Lock()
	rt := c.active[appID]
	c.mu.Unlock()
	if rt == nil || rt.spec.Kind != config.KindSTCP {
		_ = stream.Close()
		return
	}
	defer stream.Close()
	d := net.Dialer{Timeout: 5 * time.Second}
	local, err := d.Dial("tcp", rt.spec.Local)
	if err != nil {
		c.setLocalHealth(appID, false)
		rt.lastErr.Store("local application unreachable: " + err.Error())
		// One-byte NAK so the visitor fails fast instead of waiting.
		_, _ = stream.Write([]byte{0})
		return
	}
	defer local.Close()
	c.setLocalHealth(appID, true)
	rt.lastErr.Store("")
	// One-byte ACK: the visitor may pipe immediately.
	if _, err := stream.Write([]byte{1}); err != nil {
		return
	}
	// Half-close aware piping: when the visitor stops sending, the local
	// app sees EOF but its replies keep flowing back. The stream itself
	// must NOT be closed on upload EOF — writes after Close would fail
	// and kill the download; it is closed only after both directions
	// finish.
	upDone := make(chan struct{}, 1)
	downDone := make(chan struct{}, 1)
	go func() {
		_, _ = io.Copy(local, stream)
		if tc, ok := local.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		upDone <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(stream, local)
		downDone <- struct{}{}
	}()
	<-upDone
	<-downDone
	_ = stream.Close()
	_ = local.Close()
}

// dialSTCPDirect attempts a direct provider link for a visitor
// connection; returns nil when the relayed path must be used.
func (c *Client) dialSTCPDirect(spec config.VisitorSpec) net.Conn {
	if !c.p2pEnabled() {
		return nil
	}
	c.peers.RequestLink(context.Background(), spec.TargetDeviceID, "stcp", spec.TargetAppID)
	conn, ok := c.peers.stcpDirectDial(spec.TargetDeviceID, spec.TargetAppID)
	if !ok {
		return nil
	}
	// Wait for the provider's one-byte ACK.
	one := make([]byte, 1)
	_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	if _, err := io.ReadFull(conn, one); err != nil || one[0] != 1 {
		_ = conn.Close()
		return nil
	}
	_ = conn.SetReadDeadline(time.Time{})
	c.log.Info("private access direct link in use", "visitor", spec.ID, "app", spec.TargetAppID)
	return conn
}

func (c *Client) p2pEnabled() bool { return c.cfg.P2P }

// handleVisitorConn gains the direct-first attempt before the relayed
// VisitorOpen flow: wiring happens in proxies.go via dialSTCPDirect.

// meshStatusReport produces the status entries for the console.
func (e *meshEngine) statusReport() []protocol.AppStatus {
	rx, tx, dropped, acl, ok := e.Stats()
	if !ok {
		return nil
	}
	_ = rx
	return []protocol.AppStatus{{
		ID:      "mesh",
		State:   protocol.StateRunning,
		Message: fmt.Sprintf("tx=%d rx=%d dropped=%d acl_denied=%d virtual_ip=%s", tx, rx, dropped, acl, e.VirtualIP()),
	}}
}

func cidrBits(cidr string) string {
	_, n, err := net.ParseCIDR(cidr)
	if err != nil {
		return "32"
	}
	ones, _ := n.Mask.Size()
	b := fmt.Sprint(ones)
	return b
}
