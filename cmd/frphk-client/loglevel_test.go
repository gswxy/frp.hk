package main

import (
	"log/slog"
	"testing"
)

func TestClientLogLevel(t *testing.T) {
	fallback := slog.Default()
	if logger, err := clientLogger(fallback, ""); err != nil || logger != fallback {
		t.Fatal("empty log_level should preserve default logger")
	}
	for name, level := range map[string]slog.Level{
		"debug": slog.LevelDebug, "INFO": slog.LevelInfo,
		"Warn": slog.LevelWarn, "error": slog.LevelError,
	} {
		log, err := clientLogger(fallback, name)
		if err != nil || !log.Enabled(t.Context(), level) || log.Enabled(t.Context(), level-1) {
			t.Fatalf("wrong log_level for %q: %v", name, err)
		}
	}
	if _, err := clientLogger(fallback, "verbose"); err == nil {
		t.Fatal("invalid log_level accepted")
	}
}
