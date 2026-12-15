// Package core exposes FRP.HK's authenticated mesh relay to platform VPNs.
// The application owns VPN consent, socket exclusion, routes and the packet
// interface. No local service, listener or subnet gateway is exposed here.
// Only gomobile-compatible types cross the public API.
package core

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gswxy/frp.hk/client"
)

// Engine owns one device identity. Store its state in a private application
// directory. Close releases live resources but preserves enrollment.
type Engine struct {
	mu        sync.Mutex
	client    *client.Client
	tunnel    packetTunnel
	id        string
	closed    bool
	current   *operation
	lastError string
}

type operation struct {
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	running bool
}

var (
	errClosed  = errors.New("mobile: engine closed")
	errBusy    = errors.New("mobile: an operation is already in progress")
	errStopped = errors.New("mobile: engine stopped")
)

// New loads a saved identity or prepares a new private state directory.
// Use the caller's path even when the OS has relocated the app container.
func New(stateDir string) (*Engine, error) {
	if stateDir == "" {
		return nil, errors.New("mobile: state directory required")
	}
	dir, err := filepath.Abs(stateDir)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	cfg, err := client.LoadClientConfig(filepath.Join(dir, "client.toml"))
	if errors.Is(err, os.ErrNotExist) {
		cfg = &client.ClientConfig{}
	} else if err != nil {
		return nil, err
	}
	cfg.StateDir = dir
	e := &Engine{}
	e.tunnel.setServer(cfg.Server)
	e.client, err = client.NewPacketClient(*cfg, slog.New(slog.DiscardHandler), &e.tunnel)
	if err != nil {
		return nil, err
	}
	if e.client.Enrolled() {
		if cfg.Server == "" {
			return nil, errors.New("mobile: enrolled device has no server configuration")
		}
		e.id = e.client.DeviceID()
	}
	return e, nil
}

func (e *Engine) begin(running bool) (*operation, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case e.closed:
		return nil, errClosed
	case e.current != nil:
		return nil, errBusy
	case running && e.id == "":
		return nil, errors.New("mobile: enroll before starting")
	case !running && e.id != "":
		return nil, errors.New("mobile: device already enrolled")
	}
	op := &operation{done: make(chan struct{}), running: running}
	if running {
		op.ctx, op.cancel = context.WithCancel(context.Background())
	} else {
		op.ctx, op.cancel = context.WithTimeout(context.Background(), 30*time.Second)
	}
	e.current = op
	e.lastError = ""
	return op, nil
}

func (e *Engine) finish(op *operation, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil && !errors.Is(op.ctx.Err(), context.Canceled) {
		if errors.Is(err, client.ErrRevoked) {
			e.lastError = "device revoked"
		} else if op.running {
			e.lastError = "device session ended"
		} else {
			e.lastError = "enrollment failed"
		}
	}
	op.cancel()
	e.current = nil
	close(op.done)
}

// Enroll consumes a one-time token over pinned TLS. Run it off the UI thread.
// Stop also cancels pending enrollment. Tokens are never written to disk.
func (e *Engine) Enroll(server, token, fingerprint, name string) error {
	if fingerprint == "" {
		return errors.New("mobile: verified server fingerprint required")
	}
	host, port, err := net.SplitHostPort(server)
	if err != nil || host == "" || port == "" {
		return errors.New("mobile: server must be host:port")
	}
	op, err := e.begin(false)
	if err != nil {
		return err
	}
	err = e.client.Enroll(op.ctx, server, token, fingerprint, name)
	if err == nil {
		e.mu.Lock()
		e.tunnel.setServer(server)
		e.id = e.client.DeviceID()
		e.mu.Unlock()
	}
	e.finish(op, err)
	return err
}

// Start starts the authenticated control session asynchronously. Wait for
// mesh_active in Status and apply the advertised host routes with OS consent.
func (e *Engine) Start() error {
	op, err := e.begin(true)
	if err != nil {
		return err
	}
	go func() {
		err := e.client.Run(op.ctx)
		e.finish(op, err)
	}()
	return nil
}

