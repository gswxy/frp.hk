// Package config defines the device configuration document pushed by the
// server and consumed by clients. It is the authoritative description of
// what a device should publish and access.
package config

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/gswxy/frp.hk/internal/protocol"
)

// Kind enumerates supported application kinds.
type Kind string

// Supported kinds.
const (
	KindTCP  Kind = "tcp"  // raw TCP forwarding (games, SSH, RDP, ...)
	KindUDP  Kind = "udp"  // raw UDP forwarding
	KindHTTP Kind = "http" // HTTP reverse proxy routed by Host
	KindTLS  Kind = "tls"  // TLS passthrough on a dedicated public port
	KindSTCP Kind = "stcp" // private access; reachable only with the secret
)

// ValidKinds lists all supported kinds (used by validation and docs).
func ValidKinds() []Kind { return []Kind{KindTCP, KindUDP, KindHTTP, KindTLS, KindSTCP} }

// DefaultMeshMTU is the mesh default, sized to fit QUIC datagrams.
func DefaultMeshMTU() int { return 1180 }

// Health configures local health probing.
type Health struct {
	Enabled     bool `json:"enabled"`
	IntervalSec int  `json:"interval_sec,omitempty"` // default 30
}

// AppSpec describes one application published by a device.
//
// A note on vocabulary: "local" is where the application runs on the
// device; "remote" is how the outside world reaches it. The console
// presents these as "应用地址" and "访问地址" instead of protocol jargon.
type AppSpec struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Kind       Kind     `json:"kind"`
	Local      string   `json:"local"`                 // host:port on the device network
	RemotePort int      `json:"remote_port,omitempty"` // 0 = server-assigned (tcp/udp/tls)
	SubDomain  string   `json:"subdomain,omitempty"`   // <sub>.<subdomain_host> (http)
	Domains    []string `json:"domains,omitempty"`     // custom domains (http)
	Secret     string   `json:"secret,omitempty"`      // stcp access secret
	MaxMbps    int      `json:"max_mbps,omitempty"`    // per-connection bandwidth cap
	P2PEnabled bool     `json:"p2p_enabled,omitempty"` // http: browser smart-direct acceleration
	Health     Health   `json:"health,omitempty"`
}

// VisitorSpec describes a private-access endpoint on a device: it exposes a
// local TCP port that tunnels to a remote stcp application.
type VisitorSpec struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	TargetDeviceID string `json:"target_device_id"`
	TargetAppID    string `json:"target_app_id"`
	Secret         string `json:"secret"`
	BindAddr       string `json:"bind_addr,omitempty"` // default 127.0.0.1
	LocalPort      int    `json:"local_port"`
}

// MeshRoute is one subnet this device routes into the virtual network
// (gateway mode). Other devices reach the subnet through this peer.
type MeshRoute struct {
	CIDR string `json:"cidr"`
}

// MeshPeer is one other device in the virtual network, as rendered by the
// server. PubKey lets the device authenticate direct peer connections
// without trusting the network path.
type MeshPeer struct {
	DeviceID  string      `json:"device_id"`
	Name      string      `json:"name,omitempty"`
	VirtualIP string      `json:"virtual_ip"`
	PubKey    []byte      `json:"pubkey,omitempty"`
	Routes    []MeshRoute `json:"routes,omitempty"` // subnets reachable via this peer
}

// MeshACLRule is one access-control entry. The default policy is allow
// within the network (like most overlay VPNs); rules can restrict flows.
type MeshACLRule struct {
	SourcePeer string `json:"source_peer,omitempty"` // device id or "*"
	DestCIDR   string `json:"dest_cidr,omitempty"`   // virtual or routed CIDR
	Proto      string `json:"proto,omitempty"`       // "tcp" | "udp" | "icmp" | ""
	Port       int    `json:"port,omitempty"`        // 0 = any
	Action     string `json:"action"`                // "allow" | "deny"
}

// MeshSpec is the mesh portion of a device configuration. The server owns
// the address plan; the client only consumes it.
type MeshSpec struct {
	Enabled   bool          `json:"enabled"`
	NetworkID string        `json:"network_id,omitempty"`
	VirtualIP string        `json:"virtual_ip,omitempty"` // this device's address
	CIDR      string        `json:"cidr,omitempty"`       // the virtual subnet
	MTU       int           `json:"mtu,omitempty"`        // default 1280
	Peers     []MeshPeer    `json:"peers,omitempty"`
	ACLs      []MeshACLRule `json:"acls,omitempty"`
	// RelayOnly forces all mesh traffic through the server relay, e.g. when
	// the administrator disables direct connections network-wide.
	RelayOnly bool `json:"relay_only,omitempty"`
}

