//go:build frphk_nosqlite

package store

// Open selects the JSON file store. This build tag exists for processor
// architectures that the pure-Go SQLite driver cannot build for (the
// linux/mips family and a few niche targets). The behavior of the Store
// interface is identical; use `-tags frphk_nosqlite` when cross-compiling
// for those targets.
func Open(path string) (Store, error) {
	return OpenFile(path)
}
