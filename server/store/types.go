package store

import "github.com/gswxy/frp.hk/internal/config"

// Plain data types shared by both store backends.

type Device struct {
	ID            string
	Name          string
	PubKey        []byte
	Platform      string
	Arch          string
	Version       string
	Note          string
	ConfigVersion int64
	CreatedAt     int64
	LastSeen      int64
	RevokedAt     int64 // 0 = active
}

type App struct {
	ID             string
	DeviceID       string
	Name           string
	Kind           config.Kind
	LocalAddr      string
	RemotePort     int
	SubDomain      string
	Domains        []string
	SecretHash     string
	MaxMbps        int
	P2PEnabled     bool // http: browser smart-direct acceleration
	P2PHideOrigin  bool // http: refuse direct when the origin must stay hidden
	HealthEnabled  bool
	HealthInterval int
	Enabled        bool
	CreatedAt      int64
	UpdatedAt      int64
}

type Visitor struct {
	ID             string
	DeviceID       string
	Name           string
	TargetDeviceID string
	TargetAppID    string
	SecretHash     string
	BindAddr       string
	LocalPort      int
	Enabled        bool
	CreatedAt      int64
	UpdatedAt      int64
}

type EnrollToken struct {
	ID        int64
	TokenHash string
	Purpose   string
	CreatedAt int64
	ExpiresAt int64
	UsedBy    string
	Revoked   bool
}

// Active reports whether the device may connect.
func (d *Device) Active() bool { return d.RevokedAt == 0 }
