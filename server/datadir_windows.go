//go:build windows

package server

import (
	"os"
	"path/filepath"
)

func platformDefaultDataDir() string {
	if base := os.Getenv("ProgramData"); base != "" {
		return filepath.Join(base, "FRPHK")
	}
	return `.\frphk-data`
}
