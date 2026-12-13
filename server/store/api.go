package store

import (
	"errors"
	"time"
)

// Store is the server's persistence interface. The data plane never calls
// it; configuration changes and console queries are the only consumers.
//
// Two implementations exist:
//   - SQLite (modernc.org/sqlite, pure Go): the default on all platforms
//     the driver supports.
//   - A JSON file store, selected with `-tags frphk_nosqlite`, used on
//     processor architectures the SQLite driver cannot build for (e.g.
//     linux/mips family). Behavior is identical; only durability tooling
//     (WAL, transactions) differs.
//
// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("store: not found")

type Store interface {
	Close() error

	// Settings
	Setting(key string) (string, error)
	SetSetting(key, value string) error

	// Devices
	CreateDevice(d *Device) error
	GetDevice(id string) (*Device, error)
	ListDevices() ([]*Device, error)
	CountDevices() (int, error)
	TouchDevice(id, platform, arch, version string, now int64) error
	RenameDevice(id, name string) error
	RevokeDevice(id string) error
	DeleteDevice(id string) error

	// Applications
	CreateApp(a *App) error
	GetApp(id string) (*App, error)
	ListAppsByDevice(deviceID string) ([]*App, error)
	ListAllApps() ([]*App, error)
	UpdateApp(a *App) error
	DeleteApp(id string) error

	// Visitors
	CreateVisitor(v *Visitor) error
	GetVisitor(id string) (*Visitor, error)
	ListVisitorsByDevice(deviceID string) ([]*Visitor, error)
	ListAllVisitors() ([]*Visitor, error)
	UpdateVisitor(v *Visitor) error
	DeleteVisitor(id string) error

	// Enrollment tokens (stored hashed)
	CreateEnrollToken(tokenHash, purpose string, ttl time.Duration) error
	GetEnrollTokenByHash(hash string) (usedBy string, expired, revoked bool, err error)
	ConsumeEnrollToken(hash, deviceID string) error
	RevokeEnrollToken(hash string) error
	PurgeExpiredEnrollTokens() error
	ListEnrollTokens() ([]*EnrollToken, error)

	// Config versions
	BumpConfigVersion(deviceID string) (int64, error)
	SaveConfigSnapshot(deviceID string, version int64, payload []byte) error
	LatestConfigSnapshot(deviceID string) ([]byte, int64, error)

	// Console sessions (stored hashed)
	CreateSession(tokenHash, ip string, ttl time.Duration) error
	SessionValid(tokenHash string) (bool, error)
	DeleteSession(tokenHash string) error
	PurgeSessions() error
}
