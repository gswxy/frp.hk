// Package client implements the FRP.HK background client: it connects to
// the user's server, applies the authoritative configuration atomically,
// serves forwarded applications and provides private-access endpoints.
package client

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gswxy/frp.hk/internal/auth"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/transport"
	"github.com/gswxy/frp.hk/internal/util"
	"github.com/gswxy/frp.hk/internal/version"
)

// ClientConfig is the on-disk client configuration (client.toml).
type ClientConfig struct {
	Server      string `toml:"server"`      // host:port of the server control plane
	Fingerprint string `toml:"fingerprint"` // pinned server certificate fingerprint
	StateDir    string `toml:"state_dir"`   // identity + last-good config storage
	Name        string `toml:"name"`        // display name used at enrollment
	LogLevel    string `toml:"log_level"`
	// Transport selects the control-plane wire: "tcp" (TLS+TCP, default)
	// or "quic" (QUIC/UDP) when the server enables it.
	Transport string `toml:"transport,omitempty"`
	// P2P enables direct device-to-device paths (hole punching with relay
	// fallback). Direct paths are only ever used after server
	// authorization.
	P2P bool `toml:"p2p,omitempty"`
}

// state is the persisted device identity and last-known-good configuration.
// On boot the client serves the last-known-good configuration even before
// it can reach the server, then reconciles once connected.
type state struct {
	DeviceID      string          `json:"device_id"`
	Fingerprint   string          `json:"fingerprint"`
	ConfigVersion int64           `json:"config_version"`
	Config        json.RawMessage `json:"config,omitempty"`
}

// Client is one device's background service.
type Client struct {
	cfg   ClientConfig
	log   *slog.Logger
	ident *auth.Identity
	st    state

	link atomic.Pointer[transport.Link]
	wg   sync.WaitGroup

	mu            sync.Mutex
	active        map[string]*appRuntime
	visitors      map[string]*visitorRuntime
	pending       map[string]chan streamPair // visitor ConnID → awaiting complete stream pair
	visitorParts  map[string]*streamPair     // visitor streams arrived before their counterpart
	visitorParked map[string]streamPair      // complete pairs that arrived before the waiter
	relayParts    map[string]*relayJoin      // provider-side relay pairs keyed by ConnID

	healthState map[string]bool // appID → last LocalOK

	// hybrid kernel subsystems (nil until first connect when P2P is on)
	path    *pathAgent
	peers   *peerManager
	mesh    *meshEngine
	webprov *webProvider
}

// New creates a client bound to a state directory.
func New(cfg ClientConfig, log *slog.Logger) (*Client, error) {
	if cfg.StateDir == "" {
		return nil, errors.New("client: state_dir required")
	}
	c := &Client{
		cfg:            cfg,
		log:            log,
		active:         make(map[string]*appRuntime),
		visitors:       make(map[string]*visitorRuntime),
		pending:        make(map[string]chan streamPair),
		visitorParts:   make(map[string]*streamPair),
		visitorParked:  make(map[string]streamPair),
		relayParts:     make(map[string]*relayJoin),
		healthState:    make(map[string]bool),
	}
	if err := c.loadState(); err != nil {
		return nil, err
	}
	c.path = &pathAgent{c: c}
	c.peers = newPeerManager(c)
	c.mesh = newMeshEngine(c)
	c.webprov = newWebProvider(c)
	c.peers.SetMeshSink(c.mesh.SetPeerConn)
	return c, nil
}

func (c *Client) loadState() error {
	id, generated, err := auth.LoadOrGenerate(c.keyPath())
	if err != nil {
		return err
	}
	c.ident = id
	stPath := c.statePath()
	raw, err := readFile(stPath)
	if errors.Is(err, errNotExist) {
		if generated {
			return nil // fresh device; enrollment will fill in the rest
		}
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &c.st); err != nil {
		return fmt.Errorf("client: state file corrupted (%s): %w", stPath, err)
	}
	c.ident.DeviceID = c.st.DeviceID
	return nil
}

// saveState atomically persists identity metadata and last-good config.
func (c *Client) saveState() error {
	raw, err := json.MarshalIndent(&c.st, "", "  ")
	if err != nil {
		return err
	}
	return util.AtomicWrite(c.statePath(), raw, 0o600)
}

func (c *Client) keyPath() string   { return c.cfg.StateDir + "/device.key" }
func (c *Client) statePath() string { return c.cfg.StateDir + "/state.json" }

