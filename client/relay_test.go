package client

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/punch"
	"github.com/gswxy/frp.hk/internal/transport"
	"github.com/xtaci/smux/v2"
)

// A single smux Write may be split at a frame or flow-control boundary.
// Force that split and interleave keepalives while sending 17+ MiB. This
// exercises stream framing on loopback, independently of TUN privileges.
func TestMeshRelayConcurrentBulk(t *testing.T) {
	rawA, rawB := net.Pipe()
	defer rawA.Close()
	defer rawB.Close()
	cfg := transport.MuxConfig()
	cfg.MaxFrameSize = 1024
	up, err := smux.Client(rawA, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	down, err := smux.Server(rawB, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer down.Close()
	tx, err := up.OpenStream()
	if err != nil {
		t.Fatal(err)
	}
	rx, err := down.AcceptStream()
	if err != nil {
		t.Fatal(err)
	}
	if err := rx.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	link := &peerLink{relay: tx, mode: "relay"}
	link.state.Store("fallback")
	const packets, probes, size = 16000, 2000, 1180
	want, got := sha256.New(), sha256.New()
	done := make(chan error, 2)
	go func() {
		packet := bytes.Repeat([]byte{0x45}, size)
		for i := range packets {
			binary.BigEndian.PutUint32(packet[1:5], uint32(i))
			want.Write(packet)
			if err := link.SendPacket(packet); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	go func() {
		for i := range probes {
			keepalive := binary.BigEndian.AppendUint64([]byte{1}, uint64(i))
			if err := link.writeRelay(keepalive); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	var data, ping int
	for range packets + probes {
		p, err := punch.ReadRelayDatagram(rx)
		if err != nil {
			t.Fatalf("after %d data and %d pings: %v", data, ping, err)
		}
		switch {
		case len(p) == size && p[0] == 0x45:
			data++
			got.Write(p)
		case len(p) == 9 && p[0] == 1 && binary.BigEndian.Uint64(p[1:]) == uint64(ping):
			ping++
		default:
			t.Fatalf("misframed packet after %d data and %d pings: len=%d", data, ping, len(p))
		}
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if data != packets || ping != probes || !bytes.Equal(want.Sum(nil), got.Sum(nil)) {
		t.Fatalf("data=%d pings=%d want %x got %x", data, ping, want.Sum(nil), got.Sum(nil))
	}
	t.Logf("%d bytes, %d keepalives, SHA-256 %x", data*size, ping, got.Sum(nil))
}

type shortRelayWriter struct {
	net.Conn
	writes int
	closed bool
}

func (w *shortRelayWriter) Write(p []byte) (int, error) {
	w.writes++
	return len(p) - 1, nil
}
func (w *shortRelayWriter) Close() error                     { w.closed = true; return nil }
func (w *shortRelayWriter) SetWriteDeadline(time.Time) error { return nil }

func TestMeshRelayRetiresPartialWriter(t *testing.T) {
	w := &shortRelayWriter{}
	l := &peerLink{relay: w, mode: "relay"}
	l.state.Store("fallback")
	if err := l.SendPacket([]byte{0x45}); err != io.ErrShortWrite || !w.closed || l.Healthy() {
		t.Fatalf("partial write left a broken link active: %v", err)
	}
	if err := l.SendPacket([]byte{1}); err != io.ErrClosedPipe || w.writes != 1 || l.bytesOut.Load() != 0 {
		t.Fatalf("packet appended to a partial frame: %v", err)
	}
}

func TestSTCPDirectBoundToActiveGrant(t *testing.T) {
	m := newPeerManager(&Client{})
	h := stcpStreamHeader{Sender: "dev-b", App: "private"}
	l := &peerLink{linkKey: linkKey{h.Sender, "stcp", h.App}, expires: time.Now().Add(time.Minute), mode: "direct"}
	l.state.Store("up")
	m.links[l.linkKey] = l
	if !m.authorizeInbound(l, h) {
		t.Fatal("current grant rejected")
	}
	if m.authorizeInbound(l, stcpStreamHeader{Sender: h.Sender, App: "other"}) ||
		m.authorizeInbound(l, stcpStreamHeader{Sender: "other", App: h.App}) {
		t.Fatal("accepted a different application or sender")
	}
	replacement := &peerLink{linkKey: l.linkKey, expires: time.Now().Add(-time.Minute)}
	replacement.state.Store("up")
	m.links[l.linkKey] = replacement
	if m.authorizeInbound(l, h) || m.authorizeInbound(replacement, h) {
		t.Fatal("accepted a superseded or expired grant")
	}
	m.linkDown(l, "old reader exited")
	if m.links[l.linkKey] != replacement {
		t.Fatal("old reader removed a newer link")
	}
}

func TestSTCPDirectRejectsPublicApp(t *testing.T) {
	c := &Client{active: map[string]*appRuntime{
		"public": {spec: config.AppSpec{Kind: config.KindTCP}},
	}}
	client, provider := net.Pipe()
	defer client.Close()
	defer provider.Close()
	if err := client.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	go c.serveSTCPDirect("public", provider)
	if _, err := client.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("public app reached direct handler: %v", err)
	}
}
