//go:build !windows

package server

import "os"

func platformDefaultDataDir() string {
	// Prefer the FHS location when it exists or can be created (system
	// service installs); fall back to the working directory for ad-hoc
	// runs by unprivileged users.
	const fhs = "/var/lib/frphk"
	if st, err := os.Stat(fhs); err == nil && st.IsDir() {
		return fhs
	}
	if err := os.MkdirAll(fhs, 0o755); err == nil {
		return fhs
	}
	return "./frphk-data"
}
