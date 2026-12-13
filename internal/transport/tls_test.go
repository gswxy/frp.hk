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

func TestClientPinning(t *testing.T) {
	certPEM, keyPEM, fp, err := GenerateSelfSigned("test-server")
	if err != nil {
		t.Fatal(err)
	}
	cert, err := LoadCert(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	in, out := net.Pipe()
	serverConn := tls.Server(out, ServerTLSConfig(cert))
	clientCfg, err := ClientTLSConfig(fp)
	if err != nil {
		t.Fatal(err)
	}
	clientConn := tls.Client(in, clientCfg)
	errCh := make(chan error, 1)
	go func() { _, err := serverConn.Write([]byte("x")); errCh <- err }()
	go func() { _ = serverConn.Handshake() }()
	buf := make([]byte, 1)
	if _, err := clientConn.Read(buf); err != nil {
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
	otherPEM, _, otherFP, err := GenerateSelfSigned("other")
	if err != nil {
		t.Fatal(err)
	}
	_ = otherPEM
	in, out := net.Pipe()
	serverConn := tls.Server(out, ServerTLSConfig(cert))
	clientCfg, err := ClientTLSConfig(otherFP)
	if err != nil {
		t.Fatal(err)
	}
	clientConn := tls.Client(in, clientCfg)
	go func() { _ = serverConn.Handshake() }()
	err = clientConn.Handshake()
	if err == nil {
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
