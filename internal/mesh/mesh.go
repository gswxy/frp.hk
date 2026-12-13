// Package mesh implements the FRP.HK virtual network data plane: a TUN
// device, a longest-prefix router over peer links and access control.
//
// The node is transport agnostic — packets move over whatever PeerConn
// the hybrid kernel provides (QUIC direct link or server relay). All
// addressing comes from the server-rendered configuration; the node never
// invents addresses.
package mesh

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gswxy/frp.hk/internal/config"
	"golang.zx2c4.com/wireguard/tun"
)

// DefaultMTU keeps IP packets comfortably under the QUIC DATAGRAM limit
// (path MTU minus framing), so one TUN read equals one datagram.
const DefaultMTU = 1180

// PeerConn is one peer's packet transport.
type PeerConn interface {
	// SendPacket delivers one IP packet to the peer.
	SendPacket(packet []byte) error
	// Healthy reports whether the link is currently usable.
	Healthy() bool
	// Path names the transport ("direct"/"relay") for status display.
	Path() string
	// Close tears the link down.
	Close() error
}

// Stats are real counters for console reporting.
type Stats struct {
	RxPackets atomic.Int64
	TxPackets atomic.Int64
	RxBytes   atomic.Int64
	TxBytes   atomic.Int64
	Dropped   atomic.Int64
	ACLDenied atomic.Int64
}

// Node is one device's virtual network interface.
type Node struct {
	spec *config.MeshSpec
	dev  tun.Device

	mu    sync.RWMutex
	peers map[string]*peerEntry // by device id
	route *routeTable

	acls *aclSet
	log  Logger

	stats  Stats
	closed atomic.Bool
}

// Logger matches the client's structured logger subset.
type Logger interface {
	Info(msg string, args ...any)
	Warn(msg string, args ...any)
	Error(msg string, args ...any)
}

type peerEntry struct {
	id      string
	virtual net.IP
	conn    PeerConn
}

// New creates (but does not start) a mesh node. The TUN device is named
// frphk0 on platforms supporting named devices.
func New(spec *config.MeshSpec, log Logger) (*Node, error) {
	if spec == nil || !spec.Enabled {
		return nil, errors.New("mesh: not enabled")
	}
	if log == nil {
		log = nopLogger{}
	}
	mtu := spec.MTU
	if mtu == 0 {
		mtu = DefaultMTU
	}
	dev, err := tun.CreateTUN("frphk0", mtu)
	if err != nil {
		return nil, fmt.Errorf("mesh: create tun: %w", err)
	}
	n := &Node{
		spec:  spec,
		dev:   dev,
		peers: map[string]*peerEntry{},
		route: newRouteTable(),
		acls:  compileACLs(spec.ACLs),
		log:   log,
	}
	for _, p := range spec.Peers {
		n.route.addPeer(p.DeviceID, p.VirtualIP)
		for _, r := range p.Routes {
			n.route.addSubnet(p.DeviceID, r.CIDR)
		}
	}
	return n, nil
}

// Configure applies an updated mesh spec: peers and routes are rebuilt,
// existing links are preserved when the peer still exists.
func (n *Node) Configure(spec *config.MeshSpec) {
	if spec == nil || !spec.Enabled {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.spec = spec
	n.acls = compileACLs(spec.ACLs)
	rt := newRouteTable()
	for _, p := range spec.Peers {
		rt.addPeer(p.DeviceID, p.VirtualIP)
		for _, r := range p.Routes {
			rt.addSubnet(p.DeviceID, r.CIDR)
		}
		if e, ok := n.peers[p.DeviceID]; ok {
			e.virtual = net.ParseIP(p.VirtualIP)
		}
	}
	n.route = rt
}

// SetPeerConn installs the transport for one peer.
func (n *Node) SetPeerConn(peerID string, conn PeerConn) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if e, ok := n.peers[peerID]; ok && e.conn != nil {
		_ = e.conn.Close()
	}
	n.peers[peerID] = &peerEntry{id: peerID, conn: conn}
	n.log.Info("mesh peer link set", "peer", peerID, "path", conn.Path())
}

// PeerLinkDown removes a peer transport (config change or link death).
func (n *Node) PeerLinkDown(peerID string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.peers, peerID)
}

// VirtualIP returns this node's address.
func (n *Node) VirtualIP() string { return n.spec.VirtualIP }

// InterfaceName returns the TUN device's system name.
func (n *Node) InterfaceName() (string, error) { return n.dev.Name() }

// MTU returns the negotiated MTU.
func (n *Node) MTU() int {
	if n.spec.MTU > 0 {
		return n.spec.MTU
	}
	return DefaultMTU
}

// StatsSnapshot returns live counters.
func (n *Node) StatsSnapshot() (rx, tx, dropped, aclDenied int64) {
	return n.stats.RxPackets.Load(), n.stats.TxPackets.Load(),
		n.stats.Dropped.Load(), n.stats.ACLDenied.Load()
}

// Run reads packets from the TUN device and routes them until stop.
// The wireguard TUN interface exposes batched reads; FRP.HK processes
// one packet per read for predictable memory use.
// maxTunRead is the largest packet the TUN layer can hand the reader.
// Devices created with virtio-net headers may deliver kernel-offloaded
// (GSO/TSO) super-packets up to 64 KiB regardless of the interface MTU
// (wireguard-go sizes its buffers the same way); a buffer sized to the
// MTU makes Read fail with "too many segments" and killed the whole
// data plane on the first large TCP burst.
const maxTunRead = 64 * 1024

