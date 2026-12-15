package transport

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/quic-go/quic-go"
)

// A control message needs two writes (header and body). Exercise competing
// senders over a pinned loopback QUIC connection with multi-packet bodies.
func TestQuicConcurrentSend(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	certPEM, keyPEM, fp, err := GenerateSelfSigned("loopback")
	must(err)
	cert, err := LoadCert(certPEM, keyPEM)
	must(err)
	tlsCfg := ServerTLSConfig(cert)
	tlsCfg.NextProtos = []string{QuicALPN}
	ln, err := quic.ListenAddr("127.0.0.1:0", tlsCfg, nil)
	must(err)
	defer ln.Close()
	cfg, err := ClientTLSConfig(fp)
	must(err)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	tx, err := DialQuic(ctx, ln.Addr().String(), cfg)
	must(err)
	defer tx.Close()
	session, err := ln.Accept(ctx)
	must(err)
	rx := AcceptQuic(session)
	defer rx.Close()
	const workers, count = 4, 64
	body := strings.Repeat("a", 8192)
	type message struct {
		ID   int
		Body string
	}
	done := make(chan error, workers)
	for w := range workers {
		go func() {
			for i := range count {
				if err := tx.Send(protocol.TypePeerState, message{w*count + i, body}); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
	}
	stop := context.AfterFunc(ctx, func() { _ = rx.Close() })
	defer stop()
	stream, err := rx.AcceptControl()
	must(err)
	must(stream.SetReadDeadline(time.Now().Add(10 * time.Second)))
	seen := make(map[int]bool)
	for range workers * count {
		f, err := rx.Recv()
		must(err)
		var m message
		must(protocol.Unmarshal(f.Body, &m))
		if f.Type != protocol.TypePeerState || seen[m.ID] || m.ID < 0 || m.ID >= workers*count || m.Body != body {
			t.Fatalf("corrupt or duplicate control message %d", m.ID)
		}
		seen[m.ID] = true
	}
	for range workers {
		must(<-done)
	}
}