// probePort is the server's UDP probe port, derived from the control
// port (probe = control+1 by the default server config). The server also
// reports it inside auth replies when it differs.
var defaultProbeOffset = 1

func (c *Client) probePort() int {
	_, p, err := net.SplitHostPort(c.cfg.Server)
	if err != nil {
		return 0
	}
	n := 0
	for _, ch := range p {
		if ch < '0' || ch > '9' {
			return 0
		}
		n = n*10 + int(ch-'0')
	}
	return n + defaultProbeOffset
}

func (c *Client) version() string { return version.Full() }

// Enrolled reports whether the device has completed enrollment.
func (c *Client) Enrolled() bool {
	return c.st.DeviceID != "" && c.st.Fingerprint != ""
}

// Run blocks serving the device until ctx is cancelled or a fatal
// condition (revocation, corrupted state) makes retrying pointless.
func (c *Client) Run(ctx context.Context) error {
	if !c.Enrolled() {
		return errors.New("client: device is not enrolled yet; run `frphk-client enroll` first")
	}
	backoff := time.Second
	const maxBackoff = 60 * time.Second
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := c.connectOnce(ctx)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, errRevoked):
			return fmt.Errorf("client: this device has been revoked on the server; unenroll it or remove the state directory: %w", err)
		case err != nil:
			// Network changed while we were down? Retry immediately.
			c.log.Warn("connection lost, retrying", "after", backoff, "err", err)
		}
		// Jittered exponential backoff prevents reconnect storms.
		sleep := backoff + time.Duration(util.RandomID(2)[0])*backoff/128
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(sleep):
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

var errRevoked = errors.New("device revoked")

// connectOnce performs one full connect → auth → serve cycle.
func (c *Client) connectOnce(ctx context.Context) error {
	tlsCfg, err := transport.ClientTLSConfig(c.st.Fingerprint)
	if err != nil {
		return err
	}

	var sess transport.Link
	if c.cfg.Transport == "quic" {
		sess, err = transport.DialQuic(ctx, c.cfg.Server, tlsCfg)
	} else {
		sess, err = c.dialTCP(ctx, tlsCfg)
	}
	if err != nil {
		return err
	}
	if !c.link.CompareAndSwap(nil, &sess) {
		_ = sess.Close()
		return nil // a newer connection exists; exit quietly
	}
	defer func() {
		c.link.CompareAndSwap(&sess, nil)
		_ = sess.Close()
	}()

	// Identify.
	req := protocol.AuthRequest{
		DeviceID:      c.st.DeviceID,
		Platform:      runtime.GOOS,
		Arch:          runtime.GOARCH,
		Version:       version.Full(),
		ConfigVersion: c.st.ConfigVersion,
	}
	if err := sess.Send(protocol.TypeAuthRequest, &req); err != nil {
		return err
	}
	challenge, err := expectFrame(sess, protocol.TypeAuthChallenge)
	if err != nil {
		return err
	}
	var ch protocol.AuthChallenge
	if err := protocol.Unmarshal(challenge.Body, &ch); err != nil {
		return err
	}
	proof := auth.SignProof(c.ident.Priv, c.st.DeviceID, ch.Nonce)
	if err := sess.Send(protocol.TypeAuthProof, &protocol.AuthProof{Signature: proof}); err != nil {
		return err
	}
	replyF, err := expectFrame(sess, protocol.TypeAuthReply)
	if err != nil {
		return err
	}
	var reply protocol.AuthReply
	if err := protocol.Unmarshal(replyF.Body, &reply); err != nil {
		return err
	}
	if !reply.OK {
		if reply.Code == protocol.CodeAuthRevoked {
			return errRevoked
		}
		return fmt.Errorf("authentication failed: %s", reply.Code)
	}
	c.log.Info("connected", "server", c.cfg.Server, "device", c.st.DeviceID, "transport", sess.Transport())

	// Apply any configuration the server delivered with the auth reply.
	if len(reply.Config) > 0 && reply.ConfigVersion != c.st.ConfigVersion {
		if err := c.applyDocument(ctx, reply.ConfigVersion, reply.Config); err != nil {
			c.log.Error("apply config from server", "err", err)
		}
	} else if len(c.st.Config) > 0 {
		// Serve the last-known-good configuration immediately; the server
		// will push a fresh one if it differs.
		if err := c.applyDocument(ctx, c.st.ConfigVersion, c.st.Config); err != nil {
			c.log.Error("apply cached config", "err", err)
		}
	}

	return c.serve(ctx, sess)
}

