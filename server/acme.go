package server

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme/autocert"
)

// Public HTTPS for published websites.
//
// Three sources, in priority order:
//  1. operator-provided certificate files (vhost_tls_cert/key) — covers
//     wildcards and any CA the operator prefers;
//  2. ACME (Let's Encrypt by default) with HTTP-01 and TLS-ALPN-01,
//     renewed automatically, cached on disk with 0700 permissions;
//  3. fallback: the server's device certificate (browsers will warn —
//     the log says so plainly).
//
// The device control-plane certificate stays separate: clients pin its
// fingerprint at enrollment, so website certificate renewal never
// invalidates enrolled devices.

// acmeManager lazily builds the autocert manager for the vhost listener.
type acmeManager struct {
	srv *Server
	log *slog.Logger

	mu      sync.Mutex
	manager *autocert.Manager
}

func (m *acmeManager) get() *autocert.Manager {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.manager != nil {
		return m.manager
	}
	cacheDir := filepath.Join(m.srv.cfg.Server.DataDir, "acme-cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		m.log.Warn("acme cache dir unavailable; certificates will re-issue per restart", "err", err)
	}
	mgr := &autocert.Manager{
		Prompt:      autocert.AcceptTOS,
		Cache:       autocert.DirCache(cacheDir),
		Email:       m.srv.cfg.Server.ACMEEmail,
		HostPolicy:  m.hostPolicy,
		RenewBefore: renewWindow,
	}
	m.manager = mgr
	return mgr
}

// renewWindow mirrors autocert's default (30 days) explicitly so the
// behavior is documented rather than implicit.
const renewWindow = 30 * 24 * time.Hour

// allowedHosts computes the domains this server may request certificates
// for: every HTTP app domain, plus the subdomain suffix pattern when
// subdomain routing is enabled, plus operator extras.
func (m *acmeManager) allowedHosts() map[string]bool {
	out := map[string]bool{}
	apps, err := m.srv.st.ListAllApps()
	if err == nil {
		for _, a := range apps {
			if a.Kind != "http" || !a.Enabled || appSpec(a).Validate() != nil {
				continue
			}
			for _, d := range a.Domains {
				out[strings.ToLower(strings.TrimSuffix(d, "."))] = true
			}
			if a.SubDomain != "" && m.srv.cfg.Server.SubdomainHost != "" {
				out[a.SubDomain+"."+m.srv.cfg.Server.SubdomainHost] = true
			}
		}
	}
	if v, err := m.srv.st.Setting("vhost_extra_domains"); err == nil && v != "" {
		for _, d := range strings.Split(v, ",") {
			d = strings.ToLower(strings.TrimSpace(strings.TrimSuffix(d, ".")))
			if d != "" {
				out[d] = true
			}
		}
	}
	return out
}

func (m *acmeManager) hostPolicy(ctx context.Context, host string) error {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if m.allowedHosts()[host] {
		return nil
	}
	// Subdomain wildcard: allow any single label under subdomain_host
	// when that pattern is enabled; autocert still issues per-host certs.
	if sub := m.srv.cfg.Server.SubdomainHost; sub != "" && strings.HasSuffix(host, "."+sub) {
		label := strings.TrimSuffix(host, "."+sub)
		if label != "" && !strings.Contains(label, ".") {
			return nil
		}
	}
	return fmt.Errorf("acme: host %q not allowed by policy", host)
}

// vhostTLSConfig returns the TLS configuration for the public HTTPS front
// door. The device-plane certificate is intentionally NOT used here
// except as an emergency fallback.
func (s *Server) vhostTLSConfig() *tls.Config {
	// 1. Operator files.
	if s.cfg.Server.VhostTLSCert != "" && s.cfg.Server.VhostTLSKey != "" {
		cert, err := tls.LoadX509KeyPair(s.cfg.Server.VhostTLSCert, s.cfg.Server.VhostTLSKey)
		if err == nil {
			s.log.Info("vhost https using operator certificate", "cert", s.cfg.Server.VhostTLSCert)
			return &tls.Config{
				MinVersion:   tls.VersionTLS12,
				Certificates: []tls.Certificate{cert},
				NextProtos:   []string{"h2", "http/1.1"},
			}
		}
		s.log.Warn("vhost certificate files unreadable; falling back", "err", err)
	}

	// 2. ACME.
	if s.cfg.Server.ACMEEmail != "" {
		mgr := s.acme.get()
		return &tls.Config{
			MinVersion:     tls.VersionTLS12,
			NextProtos:     []string{"h2", "http/1.1", "acme-tls/1"},
			GetCertificate: mgr.GetCertificate,
		}
	}

	// 3. Fallback: device certificate (explicitly logged).
	s.log.Warn("vhost https has no public certificate configured; visitors will see a warning. " +
		"Set acme_email or vhost_tls_cert/vhost_tls_key in the server config.")
	cfg := s.servingTLSConfig()
	cfg.NextProtos = []string{"h2", "http/1.1"}
	return cfg
}

// vhostHTTPHandler wraps the plain-HTTP front door with the ACME
// HTTP-01 responder; non-challenge requests pass through unchanged.
func (s *Server) vhostHTTPHandler(next http.Handler) http.Handler {
	if s.cfg.Server.ACMEEmail == "" {
		return next
	}
	return s.acme.get().HTTPHandler(next)
}
