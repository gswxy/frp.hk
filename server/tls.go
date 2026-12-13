package server

import (
	"crypto/tls"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gswxy/frp.hk/internal/transport"
)

// ensureServerCertificate loads or creates the server identity certificate
// in the data directory.
func (s *Server) ensureServerCertificate() error {
	certPath := filepath.Join(s.cfg.Server.DataDir, "server-cert.pem")
	keyPath := filepath.Join(s.cfg.Server.DataDir, "server-key.pem")

	certPEM, err := os.ReadFile(certPath)
	keyPEM, keyErr := os.ReadFile(keyPath)
	if err == nil && keyErr == nil {
		cert, err := transport.LoadCert(certPEM, keyPEM)
		if err == nil {
			s.certHolder.Store(cert)
			s.fingerprint = transport.FingerprintDER(cert.Certificate[0])
			return nil
		}
		// fall through to regeneration on parse errors
		s.log.Warn("server certificate unreadable; regenerating", "err", err)
	}

	newCertPEM, newKeyPEM, fp, err := transport.GenerateSelfSigned("frphk-server")
	if err != nil {
		return fmt.Errorf("server: generate certificate: %w", err)
	}
	if err := os.WriteFile(certPath, newCertPEM, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(keyPath, newKeyPEM, 0o600); err != nil {
		return err
	}
	cert, err := transport.LoadCert(newCertPEM, newKeyPEM)
	if err != nil {
		return err
	}
	s.certHolder.Store(cert)
	s.fingerprint = fp
	s.log.Info("generated server certificate", "fingerprint", fp)
	return nil
}

// servingTLSConfig returns the TLS configuration used toward devices.
func (s *Server) servingTLSConfig() *tls.Config {
	cert := s.certHolder.Load()
	if cert == nil {
		panic("server: no certificate configured")
	}
	return transport.ServerTLSConfig(cert)
}

// Fingerprint returns the pinned server certificate fingerprint.
func (s *Server) Fingerprint() string { return s.fingerprint }
