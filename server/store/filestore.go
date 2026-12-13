//go:build frphk_nosqlite

package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// fileDB is a small JSON-backed Store for architectures where the pure-Go
// SQLite driver cannot build. State is held in memory and persisted
// atomically on every mutation; the server's dataset (tens of devices and
// applications) is tiny, so this remains well within the capabilities of
// low-end routers.
type fileDB struct {
	mu  sync.Mutex
	dir string
	d   persisted
}

type persisted struct {
	Settings  map[string]string `json:"settings"`
	Devices   []*Device         `json:"devices"`
	Apps      []*App            `json:"apps"`
	Visitors  []*Visitor        `json:"visitors"`
	Tokens    []*fileToken      `json:"enroll_tokens"`
	Snapshots []*fileSnapshot   `json:"config_snapshots"`
	Sessions  []*fileSession    `json:"sessions"`
}

type fileToken struct {
	TokenHash string
	Purpose   string
	CreatedAt int64
	ExpiresAt int64
	UsedBy    string
	Revoked   bool
}

type fileSnapshot struct {
	DeviceID string
	Version  int64
	Payload  string
}

type fileSession struct {
	TokenHash string
	IP        string
	ExpiresAt int64
}

// OpenFile opens (creating if needed) the JSON file store rooted at dir.
func OpenFile(dir string) (Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("store: data dir: %w", err)
	}
	db := &fileDB{
		dir: dir,
		d:   persisted{Settings: map[string]string{}},
	}
	raw, err := os.ReadFile(db.path())
	if errors.Is(err, os.ErrNotExist) {
		if err := db.flushLocked(); err != nil {
			return nil, err
		}
		return db, nil
	}
	if err != nil {
		return nil, err
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &db.d); err != nil {
			return nil, fmt.Errorf("store: state file corrupted: %w", err)
		}
	}
	if db.d.Settings == nil {
		db.d.Settings = map[string]string{}
	}
	return db, nil
}

func (s *fileDB) path() string { return filepath.Join(s.dir, "frphk-state.json") }

// flushLocked writes the whole dataset atomically. Callers hold s.mu.
func (s *fileDB) flushLocked() error {
	raw, err := json.MarshalIndent(&s.d, "", " ")
	if err != nil {
		return err
	}
	return osWriteFileAtomic(s.path(), raw, 0o600)
}

func (s *fileDB) Close() error { return nil }

// ---- settings ----

func (s *fileDB) Setting(key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.d.Settings[key]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}

func (s *fileDB) SetSetting(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.d.Settings[key] = value
	return s.flushLocked()
}

// ---- devices ----

func (s *fileDB) CreateDevice(d *Device) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d.CreatedAt = time.Now().Unix()
	s.d.Devices = append(s.d.Devices, d)
	return s.flushLocked()
}

func (s *fileDB) GetDevice(id string) (*Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.d.Devices {
		if d.ID == id {
			return d, nil
		}
	}
	return nil, ErrNotFound
}

func (s *fileDB) ListDevices() ([]*Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Device, len(s.d.Devices))
	copy(out, s.d.Devices)
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out, nil
}

func (s *fileDB) CountDevices() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.d.Devices), nil
}

func (s *fileDB) TouchDevice(id, platform, arch, version string, now int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.d.Devices {
		if d.ID == id {
			d.Platform, d.Arch, d.Version, d.LastSeen = platform, arch, version, now
			return s.flushLocked()
		}
	}
	return ErrNotFound
}

func (s *fileDB) RenameDevice(id, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.d.Devices {
		if d.ID == id {
			d.Name = name
			return s.flushLocked()
		}
	}
	return ErrNotFound
}

func (s *fileDB) RevokeDevice(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.d.Devices {
		if d.ID == id && d.RevokedAt == 0 {
			d.RevokedAt = time.Now().Unix()
			return s.flushLocked()
		}
	}
	return nil
}

func (s *fileDB) DeleteDevice(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.d.Devices[:0]
	for _, d := range s.d.Devices {
		if d.ID != id {
			out = append(out, d)
		}
	}
	s.d.Devices = out
	// Cascade.
	appOut := s.d.Apps[:0]
	for _, a := range s.d.Apps {
		if a.DeviceID != id {
			appOut = append(appOut, a)
		}
	}
	s.d.Apps = appOut
	visOut := s.d.Visitors[:0]
	for _, v := range s.d.Visitors {
		if v.DeviceID != id {
			visOut = append(visOut, v)
		}
	}
	s.d.Visitors = visOut
	snapOut := s.d.Snapshots[:0]
	for _, sn := range s.d.Snapshots {
		if sn.DeviceID != id {
			snapOut = append(snapOut, sn)
		}
	}
	s.d.Snapshots = snapOut
	return s.flushLocked()
}