// Stop cancels pending network I/O and waits for the session to release
// its queues. It may be called concurrently with a blocked ReadPacket.
func (e *Engine) Stop() {
	e.mu.Lock()
	op := e.current
	e.mu.Unlock()
	if op != nil {
		op.cancel()
		<-op.done
	}
}

// Close permanently stops the engine. Reopen with New to resume later.
func (e *Engine) Close() {
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	e.Stop()
}

type status struct {
	Running    bool     `json:"running"`
	Enrolled   bool     `json:"enrolled"`
	Connected  bool     `json:"connected"`
	DeviceID   string   `json:"device_id"`
	MeshActive bool     `json:"mesh_active"`
	VirtualIP  string   `json:"virtual_ip"`
	CIDR       string   `json:"cidr"`
	MTU        int      `json:"mtu"`
	Routes     []string `json:"routes"`
	Received   int64    `json:"rx_packets"`
	Sent       int64    `json:"tx_packets"`
	Dropped    int64    `json:"dropped"`
	Denied     int64    `json:"acl_denied"`
	LastError  string   `json:"last_error"`
}

// Status returns a JSON snapshot with addresses, routes and packet counts.
// No tokens, key material, host paths or raw log messages are included.
func (e *Engine) Status() string {
	e.mu.Lock()
	s := status{Running: e.current != nil && e.current.running, Enrolled: e.id != "", DeviceID: e.id,
		LastError: e.lastError, Routes: []string{}}
	e.mu.Unlock()
	s.Connected = s.Running && e.client.Connected()
	if s.Connected {
		s.Received, s.Sent, s.Dropped, s.Denied, s.MeshActive = e.client.MeshStats()
		if network := e.tunnel.current.Load(); network != nil && s.MeshActive {
			s.VirtualIP, s.CIDR, s.MTU = network.local.String(), network.cidr, network.mtu
			s.Routes = network.routes
		} else {
			s.MeshActive = false
			if e.tunnel.rejected.Load() {
				s.LastError = "unsupported or unsafe mesh configuration"
			}
		}
	}
	s.Dropped += e.tunnel.dropped.Load()
	data, _ := json.Marshal(s)
	return string(data)
}

// WritePacket enqueues one complete outbound IPv4 packet from the system
// VPN interface. The caller may immediately reuse its buffer.
func (e *Engine) WritePacket(packet []byte) error {
	return e.tunnel.enqueue(packet)
}

// ReadPacket returns one packet for delivery to the OS. A timeout returns
// nil without an error. Use zero to poll and a maximum of 60,000 ms to wait.
func (e *Engine) ReadPacket(timeoutMillis int) ([]byte, error) {
	if timeoutMillis < 0 || timeoutMillis > 60000 {
		return nil, errors.New("mobile: timeout must be 0..60000 ms")
	}
	e.mu.Lock()
	op := e.current
	e.mu.Unlock()
	if op == nil || !op.running {
		return nil, errStopped
	}
	network := e.tunnel.current.Load()
	var incoming <-chan []byte
	var changed <-chan struct{}
	if network != nil {
		incoming = network.in
		changed = network.done
	}
	select {
	case packet := <-incoming:
		if network != e.tunnel.current.Load() {
			return nil, nil
		}
		return packet, nil
	default:
	}
	if timeoutMillis == 0 {
		return nil, nil
	}
	timer := time.NewTimer(time.Duration(timeoutMillis) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-op.ctx.Done():
		return nil, errStopped
	case <-changed:
		return nil, nil
	case <-timer.C:
		return nil, nil
	case packet := <-incoming:
		if network != e.tunnel.current.Load() {
			return nil, nil
		}
		return packet, nil
	}
}

func (p *packetTunnel) setServer(server string) {
	host, _, _ := net.SplitHostPort(server)
	ip, _ := netip.ParseAddr(host)
	p.server = ip.Unmap()
}
