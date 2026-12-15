package punch

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"testing"
	"time"
)

// TestExchangeLoopback performs a REAL hole-punch exchange between two
// fake devices on loopback: signed packets, both roles, QUIC handshake
// with mutual device-key pinning, then stream + datagram traffic.
func TestExchangeLoopback(t *testing.T) {
	pubA, privA, _ := ed25519.GenerateKey(rand.Reader)
	pubB, privB, _ := ed25519.GenerateKey(rand.Reader)

	sockA, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer sockA.Close()
	sockB, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer sockB.Close()

	addrB := sockB.LocalAddr().String()
	addrA := sockA.LocalAddr().String()

	// Deterministic roles: smaller ID dials.
	idA, idB := "dev-aaa", "dev-bbb"
	var resA, resB *Result
	var errA, errB error
	done := make(chan struct{})

	go func() {
		resB, errB = Exchange(context.Background(), sockB, idB, privB, Params{
			GrantID:   "g-test",
			PeerID:    idA,
			PeerKey:   pubA,
			Targets:   []string{addrA},
			Initiator: false,
		}, 8*time.Second)
		done <- struct{}{}
	}()
	resA, errA = Exchange(context.Background(), sockA, idA, privA, Params{
		GrantID:   "g-test",
		PeerID:    idB,
		PeerKey:   pubB,
		Targets:   []string{addrB},
		Initiator: true, // dev-aaa < dev-bbb
	}, 8*time.Second)
	if errA != nil {
		t.Fatalf("initiator exchange: %v", errA)
	}
	<-done
	if errB != nil {
		t.Fatalf("responder exchange: %v", errB)
	}
	defer resA.Conn.CloseWithError(0, "")
	defer resB.Conn.CloseWithError(0, "")

	// Peer key pinning must have matched: connection state exposes the
	// self-signed cert whose key is the device identity key.
	keyA, ok := PeerKeyFromState(resB.Conn.ConnectionState())
	if !ok || !keyA.Equal(pubA) {
		t.Fatalf("responder did not pin initiator key: %v %v", keyA, ok)
	}

	// Stream traffic initiator → responder.
	go func() {
		stream, err := resA.Conn.OpenStreamSync(context.Background())
		if err != nil {
			return
		}
		_, _ = stream.Write([]byte("hello over the direct path"))
		_ = stream.Close()
	}()
	{
		stream, err := resB.Conn.AcceptStream(context.Background())
		if err != nil {
			t.Fatalf("accept stream: %v", err)
		}
		got, err := io.ReadAll(stream)
		if err != nil {
			t.Fatalf("read stream: %v", err)
		}
		if string(got) != "hello over the direct path" {
			t.Fatalf("stream payload %q", got)
		}
	}

	// Datagram traffic responder → initiator (mesh packets).
	if err := resB.Conn.SendDatagram([]byte("meshpkt")); err != nil {
		t.Fatalf("send datagram: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	pkt, err := resA.Conn.ReceiveDatagram(ctx)
	if err != nil {
		t.Fatalf("receive datagram: %v", err)
	}
	if string(pkt) != "meshpkt" {
		t.Fatalf("datagram payload %q", pkt)
	}
}

// TestVerifyPacketRejectsForgery ensures punch packets from the wrong key
// never pass verification.
func TestVerifyPacketRejectsForgery(t *testing.T) {
	pubA, privA, _ := ed25519.GenerateKey(rand.Reader)
	_, privEvil, _ := ed25519.GenerateKey(rand.Reader)
	pkt := buildPacket(pktPunch, "dev-a", "g-1", make([]byte, 16), privEvil)
	if _, _, _, err := verifyPacket(pkt, pubA); err == nil {
		t.Fatal("forged packet accepted")
	}
	pktOK := buildPacket(pktPunch, "dev-a", "g-1", make([]byte, 16), privA)
	if _, _, _, err := verifyPacket(pktOK, pubA); err != nil {
		t.Fatalf("legit packet rejected: %v", err)
	}
	// Tampering breaks the signature.
	tampered := append([]byte(nil), pktOK...)
	tampered[9] ^= 0xff
	if _, _, _, err := verifyPacket(tampered, pubA); err == nil {
		t.Fatal("tampered packet accepted")
	}
}

// TestRelayDatagramFraming covers the fallback framing.
func TestRelayDatagramFraming(t *testing.T) {
	var buf bytes.Buffer
	payloads := [][]byte{bytes.Repeat([]byte{0xAB}, 3), bytes.Repeat([]byte{0x01}, 2000)}
	for _, p := range payloads {
		if err := WriteRelayDatagram(&buf, p); err != nil {
			t.Fatal(err)
		}
	}
	r := bytes.NewReader(buf.Bytes())
	for _, want := range payloads {
		got, err := ReadRelayDatagram(r)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("datagram mismatch: %d bytes vs %d", len(got), len(want))
		}
	}
}

func TestVerifyPeerTLSRequiresGrantedKey(t *testing.T) {
	keyA, privA, _ := ed25519.GenerateKey(rand.Reader)
	keyB, privB, _ := ed25519.GenerateKey(rand.Reader)
	a, err := peerTLS(privA, keyB)
	if err != nil {
		t.Fatal(err)
	}
	b, err := peerTLS(privB, keyA)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.VerifyPeerCertificate(a.Certificates[0].Certificate, nil); err != nil {
		t.Fatal(err)
	}
	if b.VerifyPeerCertificate(b.Certificates[0].Certificate, nil) == nil ||
		b.VerifyPeerCertificate(nil, nil) == nil {
		t.Fatal("accepted a certificate outside the grant")
	}
}
