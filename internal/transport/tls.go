// Package transport provides the TLS transport used between clients and
// the server, plus the multiplexed session wrapper built on top of it.
package transport

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"time"
)

// GenerateSelfSigned creates the server identity certificate used to
// protect the control and data plane. Clients pin the certificate
// fingerprint after enrollment, which gives them strong server
// authentication without requiring users to operate a CA.
func GenerateSelfSigned(commonName string) (certPEM, keyPEM []byte, fingerprint string, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, "", err
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return nil, nil, "", err
	}
	tmpl := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: commonName},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		// Only ever presented to enrolled devices that pin the fingerprint;
		// the SAN list keeps diagnostic TLS tooling usable.
		DNSNames: []string{"frphk-server", "localhost"},
		IPAddresses: []net.IP{
			net.ParseIP("127.0.0.1"),
			net.ParseIP("::1"),
		},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, "", err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, "", err
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	fingerprint = FingerprintDER(der)
	return certPEM, keyPEM, fingerprint, nil
}

// LoadCert parses a PEM certificate/key pair.
func LoadCert(certPEM, keyPEM []byte) (*tls.Certificate, error) {
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("transport: load certificate: %w", err)
	}
	return &cert, nil
}

// FingerprintDER returns the hex-encoded SHA-256 of a DER certificate.
func FingerprintDER(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// ParseFingerprint validates and decodes a hex fingerprint string.
func ParseFingerprint(fp string) ([]byte, error) {
	b, err := hex.DecodeString(fp)
	if err != nil {
		return nil, fmt.Errorf("transport: bad fingerprint: %w", err)
	}
	if len(b) != sha256.Size {
		return nil, errors.New("transport: fingerprint must be 32 bytes")
	}
	return b, nil
}

// ServerTLSConfig returns a TLS config for the server side. TLS 1.2 is the
// floor; the Go defaults negotiate TLS 1.3 with AEAD ciphers only.
func ServerTLSConfig(cert *tls.Certificate) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{*cert},
		MinVersion:   tls.VersionTLS12,
	}
}

// clientPinned verifies the leaf certificate matches the pinned fingerprint.
func clientPinned(roots [][]byte, pinned [][]byte) error {
	if len(roots) == 0 {
		return errors.New("transport: server did not present a certificate")
	}
	sum := sha256.Sum256(roots[0])
	for _, p := range pinned {
		if sha256SumEqual(sum[:], p) {
			return nil
		}
	}
	return errors.New("transport: server certificate fingerprint mismatch")
}

func sha256SumEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ClientTLSConfig returns a TLS config that authenticates the server by
// certificate fingerprint pinning (set at enrollment time). This removes
// any dependency on a public CA or a user-managed certificate while still
// preventing man-in-the-middle attacks.
func ClientTLSConfig(fingerprintHex string) (*tls.Config, error) {
	pinned, err := ParseFingerprint(fingerprintHex)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		// Fingerprint pinning performs server authentication; the standard
		// web-PKI path is intentionally not used.
		InsecureSkipVerify:    true, //nolint:gosec // pinned fingerprint replaces chain verification
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			return clientPinned(rawCerts, [][]byte{pinned})
		},
	}, nil
}
