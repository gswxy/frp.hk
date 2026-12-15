package server

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// Config is the server's file configuration. Everything else lives in the
// database and is managed through the web console.
type Config struct {
	Server ServerConfig `toml:"server"`
	Log    LogConfig    `toml:"log"`
}

// ServerConfig holds bind addresses and directory locations.
type ServerConfig struct {
	// Bind is the TLS control plane that devices connect to.
	Bind string `toml:"bind"`
	// WebBind serves the admin console and management API. Keep this
	// address separate from public business ports; restrict it with a
	// firewall when the console must not be reachable from the internet.
	WebBind string `toml:"web_bind"`
	// VhostHTTPBind routes HTTP applications by Host; empty disables.
	VhostHTTPBind string `toml:"vhost_http_bind"`
	// VhostHTTPSBind routes HTTPS applications by SNI/Host; empty disables.
	VhostHTTPSBind string `toml:"vhost_https_bind"`
	// DataDir stores the database, server certificate and ACME cache.
	DataDir string `toml:"data_dir"`
	// SubdomainHost is the parent domain for auto subdomains, e.g.
	// "demo.example.com" serves "blog.demo.example.com". Empty disables
	// subdomain routing (custom domains still work).
	SubdomainHost string `toml:"subdomain_host"`
	// TCPPortRange is the range used for automatic public port assignment.
	TCPPortRange [2]int `toml:"tcp_port_range"`
	// UDPPortRange mirrors TCPPortRange for UDP applications.
	UDPPortRange [2]int `toml:"udp_port_range"`
	// PunchPort is the UDP port for NAT probing and browser STUN; the
	// next port is the second mapping probe and ConePort the full-cone
	// test echo. Zero disables the direct-connection surface.
	PunchPort int `toml:"punch_port"`
	// QuicBind optionally accepts device control sessions over QUIC
	// (host:port, UDP). Empty keeps the TLS+TCP control plane only.
	QuicBind string `toml:"quic_bind"`
	// PublicIP overrides the auto-detected address for browser STUN
	// when the server sits behind a public IP mapping.
	PublicIP string `toml:"public_ip"`
	// RelayOnly disables device-to-device direct connections; every peer
	// flow is relayed through this server.
	RelayOnly bool `toml:"relay_only"`
	// ACMEEmail enables automatic HTTPS via Let's Encrypt for the
	// configured domains when set; empty disables ACME.
	ACMEEmail string `toml:"acme_email"`
	// ACMECADirectory overrides the ACME directory endpoint (empty =
	// Let's Encrypt production).
	ACMECADirectory string `toml:"acme_directory,omitempty"`
	// VhostTLSCert/VhostTLSKey pin a static certificate for the public
	// HTTPS front door (wildcards, custom CAs). Overrides ACME.
	VhostTLSCert string `toml:"vhost_tls_cert,omitempty"`
	VhostTLSKey  string `toml:"vhost_tls_key,omitempty"`
	// MemoryLimitMB sets a Go soft memory limit for the server process
	// (0 = Go default). Useful on small VPS where the pure-Go SQLite
	// driver's baseline should stay bounded.
	MemoryLimitMB int `toml:"memory_limit_mb,omitempty"`
}

// ConePort derives the full-cone test echo port from PunchPort.
func (sc *ServerConfig) ConePort() int {
	if sc.PunchPort <= 0 {
		return 0
	}
	return sc.PunchPort + 2
}

// LogConfig controls logging verbosity.
type LogConfig struct {
	Level string `toml:"level"`
}

// DefaultConfig returns the built-in configuration.
func DefaultConfig() *Config {
	return &Config{
		Server: ServerConfig{
			Bind:           "0.0.0.0:7000",
			WebBind:        "127.0.0.1:7400",
			VhostHTTPBind:  "", // disabled until the administrator needs it
			VhostHTTPSBind: "",
			DataDir:        defaultDataDir(),
			SubdomainHost:  "",
			TCPPortRange:   [2]int{10000, 30000},
			UDPPortRange:   [2]int{10000, 30000},
			PunchPort:      7001,
			QuicBind:       "",
			RelayOnly:      false,
			ACMEEmail:      "",
		},
		Log: LogConfig{Level: "info"},
	}
}

// LoadConfig reads the TOML config at path, filling defaults for absent
// fields.
func LoadConfig(path string) (*Config, error) {
	cfg := DefaultConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("server: read config: %w", err)
	}
	if err := toml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("server: parse config: %w", err)
	}
	return cfg, nil
}

// SaveConfig writes the config back as TOML.
func (c *Config) SaveConfig(path string) error {
	buf, err := toml.Marshal(c)
	if err != nil {
		return err
	}
	return os.WriteFile(path, buf, 0o600)
}

func defaultDataDir() string {
	if base := os.Getenv("FRPHK_DATA_DIR"); base != "" {
		return base
	}
	return platformDefaultDataDir()
}

// WriteDefaultConfig creates a starter config file if path does not exist.
func WriteDefaultConfig(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return DefaultConfig().SaveConfig(path)
}
