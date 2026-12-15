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
	"runtime"
	"strings"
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

// PacketDevice is a platform-owned packet tunnel. The host, not this
// library, obtains VPN consent and installs routes. Outbound must wake
// when stop closes. Inbound must copy the buffer before returning.
type PacketDevice interface {
	Configure(spec *config.MeshSpec) error
	Outbound(stop <-chan struct{}) []byte
	Inbound(peerID string, packet []byte) bool
	Close()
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
	selfID string
	spec   *config.MeshSpec
	dev    tun.Device
	packet PacketDevice

	mu    sync.RWMutex
	peers map[string]PeerConn // configured peers, nil while disconnected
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

// New creates (but does not start) a mesh node. The TUN device is named
// frphk0 on platforms supporting named devices.
func New(spec *config.MeshSpec, selfID string, log Logger) (*Node, error) {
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
	name := "frphk0"
	switch runtime.GOOS {
	case "darwin":
		name = "utun"
	case "openbsd":
		name = "tun"
	}
	dev, err := tun.CreateTUN(name, mtu)
	if err != nil {
		return nil, fmt.Errorf("mesh: create tun: %w", err)
	}
	n := &Node{selfID: selfID, dev: dev, log: log}
	n.Configure(spec)
	return n, nil
}

// NewPacketNode routes packets for an external VPN interface. It never
// opens a system TUN or changes the host network configuration.
func NewPacketNode(spec *config.MeshSpec, selfID string, log Logger, device PacketDevice) *Node {
	n := &Node{selfID: selfID, packet: device, log: log}
	n.Configure(spec)
	return n
}

// Configure atomically publishes the peer set, routing table and ACLs.
// Retire removed paths outside the lock: Close may block on the transport.
func (n *Node) Configure(spec *config.MeshSpec) {
	if spec == nil || !spec.Enabled {
		return
	}
	rt := newRouteTable()
	acl := compileACLs(spec.ACLs)
	for _, p := range spec.Peers {
		rt.addPeer(p.DeviceID, p.VirtualIP)
		for _, r := range p.Routes {
			rt.addSubnet(p.DeviceID, r.CIDR)
		}
	}
	n.mu.Lock()
	old := n.peers
	n.peers = make(map[string]PeerConn, len(spec.Peers))
	for _, p := range spec.Peers {
		conn := old[p.DeviceID]
		if conn != nil && (!spec.RelayOnly || conn.Path() == "relay") {
			n.peers[p.DeviceID] = conn
			delete(old, p.DeviceID)
		} else {
			n.peers[p.DeviceID] = nil
		}
	}
	n.spec, n.route, n.acls = spec, rt, acl
	n.mu.Unlock()
	closePeers(old)
}

func closePeers(peers map[string]PeerConn) {
	for _, conn := range peers {
		if conn != nil {
			_ = conn.Close()
		}
	}
}

// HasPeer is used by link repair to avoid renegotiating removed members.
func (n *Node) HasPeer(peerID string) bool {
	n.mu.RLock()
	defer n.mu.RUnlock()
	_, ok := n.peers[peerID]
	return ok
}

// SetPeerConn installs a transport only while the grant is still applicable.
func (n *Node) SetPeerConn(peerID string, conn PeerConn) {
	n.mu.Lock()
	old, member := n.peers[peerID]
	if !member || n.closed.Load() || !conn.Healthy() || (n.spec.RelayOnly && conn.Path() != "relay") {
		n.mu.Unlock()
		_ = conn.Close()
		return
	}
	n.peers[peerID] = conn
	n.mu.Unlock()
	if old != nil && old != conn {
		_ = old.Close()
	}
	n.log.Info("mesh peer link set", "peer", peerID, "path", conn.Path())
}

// PeerLinkDown never removes a replacement installed while the old
// reader was exiting.
func (n *Node) PeerLinkDown(peerID string, conn PeerConn) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.peers[peerID] == conn {
		n.peers[peerID] = nil
	}
}

// VirtualIP returns this node's address.
func (n *Node) VirtualIP() string {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.spec.VirtualIP
}

