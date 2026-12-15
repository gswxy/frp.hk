package natprobe

import (
	"net"
	"strconv"
	"testing"
	"time"
)

// TestClassify covers the NAT decision table with pure inputs.
func TestClassify(t *testing.T) {
	cases := []struct {
		name          string
		m1, m2, local string
		coneEcho      bool
		want          string
	}{
		{"public identity", "203.0.113.5:5000", "203.0.113.5:5000", "203.0.113.5:5000", false, NATPublic},
		{"symmetric mapping", "198.51.100.9:40001", "198.51.100.9:40777", "192.168.1.5:5000", false, NATSymmetric},
		{"full cone", "198.51.100.9:40001", "198.51.100.9:40001", "192.168.1.5:5000", true, NATFullCone},
		{"port restricted", "198.51.100.9:40001", "198.51.100.9:40001", "192.168.1.5:5000", false, NATPortRestricted},
		{"single probe fallback", "198.51.100.9:40001", "", "192.168.1.5:5000", false, NATPortRestricted},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := classify(c.m1, c.m2, c.local, c.coneEcho); got != c.want {
				t.Fatalf("classify(%q,%q,%q,%v) = %q, want %q", c.m1, c.m2, c.local, c.coneEcho, got, c.want)
			}
		})
	}
}

// TestServerBindingRoundTrip checks the STUN responder against the client
// request path: on loopback the mapping is the identity.
func TestServerBindingRoundTrip(t *testing.T) {
	srv := NewServer(nil)
	p1, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer p1.Close()
	go serve(srv, p1)

	sock, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer sock.Close()
	mapped, err := binding(sock, p1.LocalAddr().(*net.UDPAddr), "dev-test")
	if err != nil {
		t.Fatal(err)
	}
	local := sock.LocalAddr().String()
	if hostOf(mapped) != hostOf(local) || portOf(mapped) != portOf(local) {
		t.Fatalf("mapped %s != local %s on loopback", mapped, local)
	}
	if obs, ok := srv.Observed("dev-test"); !ok || hostOf(obs) != hostOf(local) {
		t.Fatalf("observation missing or wrong: %v %v", obs, ok)
	}
	// Bogus device ids must not be recorded.
	srv.Forget("dev-test")
	if _, ok := srv.Observed("dev-test"); ok {
		t.Fatal("expected observation to be forgotten")
	}
}

// TestProbeClassificationLoopback runs the full probe against a loopback
// fake server and expects the public classification.
func TestProbeClassificationLoopback(t *testing.T) {
	srv := NewServer(nil)
	p1 := listenLoopback(t)
	defer p1.Close()
	p2 := listenLoopback(t)
	defer p2.Close()
	coneLn := listenLoopback(t)
	defer coneLn.Close()

	go serve(srv, p1)
	go serve(srv, p2)
	go drain(coneLn)

	res, err := Probe("dev-test",
		p1.LocalAddr().(*net.UDPAddr),
		p2.LocalAddr().(*net.UDPAddr),
		coneLn.LocalAddr().(*net.UDPAddr),
		4*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if res.NATClass != NATPublic {
		t.Fatalf("loopback classification = %q, want public", res.NATClass)
	}
	if !res.HasV4 || len(res.Candidates) == 0 {
		t.Fatalf("incomplete result: %+v", res)
	}
}

func serve(srv *Server, ln *net.UDPConn) {
	buf := make([]byte, 2048)
	for {
		n, from, err := ln.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if resp, handled := srv.HandlePacket(buf[:n], from); handled && resp != nil {
			_, _ = ln.WriteToUDP(resp, from)
		}
	}
}

func drain(ln *net.UDPConn) {
	buf := make([]byte, 512)
	for {
		if _, _, err := ln.ReadFromUDP(buf); err != nil {
			return
		}
	}
}

func listenLoopback(t *testing.T) *net.UDPConn {
	t.Helper()
	ln, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

func TestObservationBudget(t *testing.T) {
	s := NewServer(nil)
	now := time.Now()
	for i := 0; i <= maxObservations; i++ {
		s.record(strconv.Itoa(i), "first", now)
	}
	if len(s.observed) != maxObservations {
		t.Fatal("unbounded observations")
	}
	s.record("0", "second", now)
	if a, ok := s.Observed("0"); !ok || a != "second" {
		t.Fatal("failed to refresh at capacity")
	}
	s.record("new", "third", now.Add(13*time.Minute))
	if len(s.observed) != 1 {
		t.Fatal("stale entries not released")
	}
	s.record("old", "fourth", now.Add(-13*time.Minute))
	if _, ok := s.Observed("old"); ok {
		t.Fatal("expired observation used")
	}
}
