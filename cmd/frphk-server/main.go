// frphk-server is the FRP.HK server binary: control plane, public data
// plane and the embedded admin console.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/gswxy/frp.hk/internal/service"
	"github.com/gswxy/frp.hk/internal/version"
	"github.com/gswxy/frp.hk/server"
)

const defaultConfigPath = "/etc/frphk/server.toml"

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "run":
		err = cmdRun(log)
	case "init":
		err = cmdInit()
	case "service":
		err = cmdService(log)
	case "version", "--version":
		fmt.Printf("frphk-server %s (commit %s, built %s)\n", version.Full(), version.Commit, version.Date)
	case "help", "--help", "-h":
		usage()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		log.Error("command failed", "err", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `frphk-server — FRP.HK server

Usage:
  frphk-server run [--config PATH]       start the server (foreground)
  frphk-server init [--config PATH]      write a default config file
  frphk-server service install|uninstall|start|stop|status
                                         manage the native system service
  frphk-server version

Flags for `+"`run`"+` and `+"`init`"+`:
  --config PATH    config file (default `+defaultConfigPath+`; ./server.toml is tried first)

First run: the server prints a one-time setup code; open the admin console
(the port configured as web_bind) to set the administrator password.
`)
}

func cmdRun(log *slog.Logger) error {
	cfg, cfgPath, dataDir, err := loadServerConfig()
	if err != nil {
		return err
	}
	// Optional soft memory ceiling for small hosts (pure-Go SQLite has a
	// non-trivial baseline; the limit keeps RSS bounded without hard
	// failing allocations).
	if cfg.Server.MemoryLimitMB > 0 {
		debug.SetMemoryLimit(int64(cfg.Server.MemoryLimitMB) << 20)
		log.Info("Go soft memory limit", "bytes", debug.SetMemoryLimit(-1))
	}
	if lvl := cfg.Log.Level; lvl == "debug" {
		log = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv, err := server.New(cfg, log)
	if err != nil {
		return err
	}
	srv.SetConfigPath(cfgPath)
	log.Info("frphk-server starting",
		"version", version.Full(),
		"data_dir", dataDir,
		"console", "http(s)://<this-host>:"+portOnly(cfg.Server.WebBind))
	defer srv.Close()
	return srv.Run(ctx)
}

func cmdInit() error {
	cfg, cfgPath, _, err := loadServerConfig()
	if err != nil {
		return err
	}
	if err := cfg.SaveConfig(cfgPath); err != nil {
		return err
	}
	fmt.Printf("config written: %s\n", cfgPath)
	return nil
}

func cmdService(log *slog.Logger) error {
	if len(os.Args) < 3 {
		return errors.New("service: specify install|uninstall|start|stop|status")
	}
	exe, err := service.ExecutablePath()
	if err != nil {
		return err
	}
	opts := service.Options{
		Name:        "frphk-server",
		DisplayName: "FRP.HK Server",
		Description: "FRP.HK network engine server (control plane and public forwarding)",
		BinaryPath:  exe,
		Args:        []string{"run"},
	}
	action := os.Args[2]
	switch action {
	case "install":
		return service.Install(opts)
	case "uninstall":
		return service.Uninstall(opts.Name)
	case "start":
		return service.Start(opts.Name)
	case "stop":
		return service.Stop(opts.Name)
	case "status":
		state, err := service.Status(opts.Name)
		fmt.Printf("frphk-server service: %s\n", state)
		return err
	default:
		return fmt.Errorf("service: unknown action %q", action)
	}
}

// loadServerConfig resolves the config path: --config flag, then
// ./server.toml, then the default location.
func loadServerConfig() (*server.Config, string, string, error) {
	cfgPath := defaultConfigPath
	dataDirOverride := ""
	args := os.Args[2:]
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--config":
			if i+1 >= len(args) {
				return nil, "", "", errors.New("--config requires a path")
			}
			cfgPath = args[i+1]
			i++
		case "--data-dir":
			if i+1 >= len(args) {
				return nil, "", "", errors.New("--data-dir requires a path")
			}
			dataDirOverride = args[i+1]
			i++
		}
	}
	if cfgPath == defaultConfigPath {
		if _, err := os.Stat("./server.toml"); err == nil {
			cfgPath = "./server.toml"
		} else if _, err := os.Stat(cfgPath); errors.Is(err, os.ErrNotExist) {
			// First boot: create a starter config so the operator can see
			// and adjust the defaults.
			if err := server.WriteDefaultConfig(cfgPath); err != nil {
				// No permission for the default path; fall back to cwd.
				cfgPath = "./server.toml"
				if err := server.WriteDefaultConfig(cfgPath); err != nil {
					return nil, "", "", err
				}
			}
			fmt.Fprintf(os.Stderr, "wrote starter config: %s\n", cfgPath)
		}
	}
	cfg, err := server.LoadConfig(cfgPath)
	if err != nil {
		return nil, "", "", err
	}
	if dataDirOverride != "" {
		cfg.Server.DataDir = dataDirOverride
	}
	return cfg, cfgPath, cfg.Server.DataDir, nil
}

func portOnly(bind string) string {
	if _, p, err := net.SplitHostPort(bind); err == nil {
		return p
	}
	return bind
}
