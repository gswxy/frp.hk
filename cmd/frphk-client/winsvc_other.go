//go:build !windows

package main

import "log/slog"

// isWindowsService is only meaningful on Windows.
func isWindowsService() bool { return false }

func runWindowsService(_ *slog.Logger) error {
	return nil // unreachable on non-Windows platforms
}