// InterfaceName returns the TUN device's system name.
func (n *Node) InterfaceName() (string, error) { return n.dev.Name() }

// MTU returns the negotiated MTU.
func (n *Node) MTU() int {
	n.mu.RLock()
	defer n.mu.RUnlock()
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
	if n.packet != nil {
		for {
			outer := n.packet.Outbound(stop)
			if outer == nil || n.closed.Load() {
				return nil
			}
			n.routeOutbound(outer)
		}
	}
	buf := make([]byte, tunHeadroom+maxTunRead)
	sizes := make([]int, 1)
	for {
		select {
		case <-stop:
			return nil
		default:
		}
		count, err := n.dev.Read([][]byte{buf}, sizes, tunHeadroom)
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
			n.routeOutbound(buf[tunHeadroom : tunHeadroom+sizes[i]])
		}
	}
}

// tunHeadroom reserves space before the packet for the TUN layer.
// Darwin and BSD devices require four bytes of headroom on reads as well.
// Devices created with virtio-net headers (modern Linux default in the
// wireguard TUN crate) require the writer to pass an offset of at least
// the 10-byte virtio header; wireguard-go's device uses the same
// technique with a larger fixed offset.
const tunHeadroom = 16

// Inject writes one packet from a peer into the TUN device after the ACL
// verdict. It never blocks the caller's read loop for long.
func (n *Node) Inject(fromPeer string, conn PeerConn, packet []byte) {
	if len(packet) < 20 || n.closed.Load() {
		n.stats.Dropped.Add(1)
		return
	}
	n.mu.RLock()
	current, acl := n.peers[fromPeer], n.acls
	n.mu.RUnlock()
	if current == nil || current != conn || !acl.allow(fromPeer, packet) {
		n.stats.ACLDenied.Add(1)
		return
	}
	if n.packet != nil {
		if !n.packet.Inbound(fromPeer, packet) {
			n.stats.Dropped.Add(1)
			return
		}
	} else {
		buf := make([]byte, tunHeadroom+len(packet))
		copy(buf[tunHeadroom:], packet)
		if _, err := n.dev.Write([][]byte{buf}, tunHeadroom); err != nil {
			if !n.closed.Load() {
				n.log.Warn("mesh tun write failed", "err", err)
			}
			n.stats.Dropped.Add(1)
			return
		}
	}
	n.stats.RxPackets.Add(1)
	n.stats.RxBytes.Add(int64(len(packet)))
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
	n.mu.RLock()
	peerID, ok := n.route.lookup(dst)
	conn, acl := n.peers[peerID], n.acls
	n.mu.RUnlock()
	if !ok {
		n.stats.Dropped.Add(1)
		return
	}
	// Outbound ACLs evaluate the same rules from this device's side.
	if !acl.allowSelf(n.selfID, packet) {
		n.stats.ACLDenied.Add(1)
		return
	}
	if conn == nil || !conn.Healthy() {
		n.stats.Dropped.Add(1)
		return
	}
	if err := conn.SendPacket(packet); err != nil {
		n.stats.Dropped.Add(1)
		return
	}
	n.stats.TxPackets.Add(1)
	n.stats.TxBytes.Add(int64(len(packet)))
}

// Close shuts the node and its TUN device down.
func (n *Node) Close() {
	if n.closed.CompareAndSwap(false, true) {
		if n.packet != nil {
			n.packet.Close()
		} else {
			_ = n.dev.Close()
		}
	}
	n.mu.Lock()
	old := n.peers
	n.peers = nil
	n.mu.Unlock()
	closePeers(old)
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

// nopLogger silently drops messages (tests).
type nopLogger struct{}

func (nopLogger) Info(string, ...any)  {}
func (nopLogger) Warn(string, ...any)  {}
func (nopLogger) Error(string, ...any) {}

// isTunRetry reports transient TUN read conditions that should be retried.
func isTunRetry(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "timed out") || strings.Contains(s, "i/o timeout") ||
		strings.Contains(s, "no buffer space")
}
