// frphk-client is the FRP.HK background client. After enrollment it is
// fully managed by the server console; these commands are for installation,
// binding and troubleshooting.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/gswxy/frp.hk/client"
	"github.com/gswxy/frp.hk/internal/service"
	"github.com/gswxy/frp.hk/internal/version"
)

// defaultStateDir is the per-platform state location.
func defaultStateDir() string {
	switch runtime.GOOS {
	case "windows":
		if base := os.Getenv("ProgramData"); base != "" {
			return base + `\FRPHK`
		}
		return `.\frphk-data`
	case "darwin":
		return "/var/lib/frphk"
	default:
		return "/var/lib/frphk"
	}
}

func defaultConfigPath() string {
	switch runtime.GOOS {
	case "windows":
		if base := os.Getenv("ProgramData"); base != "" {
			return base + `\FRPHK\client.toml`
		}
		return `.\frphk-data\client.toml`
	default:
		return "/etc/frphk/client.toml"
	}
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	if len(os.Args) >= 2 && os.Args[1] == "version" {
		fmt.Printf("frphk-client %s (commit %s, built %s)\n", version.Full(), version.Commit, version.Date)
		return
	}

	// Under the Windows service control manager there are no arguments;
	// the service simply runs.
	if len(os.Args) < 2 {
		if isWindowsService() {
			if err := runWindowsService(log); err != nil {
				log.Error("service exited", "err", err)
				os.Exit(1)
			}
			return
		}
		usage()
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "run":
		err = cmdRun(log, os.Args[2:])
	case "enroll":
		err = cmdEnroll(log, os.Args[2:])
	case "service":
		err = cmdService(log)
	case "status":
		err = cmdStatus()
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
	fmt.Fprint(os.Stderr, `frphk-client — FRP.HK background client

Usage:
  frphk-client enroll --server HOST:PORT --token TOKEN [--fingerprint FP]
                      [--name NAME] [--state-dir DIR]
                                     bind this device to your server
  frphk-client run [--config PATH]   run the client (foreground)
  frphk-client service install|uninstall|start|stop|status
                                     manage the native system service
  frphk-client status                show enrollment status
  frphk-client version

The enrollment token and the server fingerprint are shown in the server
console when you click "添加设备 / Add device".
`)
}

func cmdRun(log *slog.Logger, args []string) error {
	cfgPath := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--config" && i+1 < len(args) {
			cfgPath = args[i+1]
			i++
		}
	}
	return runClient(log, cfgPath)
}

func clientLogger(fallback *slog.Logger, configured string) (*slog.Logger, error) {
	if configured == "" {
		return fallback, nil
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(configured)); err != nil {
		return nil, fmt.Errorf("client: log_level: %w", err)
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})), nil
}

// runClient loads configuration and serves until interrupted.
func runClient(log *slog.Logger, cfgPath string) error {
	if cfgPath == "" {
		cfgPath = defaultConfigPath()
	}
	if _, err := os.Stat(cfgPath); errors.Is(err, os.ErrNotExist) {
		// Fall back to a config next to the default state directory.
		alt := defaultStateDir() + "/client.toml"
		if _, err2 := os.Stat(alt); err2 == nil {
			cfgPath = alt
		} else {
			return fmt.Errorf("client config not found at %s; run `frphk-client enroll` first", cfgPath)
		}
	}
	cfg, err := client.LoadClientConfig(cfgPath)
	if err != nil {
		return err
	}
	log, err = clientLogger(log, cfg.LogLevel)
	if err != nil {
		return err
	}
	c, err := client.New(*cfg, log)
	if err != nil {
		return err
	}
	if !c.Enrolled() {
		return errors.New("device is not enrolled; run `frphk-client enroll` first")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return c.Run(ctx)
}

func cmdEnroll(log *slog.Logger, args []string) error {
	opts := struct {
		server      string
		token       string
		fingerprint string
		name        string
		stateDir    string
		p2p         bool
		transport   string
	}{stateDir: defaultStateDir()}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--server":
			i++
			if i < len(args) {
				opts.server = args[i]
			}
		case "--token":
			i++
			if i < len(args) {
				opts.token = args[i]
			}
		case "--fingerprint":
			i++
			if i < len(args) {
				opts.fingerprint = args[i]
			}
		case "--name":
			i++
			if i < len(args) {
				opts.name = args[i]
			}
		case "--state-dir":
			i++
			if i < len(args) {
				opts.stateDir = args[i]
			}
		case "--p2p":
			opts.p2p = true
		case "--transport":
			i++
			if i < len(args) {
				opts.transport = args[i]
			}
		}
	}
	if err := os.MkdirAll(opts.stateDir, 0o700); err != nil {
		return err
	}
	cfg := client.ClientConfig{
		Server:    opts.server,
		StateDir:  opts.stateDir,
		Name:      opts.name,
		P2P:       opts.p2p,
		Transport: opts.transport,
	}
	c, err := client.New(cfg, log)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := c.Enroll(ctx, opts.server, opts.token, opts.fingerprint, opts.name); err != nil {
		return err
	}
	fmt.Printf("enrolled as device %s\nconfig written: %s\nnext: `frphk-client service install && frphk-client service start`\n",
		c.DeviceID(), opts.stateDir+"/client.toml")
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
		Name:        "frphk-client",
		DisplayName: "FRP.HK Client",
		Description: "FRP.HK background client (publishes local applications and provides private access)",
		BinaryPath:  exe,
		Args:        []string{"run"},
	}
	switch os.Args[2] {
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
		fmt.Printf("frphk-client service: %s\n", state)
		return err
	default:
		return fmt.Errorf("service: unknown action %q", os.Args[2])
	}
}

func cmdStatus() error {
	cfgPath := defaultConfigPath()
	if _, err := os.Stat(cfgPath); errors.Is(err, os.ErrNotExist) {
		cfgPath = defaultStateDir() + "/state.json"
		if _, err := os.Stat(cfgPath); errors.Is(err, os.ErrNotExist) {
			fmt.Println("not enrolled")
			return nil
		}
		fmt.Printf("state: %s\n", cfgPath)
		return nil
	}
	cfg, err := client.LoadClientConfig(cfgPath)
	if err != nil {
		return err
	}
	c, err := client.New(*cfg, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err != nil {
		return err
	}
	if !c.Enrolled() {
		fmt.Println("not enrolled")
		return nil
	}
	fmt.Printf("device: %s\nserver: %s\n", c.DeviceID(), cfg.Server)
	return nil
}
