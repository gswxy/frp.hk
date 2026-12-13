//go:build !frphk_nosqlite

package store

import "fmt"

// Open selects the SQLite-backed store (the default on every platform the
// pure-Go driver supports).
func Open(path string) (Store, error) {
	db, err := OpenSQLite(path)
	if err != nil {
		return nil, err
	}
	return db, nil
}

var _ = fmt.Sprintf
