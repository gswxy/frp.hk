//go:build linux

package service

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const systemdUnitTemplate = `# Installed by FRP.HK. Changes may be overwritten on reinstall.
[Unit]
Description=%s
Documentation=https://github.com/gswxy/frp.hk
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s %s
Restart=always
RestartSec=5
# Bound resource policy: a tunneling daemon must survive, but must not
# consume unbounded resources on small devices.
LimitNOFILE=65535
MemoryMax=512M
Nice=-5

[Install]
WantedBy=multi-user.target
`

func systemdPath(name string) string {
	return filepath.Join("/etc/systemd/system", name+".service")
}

// Install registers the service with systemd and enables it.
func Install(o Options) error {
	if err := EnsureRoot(); err != nil {
		return err
	}
	if !isSystemd() {
		return fmt.Errorf("systemd not detected; install the service manually for your init system")
	}
	unit := fmt.Sprintf(systemdUnitTemplate, o.Description, o.BinaryPath,
		strings.Join(shellQuoteAll(o.Args), " "))
	if err := os.WriteFile(systemdPath(o.Name), []byte(unit), 0o644); err != nil {
		return fmt.Errorf("write unit: %w", err)
	}
	if err := run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	return run("systemctl", "enable", o.Name+".service")
}

// Uninstall stops and removes the service.
func Uninstall(name string) error {
	if err := EnsureRoot(); err != nil {
		return err
	}
	_ = run("systemctl", "stop", name+".service")
	_ = run("systemctl", "disable", name+".service")
	if err := os.Remove(systemdPath(name)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return run("systemctl", "daemon-reload")
}

// Start starts the service.
func Start(name string) error {
	if err := EnsureRoot(); err != nil {
		return err
	}
	return run("systemctl", "start", name+".service")
}

// Stop stops the service.
func Stop(name string) error {
	if err := EnsureRoot(); err != nil {
		return err
	}
	return run("systemctl", "stop", name+".service")
}

// Status returns a one-line service state.
func Status(name string) (string, error) {
	out, err := exec.Command("systemctl", "is-active", name+".service").Output()
	state := strings.TrimSpace(string(out))
	if state == "" {
		state = "unknown"
	}
	return state, err
}

func run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func shellQuoteAll(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = "'" + strings.ReplaceAll(a, "'", "'\\''") + "'"
	}
	return out
}
