// Package store provides the server's SQLite persistence layer.
//
// The store is intentionally small: devices, applications, visitors,
// enrollment tokens, admin settings and config snapshots. The forwarding
// hot path never touches this package; configuration changes are rare
// and read paths are served from in-memory state in the server package.
//go:build !frphk_nosqlite

package store

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

// sqliteDB is the SQLite-backed implementation of Store.
type sqliteDB struct {
	db *sql.DB
}

// OpenSQLite opens (creating if needed) the SQLite database at path and
// applies migrations.
func OpenSQLite(path string) (*sqliteDB, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}
	// SQLite in WAL mode serializes writers; a single connection avoids
	// SQLITE_BUSY contention entirely. The data plane never opens
	// connections here, so one connection is enough.
	db.SetMaxOpenConns(1)
	s := &sqliteDB{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *sqliteDB) Close() error { return s.db.Close() }

var migrations = []string{
	// v1: initial schema
	`
	CREATE TABLE IF NOT EXISTS settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);
	CREATE TABLE IF NOT EXISTS devices (
		id             TEXT PRIMARY KEY,
		name           TEXT NOT NULL,
		pubkey         BLOB NOT NULL,
		platform       TEXT NOT NULL DEFAULT '',
		arch           TEXT NOT NULL DEFAULT '',
		version        TEXT NOT NULL DEFAULT '',
		note           TEXT NOT NULL DEFAULT '',
		config_version INTEGER NOT NULL DEFAULT 0,
		created_at     INTEGER NOT NULL,
		last_seen      INTEGER NOT NULL DEFAULT 0,
		revoked_at     INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE IF NOT EXISTS apps (
		id              TEXT PRIMARY KEY,
		device_id       TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
		name            TEXT NOT NULL,
		kind            TEXT NOT NULL,
		local_addr      TEXT NOT NULL,
		remote_port     INTEGER NOT NULL DEFAULT 0,
		subdomain       TEXT NOT NULL DEFAULT '',
		domains         TEXT NOT NULL DEFAULT '[]',
		secret_hash     TEXT NOT NULL DEFAULT '',
		max_mbps        INTEGER NOT NULL DEFAULT 0,
		health_enabled  INTEGER NOT NULL DEFAULT 0,
		health_interval INTEGER NOT NULL DEFAULT 30,
		enabled         INTEGER NOT NULL DEFAULT 1,
		created_at      INTEGER NOT NULL,
		updated_at      INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_apps_device ON apps(device_id);
	CREATE TABLE IF NOT EXISTS visitors (
		id               TEXT PRIMARY KEY,
		device_id        TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
		name             TEXT NOT NULL,
		target_device_id TEXT NOT NULL,
		target_app_id    TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
		secret_hash      TEXT NOT NULL DEFAULT '',
		bind_addr        TEXT NOT NULL DEFAULT '127.0.0.1',
		local_port       INTEGER NOT NULL,
		enabled          INTEGER NOT NULL DEFAULT 1,
		created_at       INTEGER NOT NULL,
		updated_at       INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_visitors_device ON visitors(device_id);
	CREATE TABLE IF NOT EXISTS enroll_tokens (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		token_hash TEXT NOT NULL UNIQUE,
		purpose    TEXT NOT NULL DEFAULT 'device',
		created_at INTEGER NOT NULL,
		expires_at INTEGER NOT NULL,
		used_by    TEXT NOT NULL DEFAULT '',
		revoked    INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE IF NOT EXISTS config_snapshots (
		device_id  TEXT NOT NULL,
		version    INTEGER NOT NULL,
		payload    TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		PRIMARY KEY (device_id, version)
	);
	CREATE TABLE IF NOT EXISTS migrations (
		version    INTEGER PRIMARY KEY,
		applied_at INTEGER NOT NULL
	);
	`,
	// v2: admin console sessions
	`
	CREATE TABLE IF NOT EXISTS sessions (
		token_hash TEXT PRIMARY KEY,
		ip         TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		expires_at INTEGER NOT NULL
	);
	`,
	// v3: browser smart-direct (web P2P) app settings
	`
	ALTER TABLE apps ADD COLUMN p2p_enabled INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE apps ADD COLUMN p2p_hide_origin INTEGER NOT NULL DEFAULT 0;
	`,
}

func (s *sqliteDB) migrate() error {
	if _, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS migrations (
			version    INTEGER PRIMARY KEY,
			applied_at INTEGER NOT NULL
		)`); err != nil {
		return fmt.Errorf("store: migrations table: %w", err)
	}
	var current int
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(version),0) FROM migrations`).Scan(&current); err != nil {
		return fmt.Errorf("store: read migration version: %w", err)
	}
	for i, m := range migrations {
		v := i + 1
		if v <= current {
			continue
		}
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(m); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("store: migration %d: %w", v, err)
		}
		if _, err := tx.Exec(`INSERT INTO migrations(version, applied_at) VALUES(?, unixepoch())`, v); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("store: record migration %d: %w", v, err)
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