// ---- apps ----

func (s *fileDB) CreateApp(a *App) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix()
	a.CreatedAt, a.UpdatedAt = now, now
	s.d.Apps = append(s.d.Apps, a)
	return s.flushLocked()
}

func (s *fileDB) GetApp(id string) (*App, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.d.Apps {
		if a.ID == id {
			return a, nil
		}
	}
	return nil, ErrNotFound
}

func (s *fileDB) ListAppsByDevice(deviceID string) ([]*App, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*App
	for _, a := range s.d.Apps {
		if a.DeviceID == deviceID {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out, nil
}

func (s *fileDB) ListAllApps() ([]*App, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*App, len(s.d.Apps))
	copy(out, s.d.Apps)
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out, nil
}

func (s *fileDB) UpdateApp(a *App) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a.UpdatedAt = time.Now().Unix()
	for i, cur := range s.d.Apps {
		if cur.ID == a.ID {
			s.d.Apps[i] = a
			return s.flushLocked()
		}
	}
	return ErrNotFound
}

func (s *fileDB) DeleteApp(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.d.Apps[:0]
	for _, a := range s.d.Apps {
		if a.ID != id {
			out = append(out, a)
		}
	}
	s.d.Apps = out
	visOut := s.d.Visitors[:0]
	for _, v := range s.d.Visitors {
		if v.TargetAppID != id {
			visOut = append(visOut, v)
		}
	}
	s.d.Visitors = visOut
	return s.flushLocked()
}

// ---- visitors ----

func (s *fileDB) CreateVisitor(v *Visitor) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix()
	v.CreatedAt, v.UpdatedAt = now, now
	s.d.Visitors = append(s.d.Visitors, v)
	return s.flushLocked()
}

func (s *fileDB) GetVisitor(id string) (*Visitor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.d.Visitors {
		if v.ID == id {
			return v, nil
		}
	}
	return nil, ErrNotFound
}

func (s *fileDB) ListVisitorsByDevice(deviceID string) ([]*Visitor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*Visitor
	for _, v := range s.d.Visitors {
		if v.DeviceID == deviceID {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out, nil
}

func (s *fileDB) ListAllVisitors() ([]*Visitor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Visitor, len(s.d.Visitors))
	copy(out, s.d.Visitors)
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out, nil
}

func (s *fileDB) UpdateVisitor(v *Visitor) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v.UpdatedAt = time.Now().Unix()
	for i, cur := range s.d.Visitors {
		if cur.ID == v.ID {
			s.d.Visitors[i] = v
			return s.flushLocked()
		}
	}
	return ErrNotFound
}

func (s *fileDB) DeleteVisitor(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.d.Visitors[:0]
	for _, v := range s.d.Visitors {
		if v.ID != id {
			out = append(out, v)
		}
	}
	s.d.Visitors = out
	return s.flushLocked()
}

// ---- enroll tokens ----

func (s *fileDB) CreateEnrollToken(tokenHash, purpose string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix()
	s.d.Tokens = append(s.d.Tokens, &fileToken{
		TokenHash: tokenHash, Purpose: purpose, CreatedAt: now,
		ExpiresAt: now + int64(ttl.Seconds()),
	})
	return s.flushLocked()
}

func (s *fileDB) GetEnrollTokenByHash(hash string) (string, bool, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.d.Tokens {
		if t.TokenHash == hash {
			return t.UsedBy, time.Now().Unix() > t.ExpiresAt, t.Revoked, nil
		}
	}
	return "", false, false, ErrNotFound
}

func (s *fileDB) ConsumeEnrollToken(hash, deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix()
	for _, t := range s.d.Tokens {
		if t.TokenHash == hash && t.UsedBy == "" && !t.Revoked && t.ExpiresAt >= now {
			t.UsedBy = deviceID
			return s.flushLocked()
		}
	}
	return ErrNotFound
}

func (s *fileDB) RevokeEnrollToken(hash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.d.Tokens {
		if t.TokenHash == hash {
			t.Revoked = true
			return s.flushLocked()
		}
	}
	return nil
}