// Document is the full device configuration.
type Document struct {
	Version int64     `json:"version"`
	Apps    []AppSpec `json:"apps"`
	// AppErrors describes rejected apps omitted from Apps. Older clients
	// ignore it and still apply the valid subset, including removals.
	AppErrors []protocol.AppError `json:"app_errors,omitempty"`
	Visitors  []VisitorSpec       `json:"visitors,omitempty"`
	Mesh      *MeshSpec           `json:"mesh,omitempty"`
}

var (
	subdomainRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	domainRe    = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	hostnameRe  = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-.]{0,251}[a-zA-Z0-9])?$`)
	idRe        = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// Validate checks a document for structural correctness. It returns the
// first error found; clients must reject invalid documents without ever
// dropping their previous known-good configuration.
func (d *Document) Validate() error {
	seenApps := map[string]bool{}
	for i := range d.Apps {
		a := &d.Apps[i]
		if err := a.validate(i); err != nil {
			return err
		}
		if seenApps[a.ID] {
			return fmt.Errorf("app %d: duplicate id %q", i, a.ID)
		}
		seenApps[a.ID] = true
	}
	seenVisitors := map[string]bool{}
	for i := range d.Visitors {
		v := &d.Visitors[i]
		if err := v.Validate(); err != nil {
			return err
		}
		if seenVisitors[v.ID] {
			return fmt.Errorf("visitor %d: duplicate id %q", i, v.ID)
		}
		seenVisitors[v.ID] = true
	}
	if d.Mesh != nil {
		if err := d.Mesh.validate(); err != nil {
			return fmt.Errorf("mesh: %w", err)
		}
	}
	return nil
}

// validate checks the mesh section. The server renders it, but clients
// still verify before applying: a broken address plan must never make it
// into the kernel routing table.
func (m *MeshSpec) validate() error {
	if !m.Enabled {
		return nil
	}
	_, cidr, err := net.ParseCIDR(m.CIDR)
	if err != nil {
		return fmt.Errorf("invalid network cidr %q", m.CIDR)
	}
	if m.VirtualIP != "" {
		ip := net.ParseIP(m.VirtualIP)
		if ip == nil || !cidr.Contains(ip) {
			return fmt.Errorf("virtual ip %q outside network %q", m.VirtualIP, m.CIDR)
		}
	}
	if m.MTU != 0 && (m.MTU < 576 || m.MTU > 9000) {
		return fmt.Errorf("mtu %d out of range", m.MTU)
	}
	seen := map[string]bool{}
	for _, p := range m.Peers {
		if !idRe.MatchString(p.DeviceID) {
			return fmt.Errorf("peer %q: invalid id", p.DeviceID)
		}
		if seen[p.DeviceID] {
			return fmt.Errorf("peer %q: duplicate", p.DeviceID)
		}
		seen[p.DeviceID] = true
		if ip := net.ParseIP(p.VirtualIP); ip == nil || !cidr.Contains(ip) {
			return fmt.Errorf("peer %s: virtual ip %q outside network", p.DeviceID, p.VirtualIP)
		}
		if len(p.PubKey) != 0 && len(p.PubKey) != 32 {
			return fmt.Errorf("peer %s: pubkey must be 32 bytes", p.DeviceID)
		}
		for _, r := range p.Routes {
			if _, _, err := net.ParseCIDR(r.CIDR); err != nil {
				return fmt.Errorf("peer %s: invalid route %q", p.DeviceID, r.CIDR)
			}
		}
	}
	for i, r := range m.ACLs {
		if r.DestCIDR != "" {
			if _, _, err := net.ParseCIDR(r.DestCIDR); err != nil {
				return fmt.Errorf("acl %d: invalid cidr %q", i, r.DestCIDR)
			}
		}
		switch r.Action {
		case "allow", "deny":
		default:
			return fmt.Errorf("acl %d: action must be allow or deny", i)
		}
	}
	return nil
}

// NormalizeDomain accepts a single trailing DNS root dot.
func NormalizeDomain(domain string) string {
	return strings.ToLower(strings.TrimSuffix(domain, "."))
}

// Validate checks a single application using the same rules as a document.
func (a AppSpec) Validate() error { return a.validate(-1) }

func (a *AppSpec) validate(index int) error {
	label := fmt.Sprintf("app %d", index)
	if index < 0 {
		label = "app"
	}
	if !idRe.MatchString(a.ID) {
		return fmt.Errorf("%s: invalid id", label)
	}
	if strings.TrimSpace(a.Name) == "" {
		return fmt.Errorf("%s: name required", label)
	}
	if len(a.Name) > 64 {
		return fmt.Errorf("%s: name too long", label)
	}
	switch a.Kind {
	case KindTCP, KindUDP, KindHTTP, KindTLS, KindSTCP:
	default:
		return fmt.Errorf("%s: unknown kind %q", label, a.Kind)
	}
	if err := validateLocal(a.Local); err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	if a.Kind == KindTCP || a.Kind == KindUDP || a.Kind == KindTLS {
		if a.RemotePort < 0 || a.RemotePort > 65535 {
			return fmt.Errorf("%s: invalid remote port", label)
		}
	}
	if a.Kind == KindHTTP {
		for _, dm := range a.Domains {
			if !domainRe.MatchString(NormalizeDomain(dm)) {
				return fmt.Errorf("%s: invalid domain %q", label, dm)
			}
		}
		if a.SubDomain != "" && !subdomainRe.MatchString(a.SubDomain) {
			return fmt.Errorf("%s: invalid subdomain %q", label, a.SubDomain)
		}
		if a.SubDomain == "" && len(a.Domains) == 0 {
			return fmt.Errorf("%s: http needs subdomain or domains", label)
		}
	}
	if a.Kind == KindSTCP && a.Secret != "" {
		// Server-authored documents omit the secret (the server enforces
		// pairing itself); when present, it must still be strong.
		if len(a.Secret) < 16 {
			return fmt.Errorf("%s: stcp secret must be at least 16 characters", label)
		}
		if len(a.Secret) > 256 {
			return fmt.Errorf("%s: stcp secret too long", label)
		}
	}
	if a.MaxMbps < 0 || a.MaxMbps > 1000000 {
		return fmt.Errorf("%s: invalid bandwidth limit", label)
	}
	if a.Health.Enabled && a.Health.IntervalSec < 0 {
		return fmt.Errorf("%s: invalid health interval", label)
	}
	return nil
}

// Validate checks an individual private entry before persistence or activation.
func (v VisitorSpec) Validate() error {
	if v.BindAddr != "" && v.BindAddr != "localhost" {
		ip := net.ParseIP(v.BindAddr)
		if ip == nil || !ip.IsLoopback() && !ip.IsPrivate() {
			return fmt.Errorf("visitor %s: bind address must be loopback or private", v.ID)
		}
	}
	if !idRe.MatchString(v.ID) {
		return fmt.Errorf("visitor: invalid id")
	}
	if v.LocalPort < 1 || v.LocalPort > 65535 {
		return fmt.Errorf("visitor %s: invalid local port", v.ID)
	}
	if !idRe.MatchString(v.TargetDeviceID) || !idRe.MatchString(v.TargetAppID) {
		return fmt.Errorf("visitor %s: invalid target", v.ID)
	}
	if v.Secret != "" && len(v.Secret) < 16 {
		return fmt.Errorf("visitor %s: secret too short", v.ID)
	}
	return nil
}

func validateLocal(local string) error {
	if local == "" {
		return fmt.Errorf("local address required")
	}
	if strings.Contains(local, "://") {
		u, err := url.Parse(local)
		if err != nil || u.Hostname() == "" {
			return fmt.Errorf("invalid local address %q", local)
		}
		return nil
	}
	host, port, err := net.SplitHostPort(local)
	if err != nil {
		return fmt.Errorf("local address must be host:port, got %q", local)
	}
	if host != "" && host != "localhost" && net.ParseIP(host) == nil && !hostnameRe.MatchString(host) {
		return fmt.Errorf("invalid local host %q", host)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("invalid local port %q", port)
	}
	return nil
}

// MarshalDocument serializes a validated document to JSON.
func MarshalDocument(d *Document) ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return json.Marshal(d)
}

// UnmarshalDocument parses a document without validating; callers decide
// whether to validate.
func UnmarshalDocument(data []byte) (*Document, error) {
	var d Document
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &d, nil
}