// dialTCP establishes the default TLS+TCP control connection.
func (c *Client) dialTCP(ctx context.Context, tlsCfg *tls.Config) (transport.Link, error) {
	dialer := net.Dialer{Timeout: 15 * time.Second}
	raw, err := dialer.DialContext(ctx, "tcp", c.cfg.Server)
	if err != nil {
		return nil, fmt.Errorf("dial server: %w", err)
	}
	tlsConn := tls.Client(raw, tlsCfg)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("tls handshake: %w", err)
	}
	sess, err := transport.DialSession(tlsConn)
	if err != nil {
		_ = tlsConn.Close()
		return nil, err
	}
	return sess, nil
}

// serve runs the control loop and stream accept loop until the session
// dies or ctx is cancelled.
func (c *Client) serve(ctx context.Context, sess transport.Link) error {
	kctx, kcancel := context.WithCancel(ctx)
	defer kcancel()
	done := make(chan error, 2)

	// Hybrid kernel: path discovery + direct links while connected.
	if c.cfg.P2P {
		c.peers.Reset()
		c.wg.Add(2)
		go func() { defer c.wg.Done(); c.path.run(kctx, sess) }()
		go func() { defer c.wg.Done(); c.peers.pingLoop(kctx) }()
		c.wg.Add(1)
		go func() { defer c.wg.Done(); c.peers.Run(kctx, sess) }()
		c.wg.Add(1)
		go func() { defer c.wg.Done(); c.webprov.Run(kctx) }()
	}

	go func() {
		for {
			stream, err := sess.AcceptStream()
			if err != nil {
				return
			}
			go c.handleStream(ctx, sess, stream)
		}
	}()

	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := sess.Send(protocol.TypeHeartbeatPing, nil); err != nil {
					return
				}
			}
		}
	}()

	go func() {
		for {
			frame, err := sess.Recv()
			if err != nil {
				done <- err
				return
			}
			if err := c.handleControlFrame(ctx, sess, frame); err != nil {
				done <- err
				return
			}
		}
	}()

	err := <-done
	kcancel()
	c.peers.Shutdown()
	c.teardownAll()
	return err
}

func (c *Client) handleControlFrame(ctx context.Context, sess transport.Link, f *protocol.Frame) error {
	switch f.Type {
	case protocol.TypeConfigSync:
		var sync protocol.ConfigSync
		if err := protocol.Unmarshal(f.Body, &sync); err != nil {
			return err
		}
		if err := c.applyDocument(ctx, sync.Version, sync.Config); err != nil {
			c.log.Error("apply pushed config", "err", err)
		}
		return nil
	case protocol.TypeHeartbeatPong:
		return nil
	case protocol.TypePeerGrant:
		var g protocol.PeerGrant
		if err := protocol.Unmarshal(f.Body, &g); err != nil {
			return err
		}
		go c.peers.HandleGrant(ctx, sess, &g)
		return nil
	case protocol.TypeWebSignal:
		var sig protocol.WebSignal
		if err := protocol.Unmarshal(f.Body, &sig); err != nil {
			return err
		}
		go c.webprov.HandleSignal(ctx, sess, &sig)
		return nil
	case protocol.TypeVisitorReply:
		var rep protocol.VisitorReply
		if err := protocol.Unmarshal(f.Body, &rep); err != nil {
			return err
		}
		if rep.OK {
			return nil // success is signaled by the bridged data streams
		}
		c.mu.Lock()
		if p, ok := c.visitorParked[rep.ConnID]; ok {
			delete(c.visitorParked, rep.ConnID)
			p.close()
		}
		if p, ok := c.visitorParts[rep.ConnID]; ok {
			delete(c.visitorParts, rep.ConnID)
			p.close()
		}
		ch := c.pending[rep.ConnID]
		c.mu.Unlock()
		if ch != nil {
			// The server refused; hand an empty pair so the waiter fails fast.
			select {
			case ch <- streamPair{}:
			default:
			}
		}
		return nil
	case protocol.TypeError:
		var eb protocol.ErrorBody
		_ = protocol.Unmarshal(f.Body, &eb)
		c.log.Warn("server reported error", "code", eb.Code, "detail", eb.Message)
		return nil
	default:
		return nil
	}
}