func (s *fileDB) PurgeExpiredEnrollTokens() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	deadline := time.Now().Unix() - 86400
	out := s.d.Tokens[:0]
	for _, t := range s.d.Tokens {
		if t.ExpiresAt >= deadline {
			out = append(out, t)
		}
	}
	s.d.Tokens = out
	return s.flushLocked()
}

func (s *fileDB) ListEnrollTokens() ([]*EnrollToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix()
	var out []*EnrollToken
	for _, t := range s.d.Tokens {
		if t.UsedBy == "" && !t.Revoked && t.ExpiresAt >= now {
			out = append(out, &EnrollToken{
				ID: 0, TokenHash: t.TokenHash, Purpose: t.Purpose,
				CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

// ---- config versions ----

func (s *fileDB) BumpConfigVersion(deviceID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.d.Devices {
		if d.ID == deviceID {
			d.ConfigVersion++
			if err := s.flushLocked(); err != nil {
				return 0, err
			}
			return d.ConfigVersion, nil
		}
	}
	return 0, ErrNotFound
}

func (s *fileDB) SaveConfigSnapshot(deviceID string, version int64, payload []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Replace or append.
	replaced := false
	for _, sn := range s.d.Snapshots {
		if sn.DeviceID == deviceID && sn.Version == version {
			sn.Payload = string(payload)
			replaced = true
			break
		}
	}
	if !replaced {
		s.d.Snapshots = append(s.d.Snapshots, &fileSnapshot{
			DeviceID: deviceID, Version: version, Payload: string(payload),
		})
	}
	// Keep the last three versions per device.
	keep := map[string]map[int64]bool{}
	for _, sn := range s.d.Snapshots {
		if keep[sn.DeviceID] == nil {
			keep[sn.DeviceID] = map[int64]bool{}
		}
		keep[sn.DeviceID][sn.Version] = true
	}
	for dev, vers := range keep {
		list := make([]int64, 0, len(vers))
		for v := range vers {
			list = append(list, v)
		}
		sort.Slice(list, func(i, j int) bool { return list[i] > list[j] })
		if len(list) > 3 {
			for _, old := range list[3:] {
				out := s.d.Snapshots[:0]
				for _, sn := range s.d.Snapshots {
					if !(sn.DeviceID == dev && sn.Version == old) {
						out = append(out, sn)
					}
				}
				s.d.Snapshots = out
			}
		}
	}
	return s.flushLocked()
}

func (s *fileDB) LatestConfigSnapshot(deviceID string) ([]byte, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best *fileSnapshot
	for _, sn := range s.d.Snapshots {
		if sn.DeviceID == deviceID && (best == nil || sn.Version > best.Version) {
			best = sn
		}
	}
	if best == nil {
		return nil, 0, ErrNotFound
	}
	return []byte(best.Payload), best.Version, nil
}

// ---- sessions ----

func (s *fileDB) CreateSession(tokenHash, ip string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.d.Sessions = append(s.d.Sessions, &fileSession{
		TokenHash: tokenHash, IP: ip,
		ExpiresAt: time.Now().Unix() + int64(ttl.Seconds()),
	})
	return s.flushLocked()
}

func (s *fileDB) SessionValid(tokenHash string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix()
	for _, sess := range s.d.Sessions {
		if sess.TokenHash == tokenHash {
			if now > sess.ExpiresAt {
				_ = s.removeSessionLocked(tokenHash)
				return false, nil
			}
			sess.ExpiresAt = now + int64((12 * time.Hour).Seconds())
			return true, s.flushLocked()
		}
	}
	return false, nil
}

func (s *fileDB) DeleteSession(tokenHash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.removeSessionLocked(tokenHash)
}

func (s *fileDB) removeSessionLocked(tokenHash string) error {
	out := s.d.Sessions[:0]
	for _, sess := range s.d.Sessions {
		if sess.TokenHash != tokenHash {
			out = append(out, sess)
		}
	}
	s.d.Sessions = out
	return s.flushLocked()
}

func (s *fileDB) PurgeSessions() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix()
	out := s.d.Sessions[:0]
	for _, sess := range s.d.Sessions {
		if sess.ExpiresAt >= now {
			out = append(out, sess)
		}
	}
	s.d.Sessions = out
	return s.flushLocked()
}

// osWriteFileAtomic writes data via temp file + rename.
func osWriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
