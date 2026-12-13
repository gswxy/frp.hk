//go:build !frphk_nosqlite

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Device is an enrolled client device.

// Active reports whether the device may connect.

func scanDevice(row interface{ Scan(...any) error }) (*Device, error) {
	var d Device
	err := row.Scan(&d.ID, &d.Name, &d.PubKey, &d.Platform, &d.Arch, &d.Version,
		&d.Note, &d.ConfigVersion, &d.CreatedAt, &d.LastSeen, &d.RevokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

const deviceCols = `id, name, pubkey, platform, arch, version, note, config_version, created_at, last_seen, revoked_at`

// CreateDevice inserts a new device.
func (s *sqliteDB) CreateDevice(d *Device) error {
	d.CreatedAt = time.Now().Unix()
	_, err := s.db.Exec(`INSERT INTO devices(`+deviceCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,0)`,
		d.ID, d.Name, d.PubKey, d.Platform, d.Arch, d.Version, d.Note,
		d.ConfigVersion, d.CreatedAt, 0)
	return err
}

// GetDevice returns one device by ID.
func (s *sqliteDB) GetDevice(id string) (*Device, error) {
	return scanDevice(s.db.QueryRow(`SELECT `+deviceCols+` FROM devices WHERE id=?`, id))
}

// ListDevices returns all devices ordered by creation time.
func (s *sqliteDB) ListDevices() ([]*Device, error) {
	rows, err := s.db.Query(`SELECT ` + deviceCols + ` FROM devices ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// CountDevices returns the number of devices (used for quota checks).
func (s *sqliteDB) CountDevices() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM devices`).Scan(&n)
	return n, err
}

// TouchDevice updates runtime metadata reported during authentication.
func (s *sqliteDB) TouchDevice(id, platform, arch, version string, now int64) error {
	_, err := s.db.Exec(`UPDATE devices SET platform=?, arch=?, version=?, last_seen=? WHERE id=?`,
		platform, arch, version, now, id)
	return err
}

// RenameDevice changes the display name.
func (s *sqliteDB) RenameDevice(id, name string) error {
	_, err := s.db.Exec(`UPDATE devices SET name=? WHERE id=?`, name, id)
	return err
}

// RevokeDevice marks a device revoked; it can no longer authenticate.
func (s *sqliteDB) RevokeDevice(id string) error {
	_, err := s.db.Exec(`UPDATE devices SET revoked_at=unixepoch() WHERE id=? AND revoked_at=0`, id)
	return err
}

// DeleteDevice removes a device and, via cascades, its apps and visitors.
func (s *sqliteDB) DeleteDevice(id string) error {
	_, err := s.db.Exec(`DELETE FROM devices WHERE id=?`, id)
	return err
}

// App is one published application.

const appCols = `id, device_id, name, kind, local_addr, remote_port, subdomain, domains,
	secret_hash, max_mbps, p2p_enabled, p2p_hide_origin, health_enabled, health_interval, enabled, created_at, updated_at`

func scanApp(row interface{ Scan(...any) error }) (*App, error) {
	var a App
	var domains string
	var enabled, health, p2p, hideOrigin int
	err := row.Scan(&a.ID, &a.DeviceID, &a.Name, &a.Kind, &a.LocalAddr, &a.RemotePort,
		&a.SubDomain, &domains, &a.SecretHash, &a.MaxMbps, &p2p, &hideOrigin, &health, &a.HealthInterval,
		&enabled, &a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if domains != "" && domains != "[]" {
		_ = json.Unmarshal([]byte(domains), &a.Domains)
	}
	a.Enabled = enabled == 1
	a.HealthEnabled = health == 1
	a.P2PEnabled = p2p == 1
	a.P2PHideOrigin = hideOrigin == 1
	return &a, nil
}

// CreateApp inserts an application row.
func (s *sqliteDB) CreateApp(a *App) error {
	now := time.Now().Unix()
	a.CreatedAt, a.UpdatedAt = now, now
	domains, _ := json.Marshal(a.Domains)
	_, err := s.db.Exec(`INSERT INTO apps(`+appCols+`)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,1,?,?)`,
		a.ID, a.DeviceID, a.Name, a.Kind, a.LocalAddr, a.RemotePort, a.SubDomain,
		string(domains), a.SecretHash, a.MaxMbps, boolInt(a.P2PEnabled), boolInt(a.P2PHideOrigin),
		boolInt(a.HealthEnabled), a.HealthInterval, now, now)
	return err
}

// GetApp returns one application.
func (s *sqliteDB) GetApp(id string) (*App, error) {
	return scanApp(s.db.QueryRow(`SELECT `+appCols+` FROM apps WHERE id=?`, id))
}

// ListAppsByDevice returns all apps of one device.
func (s *sqliteDB) ListAppsByDevice(deviceID string) ([]*App, error) {
	return s.queryApps(`SELECT `+appCols+` FROM apps WHERE device_id=? ORDER BY created_at`, deviceID)
}

// ListAllApps returns every application.
func (s *sqliteDB) ListAllApps() ([]*App, error) {
	return s.queryApps(`SELECT ` + appCols + ` FROM apps ORDER BY created_at`)
}

func (s *sqliteDB) queryApps(q string, args ...any) ([]*App, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*App
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// UpdateApp rewrites the mutable fields of an application.
func (s *sqliteDB) UpdateApp(a *App) error {
	a.UpdatedAt = time.Now().Unix()
	domains, _ := json.Marshal(a.Domains)
	_, err := s.db.Exec(`UPDATE apps SET name=?, kind=?, local_addr=?, remote_port=?,
		subdomain=?, domains=?, secret_hash=?, max_mbps=?, p2p_enabled=?,
		p2p_hide_origin=?, health_enabled=?, health_interval=?, enabled=?, updated_at=? WHERE id=?`,
		a.Name, a.Kind, a.LocalAddr, a.RemotePort, a.SubDomain, string(domains),
		a.SecretHash, a.MaxMbps, boolInt(a.P2PEnabled), boolInt(a.P2PHideOrigin),
		boolInt(a.HealthEnabled), a.HealthInterval, boolInt(a.Enabled), a.UpdatedAt, a.ID)
	return err
}

// DeleteApp removes an application.
func (s *sqliteDB) DeleteApp(id string) error {
	_, err := s.db.Exec(`DELETE FROM apps WHERE id=?`, id)
	return err
}

// Visitor is a private-access endpoint on a device.

const visitorCols = `id, device_id, name, target_device_id, target_app_id, secret_hash,
	bind_addr, local_port, enabled, created_at, updated_at`

func scanVisitor(row interface{ Scan(...any) error }) (*Visitor, error) {
	var v Visitor
	var enabled int
	err := row.Scan(&v.ID, &v.DeviceID, &v.Name, &v.TargetDeviceID, &v.TargetAppID,
		&v.SecretHash, &v.BindAddr, &v.LocalPort, &enabled, &v.CreatedAt, &v.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	v.Enabled = enabled == 1
	return &v, nil
}

// CreateVisitor inserts a visitor row.
func (s *sqliteDB) CreateVisitor(v *Visitor) error {
	now := time.Now().Unix()
	v.CreatedAt, v.UpdatedAt = now, now
	_, err := s.db.Exec(`INSERT INTO visitors(`+visitorCols+`)
		VALUES(?,?,?,?,?,?,?,?,1,?,?)`,
		v.ID, v.DeviceID, v.Name, v.TargetDeviceID, v.TargetAppID, v.SecretHash,
		v.BindAddr, v.LocalPort, now, now)
	return err
}

// GetVisitor returns one visitor.
func (s *sqliteDB) GetVisitor(id string) (*Visitor, error) {
	return scanVisitor(s.db.QueryRow(`SELECT `+visitorCols+` FROM visitors WHERE id=?`, id))
}

// ListVisitorsByDevice returns all visitors of one device.
func (s *sqliteDB) ListVisitorsByDevice(deviceID string) ([]*Visitor, error) {
	return s.queryVisitors(`SELECT `+visitorCols+` FROM visitors WHERE device_id=? ORDER BY created_at`, deviceID)
}

// ListAllVisitors returns every visitor.
func (s *sqliteDB) ListAllVisitors() ([]*Visitor, error) {
	return s.queryVisitors(`SELECT ` + visitorCols + ` FROM visitors ORDER BY created_at`)
}

func (s *sqliteDB) queryVisitors(q string, args ...any) ([]*Visitor, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Visitor
	for rows.Next() {
		v, err := scanVisitor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// UpdateVisitor rewrites mutable visitor fields.
func (s *sqliteDB) UpdateVisitor(v *Visitor) error {
	v.UpdatedAt = time.Now().Unix()
	_, err := s.db.Exec(`UPDATE visitors SET name=?, target_device_id=?, target_app_id=?,
		secret_hash=?, bind_addr=?, local_port=?, enabled=?, updated_at=? WHERE id=?`,
		v.Name, v.TargetDeviceID, v.TargetAppID, v.SecretHash, v.BindAddr,
		v.LocalPort, boolInt(v.Enabled), v.UpdatedAt, v.ID)
	return err
}

// DeleteVisitor removes a visitor.
func (s *sqliteDB) DeleteVisitor(id string) error {
	_, err := s.db.Exec(`DELETE FROM visitors WHERE id=?`, id)
	return err
}

// Enrollment tokens are stored hashed; the plaintext token is shown once
// to the administrator and never persisted.

// CreateEnrollToken stores a hashed token with a time limit.
func (s *sqliteDB) CreateEnrollToken(tokenHash, purpose string, ttl time.Duration) error {
	now := time.Now().Unix()
	_, err := s.db.Exec(`INSERT INTO enroll_tokens(token_hash, purpose, created_at, expires_at)
		VALUES(?,?,?,?)`, tokenHash, purpose, now, now+int64(ttl.Seconds()))
	return err
}

// GetEnrollTokenByHash returns (usedBy, expired, revoked, error).
func (s *sqliteDB) GetEnrollTokenByHash(hash string) (usedBy string, expired, revoked bool, err error) {
	var expires int64
	var rev int
	e := s.db.QueryRow(`SELECT expires_at, used_by, revoked FROM enroll_tokens WHERE token_hash=?`, hash).
		Scan(&expires, &usedBy, &rev)
	if errors.Is(e, sql.ErrNoRows) {
		return "", false, false, ErrNotFound
	}
	if e != nil {
		return "", false, false, e
	}
	return usedBy, time.Now().Unix() > expires, rev == 1, nil
}

// ConsumeEnrollToken marks a token as used by a device. The update only
// succeeds once, enforcing single use even under concurrent enrollment.
func (s *sqliteDB) ConsumeEnrollToken(hash, deviceID string) error {
	now := time.Now().Unix()
	res, err := s.db.Exec(`UPDATE enroll_tokens SET used_by=? WHERE token_hash=? AND used_by=''
		AND revoked=0 AND expires_at>=?`, deviceID, hash, now)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RevokeEnrollToken invalidates a token before use.
func (s *sqliteDB) RevokeEnrollToken(hash string) error {
	_, err := s.db.Exec(`UPDATE enroll_tokens SET revoked=1 WHERE token_hash=?`, hash)
	return err
}

// PurgeExpiredEnrollTokens removes stale tokens; called periodically.
func (s *sqliteDB) PurgeExpiredEnrollTokens() error {
	_, err := s.db.Exec(`DELETE FROM enroll_tokens WHERE expires_at < unixepoch() - 86400`)
	return err
}

// ListEnrollTokens returns active (unused, unexpired, unrevoked) tokens.
func (s *sqliteDB) ListEnrollTokens() ([]*EnrollToken, error) {
	rows, err := s.db.Query(`SELECT id, token_hash, purpose, created_at, expires_at, used_by, revoked
		FROM enroll_tokens WHERE used_by='' AND revoked=0 AND expires_at>=unixepoch()
		ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*EnrollToken
	for rows.Next() {
		var t EnrollToken
		if err := rows.Scan(&t.ID, &t.TokenHash, &t.Purpose, &t.CreatedAt, &t.ExpiresAt, &t.UsedBy, &t.Revoked); err != nil {
			return nil, err
		}
		out = append(out, &t)
	}
	return out, rows.Err()
}

// EnrollToken mirrors one enrollment token row.

// Setting reads one settings value.
func (s *sqliteDB) Setting(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return v, err
}

// SetSetting writes one settings value.
func (s *sqliteDB) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings(key, value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// BumpConfigVersion increments and returns the device's config version.
func (s *sqliteDB) BumpConfigVersion(deviceID string) (int64, error) {
	_, err := s.db.Exec(`UPDATE devices SET config_version=config_version+1 WHERE id=?`, deviceID)
	if err != nil {
		return 0, err
	}
	var v int64
	err = s.db.QueryRow(`SELECT config_version FROM devices WHERE id=?`, deviceID).Scan(&v)
	return v, err
}

// SaveConfigSnapshot stores the rendered config payload for diagnostics
// and reconnects; only the last few versions are kept per device.
func (s *sqliteDB) SaveConfigSnapshot(deviceID string, version int64, payload []byte) error {
	_, err := s.db.Exec(`INSERT INTO config_snapshots(device_id, version, payload, created_at)
		VALUES(?,?,?,unixepoch())
		ON CONFLICT(device_id, version) DO UPDATE SET payload=excluded.payload`, deviceID, version, string(payload))
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM config_snapshots WHERE device_id=? AND version<=?-3`, deviceID, version)
	return err
}

// LatestConfigSnapshot returns the newest stored payload for a device.
func (s *sqliteDB) LatestConfigSnapshot(deviceID string) ([]byte, int64, error) {
	var payload string
	var version int64
	err := s.db.QueryRow(`SELECT payload, version FROM config_snapshots WHERE device_id=?
		ORDER BY version DESC LIMIT 1`, deviceID).Scan(&payload, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	return []byte(payload), version, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// CreateSession stores a hashed console session token.
func (s *sqliteDB) CreateSession(tokenHash, ip string, ttl time.Duration) error {
	now := time.Now().Unix()
	_, err := s.db.Exec(`INSERT INTO sessions(token_hash, ip, created_at, expires_at)
		VALUES(?,?,?,?)`, tokenHash, ip, now, now+int64(ttl.Seconds()))
	return err
}

// SessionValid reports whether a hashed token is present and unexpired,
// sliding its expiry forward on use.
func (s *sqliteDB) SessionValid(tokenHash string) (bool, error) {
	var expires int64
	err := s.db.QueryRow(`SELECT expires_at FROM sessions WHERE token_hash=?`, tokenHash).Scan(&expires)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now := time.Now().Unix()
	if now > expires {
		_ = s.DeleteSession(tokenHash)
		return false, nil
	}
	// Sliding expiry: extend on activity.
	_, err = s.db.Exec(`UPDATE sessions SET expires_at=? WHERE token_hash=?`,
		now+int64((12*time.Hour).Seconds()), tokenHash)
	return true, err
}

// DeleteSession removes a console session.
func (s *sqliteDB) DeleteSession(tokenHash string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token_hash=?`, tokenHash)
	return err
}

// PurgeSessions removes expired console sessions.
func (s *sqliteDB) PurgeSessions() error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE expires_at < unixepoch()`)
	return err
}
