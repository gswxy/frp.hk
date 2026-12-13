//go:build freebsd || openbsd || netbsd

package service

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const rcdTemplate = `#!/bin/sh
# Installed by FRP.HK.

# PROVIDE: %s
# REQUIRE: DAEMON NETWORKING

. /etc/rc.subr

name="%s"
rcvar="%s_enable"
command="%s"
command_args="%s"

load_rc_config $name
run_rc_command "$1"
`

func rcdPath(name string) string {
	return filepath.Join("/usr/local/etc/rc.d", name)
}

// Install writes the rc.d script and enables it in rc.conf.d.
func Install(o Options) error {
	if err := EnsureRoot(); err != nil {
		return err
	}
	script := fmt.Sprintf(rcdTemplate, o.Name, o.Name, o.Name, o.BinaryPath,
		strings.Join(o.Args, " "))
	if err := os.WriteFile(rcdPath(o.Name), []byte(script), 0o755); err != nil {
		return fmt.Errorf("write rc.d script: %w", err)
	}
	confDir := "/etc/rc.conf.d"
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		return err
	}
	conf := filepath.Join(confDir, o.Name)
	entry := fmt.Sprintf("%s_enable=\"YES\"\n%s_command=\"%s\"\n", o.Name, o.Name, o.BinaryPath)
	return os.WriteFile(conf, []byte(entry), 0o644)
}

// Uninstall removes the rc.d script.
func Uninstall(name string) error {
	if err := EnsureRoot(); err != nil {
		return err
	}
	_ = exec.Command(rcdPath(name), "stop").Run()
	_ = os.Remove(filepath.Join("/etc/rc.conf.d", name))
	return os.Remove(rcdPath(name))
}

// Start starts the service.
func Start(name string) error { return exec.Command(rcdPath(name), "start").Run() }

// Stop stops the service.
func Stop(name string) error { return exec.Command(rcdPath(name), "stop").Run() }

// Status returns the service state line.
func Status(name string) (string, error) {
	out, err := exec.Command(rcdPath(name), "status").CombinedOutput()
	return strings.TrimSpace(string(out)), err
}
