//go:build windows

package main

import (
	"log/slog"

	"github.com/gswxy/frp.hk/internal/service"
)

// isWindowsService reports whether we were started by the SCM.
func isWindowsService() bool {
	isSvc, err := service.IsWindowsService()
	if err != nil {
		return false
	}
	return isSvc
}

func runWindowsService(log *slog.Logger) error {
	return service.RunService("frphk-client", func(stop <-chan struct{}) error {
		return runClient(log, "")
	})
}
