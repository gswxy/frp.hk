package core

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net/netip"
	"sort"
	"sync/atomic"

	"github.com/gswxy/frp.hk/internal/config"
)

const queueDepth = 128

var (
	carrierRange     = netip.MustParsePrefix("100.64.0.0/10")
	errRoute         = errors.New("mobile: only private IPv4 mesh peers are permitted")
	errInvalidPacket = errors.New("mobile: invalid or unauthorized IPv4 packet")
	errQueueFull     = errors.New("mobile: packet queue full")
)

type packetTunnel struct {
	server   netip.Addr
	current  atomic.Pointer[network]
	dropped  atomic.Int64
	rejected atomic.Bool
}

// A new configuration gets fresh queues. Closing done retires the old
// network without closing a channel another goroutine might still send on.
type network struct {
	local   netip.Addr
	cidr    string
	mtu     int
	peers   map[netip.Addr]string
	routes  []string
	in, out chan []byte
	done    chan struct{}
}

func (p *packetTunnel) Configure(spec *config.MeshSpec) error {
	local, err := netip.ParseAddr(spec.VirtualIP)
	prefix, prefixErr := netip.ParsePrefix(spec.CIDR)
	allowed := func(ip netip.Addr) bool {
		return ip.Is4() && ip != p.server && prefix.Contains(ip) && (ip.IsPrivate() || carrierRange.Contains(ip))
	}
	if err != nil || prefixErr != nil || prefix.Bits() <= 0 || !allowed(local) {
		p.rejected.Store(true)
		return errRoute
	}
	n := &network{local: local, cidr: prefix.Masked().String(), mtu: spec.MTU, peers: make(map[netip.Addr]string),
		routes: []string{}, in: make(chan []byte, queueDepth), out: make(chan []byte, queueDepth), done: make(chan struct{})}
	if n.mtu == 0 {
		n.mtu = config.DefaultMeshMTU()
	}
	for _, peer := range spec.Peers {
		ip, err := netip.ParseAddr(peer.VirtualIP)
		if err != nil || !allowed(ip) || ip == n.local || n.peers[ip] != "" {
			p.rejected.Store(true)
			return errRoute
		}
		// Per-host routes only. Never install a peer's advertised LAN
		// prefix, a default route or DNS settings from the control server.
		n.peers[ip] = peer.DeviceID
		n.routes = append(n.routes, ip.String()+"/32")
	}
	sort.Strings(n.routes)
	p.rejected.Store(false)
	if old := p.current.Swap(n); old != nil {
		close(old.done)
	}
	return nil
}

func (p *packetTunnel) Close() {
	if old := p.current.Swap(nil); old != nil {
		close(old.done)
	}
}

// validate checks the local and remote addresses in both directions.
// Reject fragments and IP options so they cannot evade the port ACL.
func (n *network) validate(packet []byte, from string) bool {
	if len(packet) < 20 || len(packet) > n.mtu || packet[0] != 0x45 ||
		int(binary.BigEndian.Uint16(packet[2:4])) != len(packet) || binary.BigEndian.Uint16(packet[6:8])&0xbfff != 0 {
		return false
	}
	src := netip.AddrFrom4([4]byte(packet[12:16]))
	dst := netip.AddrFrom4([4]byte(packet[16:20]))
	if from == "" {
		return src == n.local && n.peers[dst] != ""
	}
	return dst == n.local && n.peers[src] == from
}

func (p *packetTunnel) enqueue(packet []byte) error {
	n := p.current.Load()
	if n == nil {
		return errStopped
	}
	if !n.validate(packet, "") {
		p.dropped.Add(1)
		return errInvalidPacket
	}
	select {
	case n.out <- bytes.Clone(packet):
		return nil
	default:
		p.dropped.Add(1)
		return errQueueFull
	}
}

func (p *packetTunnel) Outbound(stop <-chan struct{}) []byte {
	for {
		n := p.current.Load()
		if n == nil {
			return nil
		}
		select {
		case <-stop:
			return nil
		case <-n.done:
			continue
		case packet := <-n.out:
			if n == p.current.Load() {
				return packet
			}
		}
	}
}

// Inbound is called after the authenticated peer and mesh ACL checks.
// The mesh node counts rejections and queue overflow in its drop counter.
func (p *packetTunnel) Inbound(peerID string, packet []byte) bool {
	n := p.current.Load()
	if n == nil || peerID == "" || !n.validate(packet, peerID) {
		return false
	}
	select {
	case n.in <- bytes.Clone(packet):
		return true
	default:
		return false
	}
}
