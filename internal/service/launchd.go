//go:build darwin

package service

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const launchdTemplate = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>%s
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>%s</string>
  <key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`

func plistPath(name string) string {
	return filepath.Join("/Library/LaunchDaemons", "hk.frp."+name+".plist")
}

func label(name string) string { return "hk.frp." + name }

// Install writes the launchd plist and loads the daemon.
func Install(o Options) error {
	if err := EnsureRoot(); err != nil {
		return err
	}
	var args strings.Builder
	for _, a := range o.Args {
		fmt.Fprintf(&args, "\n    <string>%s</string>", xmlEscape(a))
	}
	logPath := fmt.Sprintf("/var/log/%s.log", o.Name)
	plist := fmt.Sprintf(launchdTemplate, label(o.Name), o.BinaryPath, args.String(), logPath, logPath)
	if err := os.WriteFile(plistPath(o.Name), []byte(plist), 0o644); err != nil {
		return fmt.Errorf("write plist: %w", err)
	}
	return exec.Command("launchctl", "load", "-w", plistPath(o.Name)).Run()
}

// Uninstall unloads and removes the daemon.
func Uninstall(name string) error {
	if err := EnsureRoot(); err != nil {
		return err
	}
	_ = exec.Command("launchctl", "unload", "-w", plistPath(name)).Run()
	return os.Remove(plistPath(name))
}

// Start kicks the daemon.
func Start(name string) error {
	return exec.Command("launchctl", "start", label(name)).Run()
}

// Stop stops the daemon (launchd restarts it only at next load).
func Stop(name string) error {
	return exec.Command("launchctl", "stop", label(name)).Run()
}

// Status reports whether the daemon is loaded.
func Status(name string) (string, error) {
	out, err := exec.Command("launchctl", "list", label(name)).Output()
	if err != nil {
		return "not loaded", nil
	}
	return strings.TrimSpace(string(out)), nil
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;")
	return r.Replace(s)
}
