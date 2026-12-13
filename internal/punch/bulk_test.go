package punch

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"net"
	"testing"
	"time"
)

// TestBulkStreamDirect pushes 64MB through a punched QUIC stream (echo)
// and verifies SHA-256 integrity of the round trip.
func TestBulkStreamDirect(t *testing.T) {
	pubA, privA, _ := ed25519.GenerateKey(rand.Reader)
	pubB, privB, _ := ed25519.GenerateKey(rand.Reader)
	sockA, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer sockA.Close()
	sockB, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer sockB.Close()

	result := make(chan []byte, 1)
	go func() {
		res, err := Exchange(context.Background(), sockB, "dev-b", privB, Params{
			GrantID: "g", PeerID: "dev-a", PeerKey: pubA,
			Targets: []string{sockA.LocalAddr().String()}, Initiator: false,
		}, 8*time.Second)
		if err != nil {
			return
		}
		stream, err := res.Conn.AcceptStream(context.Background())
		if err != nil {
			return
		}
		h := sha256.New()
		_, _ = io.Copy(io.MultiWriter(h, stream), stream)
		result <- h.Sum(nil)
		_ = stream.Close()
	}()

	res, err := Exchange(context.Background(), sockA, "dev-a", privA, Params{
		GrantID: "g", PeerID: "dev-b", PeerKey: pubB,
		Targets: []string{sockB.LocalAddr().String()}, Initiator: true,
	}, 8*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := res.Conn.OpenStreamSync(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	const total = 64 << 20
	chunk := make([]byte, 256*1024)
	want := sha256.New()
	go func() {
		defer stream.Close() // FIN after upload
		sent := 0
		for sent < total {
			if _, err := stream.Write(chunk); err != nil {
				return
			}
			want.Write(chunk)
			sent += len(chunk)
		}
	}()
	h := sha256.New()
	if _, err := io.Copy(h, stream); err != nil {
		t.Fatalf("echo read: %v", err)
	}
	remoteSum := <-result
	if string(remoteSum) != string(h.Sum(nil)) || string(h.Sum(nil)) != string(want.Sum(nil)) {
		t.Fatalf("sha mismatch: local=%x echoed=%x remote=%x", want.Sum(nil), h.Sum(nil), remoteSum)
	}
}
