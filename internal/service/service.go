// Package service installs and controls the native OS service for
// frphk-server and frphk-client. Each GOOS implementation is constrained
// by build tags; this file declares the shared contract.
package service

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// Options describes one service to install.
type Options struct {
	Name        string   // short service name, e.g. "frphk-client"
	DisplayName string   // human-readable label
	Description string   // one-line description
	BinaryPath  string   // absolute path to the executable
	Args        []string // arguments passed to the executable
	// WorkingDir is optional (used by launchd and rc.d).
	WorkingDir string
}

// Detect returns the name of the service manager available on this host.
func Detect() string {
	switch runtime.GOOS {
	case "windows":
		return "windows-service"
	case "darwin":
		return "launchd"
	case "freebsd", "openbsd", "netbsd":
		return "rc.d"
	case "linux":
		if isSystemd() {
			return "systemd"
		}
		return "none"
	default:
		return "none"
	}
}

func isSystemd() bool {
	if _, err := os.Stat("/run/systemd/system"); err == nil {
		return true
	}
	if comm, err := os.ReadFile("/proc/1/comm"); err == nil && len(comm) > 0 {
		return string(comm[:len(comm)-1]) == "systemd" // strip newline
	}
	return false
}

// EnsureRoot fails when the current process cannot install services.
func EnsureRoot() error {
	if runtime.GOOS == "windows" {
		return nil // elevation is checked by the service manager itself
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("installing a system service requires root; re-run with sudo")
	}
	return nil
}

// ExecutablePath resolves the current executable as an absolute path.
func ExecutablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Abs(exe)
}
