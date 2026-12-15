package mesh

import (
	"sync/atomic"
	"testing"

	"github.com/gswxy/frp.hk/internal/config"
)

type testPeer struct {
	path   string
	closed atomic.Bool
	sent   atomic.Int64
}

func (c *testPeer) Healthy() bool           { return !c.closed.Load() }
func (c *testPeer) Path() string            { return c.path }
func (c *testPeer) SendPacket([]byte) error { c.sent.Add(1); return nil }
func (c *testPeer) Close() error            { c.closed.Store(true); return nil }

func TestMeshPeerReplacementAndRevocation(t *testing.T) {
	n := &Node{selfID: "dev-a", log: nopLogger{}}
	cfg := config.MeshSpec{Enabled: true, NetworkID: "net",
		Peers: []config.MeshPeer{{DeviceID: "dev-b", VirtualIP: "10.1.0.2"}},
		ACLs:  []config.MeshACLRule{{SourcePeer: "dev-a", Port: 22, Action: "deny"}},
	}
	n.Configure(&cfg)
	direct := &testPeer{path: "direct"}
	n.SetPeerConn("dev-b", direct)
	n.routeOutbound(tcpPacket("10.1.0.2", 22))
	if direct.sent.Load() != 0 || n.stats.ACLDenied.Load() != 1 {
		t.Fatal("outbound ACL did not use the local device ID")
	}
	forced := cfg
	forced.RelayOnly = true
	n.Configure(&forced)
	late := &testPeer{path: "direct"}
	n.SetPeerConn("dev-b", late)
	if direct.Healthy() || late.Healthy() {
		t.Fatal("forced relay accepted a direct path")
	}
	relay := &testPeer{path: "relay"}
	n.SetPeerConn("dev-b", relay)
	n.PeerLinkDown("dev-b", direct)
	n.Inject("dev-b", direct, tcpPacket("10.1.0.2", 80))
	n.routeOutbound(tcpPacket("10.1.0.2", 80))
	if relay.sent.Load() != 1 || n.stats.ACLDenied.Load() != 2 {
		t.Fatal("stale path received traffic or removed its replacement")
	}
	n.Configure(&config.MeshSpec{Enabled: true})
	stale := &testPeer{path: "relay"}
	n.SetPeerConn("dev-b", stale)
	if stale.Healthy() || relay.Healthy() || n.HasPeer("dev-b") {
		t.Fatal("removed peer retained a path")
	}
}

func TestMeshConcurrentConfigureAndRoute(t *testing.T) {
	n := &Node{selfID: "dev-a", log: nopLogger{}}
	cfg := &config.MeshSpec{Enabled: true, Peers: []config.MeshPeer{{DeviceID: "dev-b", VirtualIP: "10.1.0.2"}}}
	n.Configure(cfg)
	p := &testPeer{path: "relay"}
	n.SetPeerConn("dev-b", p)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 1000 {
			n.Configure(cfg)
		}
	}()
	packet := tcpPacket("10.1.0.2", 80)
	for range 1000 {
		n.routeOutbound(packet)
	}
	<-done
	if p.sent.Load() != 1000 || !p.Healthy() {
		t.Fatal("config refresh interrupted an unchanged path")
	}
}
