package mesh

import (
	"net"
	"testing"

	"github.com/gswxy/frp.hk/internal/config"
)

// tcpPacket builds a minimal TCP packet with the given dst IP/port.
func tcpPacket(dst string, port int) []byte {
	pkt := make([]byte, 40)
	pkt[0] = 0x45 // IPv4, hlen 20
	copy(pkt[16:20], []byte{dstBytes(dst)[0], dstBytes(dst)[1], dstBytes(dst)[2], dstBytes(dst)[3]})
	pkt[9] = 6 // TCP
	off := 20
	pkt[off+2] = byte(port >> 8)
	pkt[off+3] = byte(port)
	return pkt
}

func dstBytes(ip string) [4]byte {
	switch ip {
	case "10.1.0.2":
		return [4]byte{10, 1, 0, 2}
	case "10.9.9.9":
		return [4]byte{10, 9, 9, 9}
	default:
		return [4]byte{192, 168, 0, 1}
	}
}

func TestACLDefaultAllow(t *testing.T) {
	s := compileACLs(nil)
	if !s.allow("dev-a", tcpPacket("10.1.0.2", 443)) {
		t.Fatal("default policy must be allow")
	}
}

func TestACLDenyCIDR(t *testing.T) {
	s := compileACLs([]config.MeshACLRule{
		{DestCIDR: "10.9.0.0/16", Action: "deny"},
	})
	if s.allow("dev-a", tcpPacket("10.9.9.9", 80)) {
		t.Fatal("denied CIDR must block")
	}
	if !s.allow("dev-a", tcpPacket("10.1.0.2", 80)) {
		t.Fatal("unaffected destination must pass")
	}
}

func TestACLDenyPeerPort(t *testing.T) {
	s := compileACLs([]config.MeshACLRule{
		{SourcePeer: "dev-b", Port: 22, Action: "deny"},
	})
	if s.allow("dev-b", tcpPacket("10.1.0.2", 22)) {
		t.Fatal("peer+port deny must block")
	}
	if !s.allow("dev-b", tcpPacket("10.1.0.2", 80)) {
		t.Fatal("other ports pass")
	}
	if !s.allow("dev-c", tcpPacket("10.1.0.2", 22)) {
		t.Fatal("other peers unaffected")
	}
}

func TestACLAllowOverridesDenyForSpecificPeer(t *testing.T) {
	// Deny everyone, allow dev-b explicitly (later rule wins for its match).
	s := compileACLs([]config.MeshACLRule{
		{DestCIDR: "10.1.0.0/24", Action: "deny"},
		{SourcePeer: "dev-b", DestCIDR: "10.1.0.0/24", Action: "allow"},
	})
	if s.allow("dev-a", tcpPacket("10.1.0.2", 80)) {
		t.Fatal("dev-a must be denied")
	}
	if !s.allow("dev-b", tcpPacket("10.1.0.2", 80)) {
		t.Fatal("dev-b must be allowed")
	}
}

func TestRouteTableLongestPrefix(t *testing.T) {
	rt := newRouteTable()
	rt.addSubnet("dev-gw", "192.168.0.0/16")
	rt.addSubnet("dev-gw2", "192.168.1.0/24")
	rt.addPeer("dev-a", "100.78.0.5")
	if p, ok := rt.lookup(parseIP("192.168.1.7")); !ok || p != "dev-gw2" {
		t.Fatalf("longest prefix: %v %v", p, ok)
	}
	if p, ok := rt.lookup(parseIP("192.168.7.7")); !ok || p != "dev-gw" {
		t.Fatalf("wider prefix: %v %v", p, ok)
	}
	if p, ok := rt.lookup(parseIP("100.78.0.5")); !ok || p != "dev-a" {
		t.Fatalf("host route: %v %v", p, ok)
	}
	if _, ok := rt.lookup(parseIP("8.8.8.8")); ok {
		t.Fatal("unknown destination must not match")
	}
}

func parseIP(s string) net.IP { return net.ParseIP(s) }