func (n *Node) Run(stop <-chan struct{}) error {
	buf := make([]byte, maxTunRead)
	sizes := make([]int, 1)
	for {
		select {
		case <-stop:
			return nil
		default:
		}
		count, err := n.dev.Read([][]byte{buf}, sizes, 0)
		if err != nil {
			if n.closed.Load() || errors.Is(err, io.EOF) {
				return nil
			}
			// A transient read failure must never take the data plane
			// down permanently: log and keep serving.
			n.log.Warn("mesh tun read failed; continuing", "err", err.Error())
			if !isTunRetry(err) {
				time.Sleep(10 * time.Millisecond)
			}
			continue
		}
		for i := 0; i < count; i++ {
			n.routeOutbound(buf[:sizes[i]])
		}
	}
}

// tunWriteHeadroom reserves space before the packet for the TUN layer.
// Devices created with virtio-net headers (modern Linux default in the
// wireguard TUN crate) require the writer to pass an offset of at least
// the 10-byte virtio header; wireguard-go's device uses the same
// technique with a larger fixed offset.
const tunWriteHeadroom = 16

// Inject writes one packet from a peer into the TUN device after the ACL
// verdict. It never blocks the caller's read loop for long.
func (n *Node) Inject(fromPeer string, packet []byte) {
	if len(packet) < 20 || n.closed.Load() {
		n.stats.Dropped.Add(1)
		return
	}
	if !n.acls.allow(fromPeer, packet) {
		n.stats.ACLDenied.Add(1)
		return
	}
	n.stats.RxPackets.Add(1)
	n.stats.RxBytes.Add(int64(len(packet)))
	buf := make([]byte, tunWriteHeadroom+len(packet))
	copy(buf[tunWriteHeadroom:], packet)
	if _, err := n.dev.Write([][]byte{buf}, tunWriteHeadroom); err != nil && !n.closed.Load() {
		n.log.Warn("mesh tun write failed", "err", err)
		n.stats.Dropped.Add(1)
	}
}

func (n *Node) routeOutbound(packet []byte) {
	if len(packet) < 20 {
		n.stats.Dropped.Add(1)
		return
	}
	dst := destinationIP(packet)
	if dst == nil {
		n.stats.Dropped.Add(1)
		return
	}
	peerID, ok := n.route.lookup(dst)
	if !ok {
		n.stats.Dropped.Add(1)
		return
	}
	// Outbound ACLs evaluate the same rules from this device's side.
	if !n.acls.allowSelf(n.spec.NetworkID, packet) {
		n.stats.ACLDenied.Add(1)
		return
	}
	n.mu.RLock()
	e := n.peers[peerID]
	n.mu.RUnlock()
	if e == nil || e.conn == nil || !e.conn.Healthy() {
		n.stats.Dropped.Add(1)
		return
	}
	if err := e.conn.SendPacket(packet); err != nil {
		n.stats.Dropped.Add(1)
		return
	}
	n.stats.TxPackets.Add(1)
	n.stats.TxBytes.Add(int64(len(packet)))
}

// Close shuts the node and its TUN device down.
func (n *Node) Close() {
	if n.closed.CompareAndSwap(false, true) {
		_ = n.dev.Close()
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for id, e := range n.peers {
		if e.conn != nil {
			_ = e.conn.Close()
		}
		delete(n.peers, id)
	}
}

// ---- routing ---------------------------------------------------------------

type routeEntry struct {
	peer string
	cidr *net.IPNet
	bits int
}

type routeTable struct {
	entries []routeEntry // sorted by prefix length desc on lookup
}

func newRouteTable() *routeTable { return &routeTable{} }

func (t *routeTable) addPeer(peerID, ip string) {
	if n := net.ParseIP(ip); n != nil {
		bits := 32
		if n.To4() == nil {
			bits = 128
		}
		t.entries = append(t.entries, routeEntry{peer: peerID, cidr: ipNet(n, bits), bits: bits})
	}
}

func (t *routeTable) addSubnet(peerID, cidr string) {
	if _, n, err := net.ParseCIDR(cidr); err == nil {
		ones, _ := n.Mask.Size()
		t.entries = append(t.entries, routeEntry{peer: peerID, cidr: n, bits: ones})
	}
}

func (t *routeTable) lookup(ip net.IP) (string, bool) {
	best := -1
	var peer string
	for _, e := range t.entries {
		if e.cidr.Contains(ip) && e.bits > best {
			best = e.bits
			peer = e.peer
		}
	}
	return peer, peer != ""
}

func ipNet(ip net.IP, bits int) *net.IPNet {
	if v4 := ip.To4(); v4 != nil && bits <= 32 {
		return &net.IPNet{IP: v4, Mask: net.CIDRMask(bits, 32)}
	}
	return &net.IPNet{IP: ip.To16(), Mask: net.CIDRMask(bits, 128)}
}

// destinationIP extracts the destination address of an IPv4/IPv6 packet.
func destinationIP(packet []byte) net.IP {
	version := packet[0] >> 4
	switch version {
	case 4:
		if len(packet) >= 20 {
			return net.IP(packet[16:20])
		}
	case 6:
		if len(packet) >= 40 {
			return net.IP(packet[24:40])
		}
	}
	return nil
}

// TransportProto extracts protocol and destination port for ACL matching.
func TransportProto(packet []byte) (proto string, port int) {
	version := packet[0] >> 4
	if version == 4 {
		if len(packet) < 20 {
			return "", 0
		}
		off := int(packet[0]&0x0f) * 4
		switch packet[9] {
		case 6:
			proto = "tcp"
		case 17:
			proto = "udp"
		case 1:
			proto = "icmp"
		default:
			return "", 0
		}
		if (proto == "tcp" || proto == "udp") && len(packet) >= off+4 {
			return proto, int(binary.BigEndian.Uint16(packet[off+2 : off+4]))
		}
		return proto, 0
	}
	return "", 0 // IPv6 extension headers: not parsed for ACL port rules
}

var _ = time.Now
