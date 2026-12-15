package core

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/gswxy/frp.hk/internal/config"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func snapshot(t *testing.T, e *Engine) status {
	t.Helper()
	var s status
	must(t, json.Unmarshal([]byte(e.Status()), &s))
	return s
}

func vpnPacket(src, dst string) []byte {
	b := make([]byte, 72)
	b[0], b[8], b[9] = 0x45, 64, 17
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)))
	copy(b[12:16], net.ParseIP(src).To4())
	copy(b[16:20], net.ParseIP(dst).To4())
	binary.BigEndian.PutUint16(b[20:], 23456)
	binary.BigEndian.PutUint16(b[22:], 12345)
	binary.BigEndian.PutUint16(b[24:], uint16(len(b)-20))
	copy(b[28:], "private packet test")
	var sum uint32
	for i := 0; i < 20; i += 2 {
		sum += uint32(binary.BigEndian.Uint16(b[i:]))
	}
	for sum>>16 != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	binary.BigEndian.PutUint16(b[10:], ^uint16(sum))
	return b
}

func TestPacketBoundaries(t *testing.T) {
	spec := &config.MeshSpec{Enabled: true, VirtualIP: "100.78.0.2", CIDR: "100.78.0.0/16", Peers: []config.MeshPeer{{
		DeviceID: "dev-b", VirtualIP: "100.78.0.3", Routes: []config.MeshRoute{{CIDR: "0.0.0.0/0"}},
	}}}
	p := &packetTunnel{}
	defer p.Close()
	must(t, p.Configure(spec))
	n := p.current.Load()
	if len(n.routes) != 1 || n.routes[0] != "100.78.0.3/32" {
		t.Fatal("inherited an unapproved route")
	}
	out := vpnPacket(spec.VirtualIP, "100.78.0.3")
	in := vpnPacket("100.78.0.3", spec.VirtualIP)
	bad := bytes.Clone(out)
	bad[6] = 0x20
	for _, pkt := range [][]byte{nil, out[:20], in, bad, vpnPacket(spec.VirtualIP, "192.0.2.3"), vpnPacket("100.78.0.4", "100.78.0.3")} {
		if !errors.Is(p.enqueue(pkt), errInvalidPacket) {
			t.Fatal("invalid or out-of-scope packet accepted")
		}
	}
	if p.Inbound("dev-b", out) || p.Inbound("other", in) {
		t.Fatal("source identity or direction was ignored")
	}
	for range queueDepth {
		must(t, p.enqueue(out))
		if !p.Inbound("dev-b", in) {
			t.Fatal("packet dropped before queue filled")
		}
	}
	if p.enqueue(out) != errQueueFull || p.Inbound("dev-b", in) {
		t.Fatal("unbounded queue")
	}
	out[0], in[0] = 0, 0
	if (<-n.in)[0] != 0x45 || p.Outbound(nil)[0] != 0x45 {
		t.Fatal("caller-owned buffer retained")
	}
	must(t, p.Configure(spec))
	if len(p.current.Load().in) != 0 || len(p.current.Load().out) != 0 {
		t.Fatal("old packets crossed a configuration change")
	}
	select {
	case <-n.done:
	default:
		t.Fatal("retired queue not closed")
	}
	done := make(chan []byte, 1)
	go func() { done <- p.Outbound(nil) }()
	p.Close()
	select {
	case packet := <-done:
		if packet != nil {
			t.Fatal("closed queue returned a packet")
		}
	case <-time.After(time.Second):
		t.Fatal("read did not wake on close")
	}
	for _, cidr := range []string{"0.0.0.0/0", "::/0", "192.0.2.0/24"} {
		spec.CIDR = cidr
		if p.Configure(spec) == nil {
			t.Fatalf("accepted invalid mesh %q", cidr)
		}
	}
	spec.CIDR = "100.78.0.0/16"
	p.setServer("100.78.0.3:7100")
	if p.Configure(spec) == nil {
		t.Fatal("accepted a peer route intercepting the control plane")
	}
}

func TestCancelEnrollment(t *testing.T) {
	e, err := New(t.TempDir())
	must(t, err)
	defer e.Close()
	if e.Start() == nil || e.Enroll("127.0.0.1:1", "unused", "", "test") == nil {
		t.Fatal("missing identity or fingerprint accepted")
	}
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	must(t, err)
	defer ln.Close()
	must(t, ln.SetDeadline(time.Now().Add(3*time.Second)))
	done := make(chan error, 1)
	go func() { done <- e.Enroll(ln.Addr().String(), "unused", strings.Repeat("a", 64), "test") }()
	c, err := ln.Accept()
	must(t, err)
	defer c.Close()
	go e.Stop()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled enrollment succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("TLS handshake blocked cancellation")
	}
	e.Close()
	if e.Start() != errClosed || snapshot(t, e).Running {
		t.Fatal("closed engine restarted")
	}
}
