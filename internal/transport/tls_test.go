package transport

import (
	"crypto/tls"
	"net"
	"testing"
)

func TestGenerateSelfSigned(t *testing.T) {
	certPEM, keyPEM, fp, err := GenerateSelfSigned("test-server")
	if err != nil {
		t.Fatal(err)
	}
	if len(fp) != 64 {
		t.Fatalf("fingerprint length = %d, want 64 hex chars", len(fp))
	}
	cert, err := LoadCert(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	if FingerprintDER(cert.Certificate[0]) != fp {
		t.Fatal("fingerprint does not match loaded certificate")
	}
}

// pinnedPair connects a real loopback TCP pair so TLS record writes never
// deadlock the way they can on the fully synchronous net.Pipe.
func pinnedPair(t *testing.T, cert *tls.Certificate, fingerprintHex string) (client *tls.Conn, done func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		conn *tls.Conn
		err  error
	}
	got := make(chan result, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			got <- result{err: err}
			return
		}
		sc := tls.Server(c, ServerTLSConfig(cert))
		err = sc.Handshake()
		got <- result{conn: sc, err: err}
	}()
	cfg, err := ClientTLSConfig(fingerprintHex)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	client = tls.Client(raw, cfg)
	done = func() {
		_ = ln.Close()
		// Drain the accept goroutine so it cannot outlive the test.
		go func() {
			if r := <-got; r.conn != nil {
				_ = r.conn.Close()
			}
		}()
	}
	return client, done
}

func TestClientPinning(t *testing.T) {
	certPEM, keyPEM, fp, err := GenerateSelfSigned("test-server")
	if err != nil {
		t.Fatal(err)
	}
	cert, err := LoadCert(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	client, done := pinnedPair(t, cert, fp)
	defer done()
	if err := client.Handshake(); err != nil {
		t.Fatalf("pinned handshake failed: %v", err)
	}
}

func TestClientRejectsWrongFingerprint(t *testing.T) {
	certPEM, keyPEM, _, err := GenerateSelfSigned("test-server")
	if err != nil {
		t.Fatal(err)
	}
	cert, err := LoadCert(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	_, _, otherFP, err := GenerateSelfSigned("other")
	if err != nil {
		t.Fatal(err)
	}
	client, done := pinnedPair(t, cert, otherFP)
	defer done()
	if err := client.Handshake(); err == nil {
		t.Fatal("handshake must fail on fingerprint mismatch")
	}
}

func TestBadFingerprintFormat(t *testing.T) {
	if _, err := ClientTLSConfig("nothex"); err == nil {
		t.Fatal("non-hex fingerprint accepted")
	}
	if _, err := ClientTLSConfig("abcd"); err == nil {
		t.Fatal("short fingerprint accepted")
	}
}
