package server

import (
	"bytes"
	"crypto/sha256"
	"io"
	"net"
	"testing"
	"time"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/punch"
	"github.com/gswxy/frp.hk/internal/transport"
	"github.com/gswxy/frp.hk/server/store"
)

type grantRecorder struct {
	transport.Link
	grants []protocol.PeerGrant
}

func (r *grantRecorder) Send(kind protocol.MsgType, payload any) error {
	if kind == protocol.TypePeerGrant {
		r.grants = append(r.grants, *payload.(*protocol.PeerGrant))
	}
	return nil
}

// Exercise the real server bridge with two synthetic device sessions,
// including duplicate halves, an unrelated device and a consumed relay ID.
func TestMeshRelayPairAndTransfer(t *testing.T) {
	s, m := newTestMeshMgr(t)
	s.peers = NewPeerHub(s)
	s.udp = NewUDPPlane(s)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(m.SetEnabled(true))
	must(m.SetParams("", 0, true))
	for _, id := range []string{"a", "b"} {
		must(s.st.CreateDevice(&store.Device{ID: id, Name: id, PubKey: make([]byte, 32)}))
		_, err := m.Join(id)
		must(err)
		s.sessions.Replace(newDeviceSession(&grantRecorder{}, id, 0))
		s.paths.Update(id, &protocol.PathReport{PublicV4: "192.0.2.10:4444"})
	}
	if m.SetRoutes("missing", []string{"192.0.2.0/24"}) == nil ||
		m.SetRoutes("a", []string{"192.0.2.0/24", "192.0.2.0/25"}) == nil {
		t.Fatal("unexpected acceptance of invalid route claim")
	}
	request := func(from, to string) {
		t.Helper()
		body, err := protocol.Marshal(protocol.PeerNegotiate{PeerID: to, Purpose: "mesh"})
		must(err)
		s.peers.HandleNegotiate(s.sessions.Get(from), &protocol.Frame{Body: body})
	}
	request("a", "b")
	request("b", "a")
	var relayID string
	for _, id := range []string{"a", "b"} {
		grants := s.sessions.Get(id).sess.(*grantRecorder).grants
		if len(grants) != 1 || grants[0].Mode != "relay" || len(grants[0].PeerCandidates) != 0 ||
			grants[0].RelayID == "" || (relayID != "" && grants[0].RelayID != relayID) {
			t.Fatalf("expected the same relay-only grant for both devices: %+v", grants)
		}
		relayID = grants[0].RelayID
	}
	reject := func(device, relay string) {
		t.Helper()
		a, b := net.Pipe()
		defer a.Close()
		defer b.Close()
		must(a.SetReadDeadline(time.Now().Add(time.Second)))
		s.peers.AttachRelay(device, relay, b)
		if _, err := a.Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("unexpected attachment result for %s: %v", device, err)
		}
	}
	reject("a", "unknown")
	reject("other", relayID)
	a, left := net.Pipe()
	b, right := net.Pipe()
	defer a.Close()
	defer b.Close()
	must(a.SetDeadline(time.Now().Add(30 * time.Second)))
	must(b.SetDeadline(time.Now().Add(30 * time.Second)))
	s.peers.AttachRelay("a", relayID, left)
	reject("a", relayID)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.peers.AttachRelay("b", relayID, right)
	}()
	const frames = 16000
	want, got := sha256.New(), sha256.New()
	sent := make(chan error, 1)
	go func() {
		packet := make([]byte, 1180)
		for i := range frames {
			packet[0], packet[1], packet[2] = 0x45, byte(i>>8), byte(i)
			want.Write(packet)
			if err := punch.WriteRelayDatagram(a, packet); err != nil {
				sent <- err
				return
			}
		}
		sent <- nil
	}()
	for range frames {
		p, err := punch.ReadRelayDatagram(b)
		must(err)
		got.Write(p)
	}
	must(<-sent)
	if !bytes.Equal(got.Sum(nil), want.Sum(nil)) {
		t.Fatal("relay bridge changed packet bytes")
	}
	t.Logf("relayed %d bytes, SHA-256 %x", frames*1180, got.Sum(nil))
	reject("b", relayID)
	must(m.Leave("a"))
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("active relay remained after a member left")
	}
	for _, id := range []string{"a", "b"} {
		raw, _, err := s.st.LatestConfigSnapshot(id)
		must(err)
		doc, err := config.UnmarshalDocument(raw)
		must(err)
		if (id == "a" && doc.Mesh != nil) || (id == "b" && (doc.Mesh == nil || len(doc.Mesh.Peers) != 0)) {
			t.Fatalf("stale mesh config on %s: %+v", id, doc.Mesh)
		}
	}
	request("a", "b")
	grants := s.sessions.Get("a").sess.(*grantRecorder).grants
	if grants[len(grants)-1].Mode != "deny" {
		t.Fatal("former member obtained a new mesh grant")
	}
}

func TestSTCPDirectRequiresCurrentVisitorPair(t *testing.T) {
	s, _ := newTestMeshMgr(t)
	h := NewPeerHub(s)
	for _, id := range []string{"dev-a", "dev-b"} {
		if err := s.st.CreateDevice(&store.Device{ID: id, Name: id, PubKey: make([]byte, 32)}); err != nil {
			t.Fatal(err)
		}
	}
	app := &store.App{ID: "app-test", Name: "Private", DeviceID: "dev-b", Kind: config.KindSTCP, Enabled: true, LocalAddr: "127.0.0.1:8080", SecretHash: "test-hash"}
	if err := s.st.CreateApp(app); err != nil {
		t.Fatal(err)
	}
	ds := &deviceSession{deviceID: "dev-a"}
	req := protocol.PeerNegotiate{PeerID: app.DeviceID, AppID: app.ID, Purpose: "stcp"}
	v := &store.Visitor{ID: "visit-test", Name: "Visitor", DeviceID: ds.deviceID, LocalPort: 38080, TargetDeviceID: app.DeviceID, TargetAppID: app.ID, SecretHash: app.SecretHash, Enabled: true}
	if err := s.st.CreateVisitor(v); err != nil {
		t.Fatal(err)
	}
	if !h.authorizeSTCP(ds, req) {
		t.Fatal("valid visitor was not authorized")
	}
	for _, tc := range []struct{ target, hash string }{
		{app.DeviceID, ""}, {app.DeviceID, "old-hash"}, {"dev-a", app.SecretHash},
	} {
		v.TargetDeviceID, v.SecretHash = tc.target, tc.hash
		if err := s.st.UpdateVisitor(v); err != nil {
			t.Fatal(err)
		}
		if h.authorizeSTCP(ds, req) {
			t.Fatal("stale or unpaired visitor was authorized")
		}
	}
}
