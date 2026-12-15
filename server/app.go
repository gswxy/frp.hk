package server

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gswxy/frp.hk/internal/auth"
	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/transport"
	"github.com/gswxy/frp.hk/internal/util"
	"github.com/gswxy/frp.hk/server/store"
)

// Server is the FRP.HK server: control plane, public data plane and the
// admin console in a single process.
type Server struct {
	cfg *Config
	log *slog.Logger
	st  store.Store

	sessions *SessionRegistry
	pub      *PublicManager
	stat     *Stats
	paths    *PathBook
	peers    *PeerHub
	webaccel *WebAccel
	meshMgr  *MeshManager
	udp      *UDPPlane
	acme     *acmeManager

	certHolder  atomic.Pointer[tls.Certificate]
	fingerprint string

	// readyWait holds one channel per pending provider local-dial
	// confirmation, keyed by the provider-side connection ID.
	readyWait sync.Map

	setupCode atomic.Pointer[string]

	// cfgPath is the config file path; runtime settings changes are
	// persisted back to it.
	cfgPath string

	ctrlLn        net.Listener
	webSrv        *http.Server
	janitorCancel context.CancelFunc
}

// SetConfigPath records where the runtime config file lives so settings
// changed from the console survive restarts.
func (s *Server) SetConfigPath(path string) { s.cfgPath = path }

// New builds a Server from cfg without starting any listener.
func New(cfg *Config, log *slog.Logger) (*Server, error) {
	if err := os.MkdirAll(cfg.Server.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("server: data dir: %w", err)
	}
	st, err := store.Open(filepath.Join(cfg.Server.DataDir, "frphk.db"))
	if err != nil {
		return nil, err
	}
	s := &Server{
		cfg:      cfg,
		log:      log,
		st:       st,
		stat:     NewStats(),
		sessions: NewSessionRegistry(),
	}
	if err := s.ensureServerCertificate(); err != nil {
		st.Close()
		return nil, err
	}
	s.pub = NewPublicManager(s)
	s.paths = NewPathBook()
	s.peers = NewPeerHub(s)
	s.meshMgr = newMeshManager(s)
	s.webaccel = NewWebAccel(s)
	s.udp = NewUDPPlane(s)
	s.acme = &acmeManager{srv: s, log: log}
	logRelayEnd = func(what string, firstErr, secondErr error) {
		log.Info("relay ended", "what", what,
			"visitor_to_app", fmt.Sprintf("%v", firstErr),
			"app_to_visitor", fmt.Sprintf("%v", secondErr))
	}
	return s, nil
}

// Close releases all resources.
func (s *Server) Close() {
	if s.janitorCancel != nil {
		s.janitorCancel()
	}
	if s.webSrv != nil {
		_ = s.webSrv.Close()
	}
	if s.ctrlLn != nil {
		_ = s.ctrlLn.Close()
	}
	s.sessions.CloseAll("server shutting down")
	if s.pub != nil {
		s.pub.Close()
	}
	if s.udp != nil {
		s.udp.Close()
	}
	_ = s.st.Close()
}

// Run starts all listeners and blocks until ctx is cancelled.
func (s *Server) Run(ctx context.Context) error {
	// Fresh single-use setup code for first-run initialization; printed to
	// the log so the operator can complete setup over HTTPS.
	if _, err := s.st.Setting("admin_password_hash"); errors.Is(err, store.ErrNotFound) {
		code, err := util.RandomToken(6)
		if err != nil {
			return err
		}
		s.setupCode.Store(&code)
		s.log.Warn("first-run setup required", "console", "http(s)://<this-host>:"+portOf(s.cfg.Server.WebBind), "setup_code", code)
	}

	// Janitor: purge expired enrollment tokens hourly.
	jctx, cancel := context.WithCancel(ctx)
	s.janitorCancel = cancel
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-jctx.Done():
				return
			case <-t.C:
				if err := s.st.PurgeExpiredEnrollTokens(); err != nil {
					s.log.Warn("token purge failed", "err", err)
				}
			}
		}
	}()

	ln, err := net.Listen("tcp", s.cfg.Server.Bind)
	if err != nil {
		return fmt.Errorf("server: control bind %s: %w", s.cfg.Server.Bind, err)
	}
	s.ctrlLn = ln
	s.log.Info("control plane listening", "addr", s.cfg.Server.Bind)

	errCh := make(chan error, 3)
	go s.acceptControl(errCh)
	if err := s.startWeb(ctx, errCh); err != nil {
		return err
	}
	// Hybrid kernel UDP surface: NAT probing, browser STUN, QUIC control.
	if err := s.udp.Start(); err != nil {
		return err
	}
	// Public vhost front doors (HTTP/HTTPS by Host); harmless when the
	// binds are empty.
	if err := s.pub.StartVhostServers(); err != nil {
		return err
	}

	select {
	case <-ctx.Done():
		return nil
	case err := <-errCh:
		return err
	}
}

func (s *Server) acceptControl(errCh chan<- error) {
	for {
		conn, err := s.ctrlLn.Accept()
		if err != nil {
			if isTemporary(err) {
				continue
			}
			select {
			case errCh <- fmt.Errorf("server: control accept: %w", err):
			default:
			}
			return
		}
		go func() {
			defer conn.Close()
			if err := s.handleDeviceConn(conn); err != nil {
				s.log.Debug("device connection ended", "remote", conn.RemoteAddr(), "reason", err)
			}
		}()
	}
}

// handleDeviceConn runs enrollment or authentication for one incoming TLS
// connection, then serves its control stream until it dies.
func (s *Server) handleDeviceConn(conn net.Conn) error {
	tlsConn := tls.Server(conn, s.servingTLSConfig())
	sess, err := transport.AcceptSession(tlsConn)
	if err != nil {
		return err
	}
	defer sess.Close()
	return s.serveLink(sess)
}

// serveLink runs the first-frame handshake on an accepted transport.
func (s *Server) serveLink(sess transport.Link) error {
	ctrl, err := sess.AcceptControl()
	if err != nil {
		return err
	}

	// The first exchange must complete within 15 seconds.
	_ = ctrl.SetReadDeadline(time.Now().Add(15 * time.Second))
	first, err := protocol.ReadFrame(ctrl)
	if err != nil {
		return fmt.Errorf("first frame: %w", err)
	}

	switch first.Type {
	case protocol.TypeEnrollRequest:
		return s.handleEnroll(sess, first)
	case protocol.TypeAuthRequest:
		return s.handleAuth(sess, first)
	default:
		_ = sess.Send(protocol.TypeError, &protocol.ErrorBody{Code: protocol.CodeAuthFailed, Message: "expected enroll or auth"})
		return errors.New("unexpected first frame")
	}
}

// handleEnroll binds a new device using a one-time token.
func (s *Server) handleEnroll(sess transport.Link, f *protocol.Frame) error {
	var req protocol.EnrollRequest
	if err := protocol.Unmarshal(f.Body, &req); err != nil {
		return err
	}
	reply := protocol.EnrollReply{}
	sum := sha256.Sum256([]byte(req.Token))
	hash := hex.EncodeToString(sum[:])

	usedBy, expired, revoked, err := s.st.GetEnrollTokenByHash(hash)
	switch {
	case errors.Is(err, store.ErrNotFound):
		reply.Code = protocol.CodeEnrollInvalid
	case err != nil:
		return err
	case revoked || usedBy != "":
		reply.Code = protocol.CodeEnrollInvalid
	case expired:
		reply.Code = protocol.CodeEnrollInvalid
	}

	var device *store.Device
	if reply.Code == "" {
		device = &store.Device{
			ID:       newDeviceID(),
			Name:     deviceDisplayName(req.Name, req.Platform, req.Arch),
			PubKey:   req.PubKey,
			Platform: req.Platform,
			Arch:     req.Arch,
			Version:  req.Version,
		}
		if len(req.PubKey) != 32 {
			reply.Code = protocol.CodeConfigInvalid
		} else if err := s.st.CreateDevice(device); err != nil {
			return err
		} else if err := s.st.ConsumeEnrollToken(hash, device.ID); err != nil {
			// Token raced away; roll the device back.
			_ = s.st.DeleteDevice(device.ID)
			reply.Code = protocol.CodeEnrollInvalid
		}
	}

	if reply.Code != "" {
		reply.OK = false
		if err := sess.Send(protocol.TypeEnrollReply, &reply); err != nil {
			return err
		}
		return fmt.Errorf("enrollment rejected: %s", reply.Code)
	}

	reply.OK = true
	reply.DeviceID = device.ID
	reply.Fingerprint = s.fingerprint
	if err := sess.Send(protocol.TypeEnrollReply, &reply); err != nil {
		return err
	}
	s.log.Info("device enrolled", "device", device.ID, "name", device.Name, "platform", device.Platform+"/"+device.Arch)
	return nil
}

func newDeviceID() string {
	return "dev-" + util.RandomID(8)
}

func deviceDisplayName(name, platform, arch string) string {
	if name != "" {
		return name
	}
	if platform != "" {
		return platform + "-" + arch + "-device"
	}
	return "new-device"
}

// handleAuth authenticates an enrolled device and serves its session.
func (s *Server) handleAuth(sess transport.Link, f *protocol.Frame) error {
	var req protocol.AuthRequest
	if err := protocol.Unmarshal(f.Body, &req); err != nil {
		return err
	}
	device, err := s.st.GetDevice(req.DeviceID)
	if errors.Is(err, store.ErrNotFound) {
		_ = sess.Send(protocol.TypeAuthReply, &protocol.AuthReply{Code: protocol.CodeAuthFailed})
		return errors.New("unknown device")
	}
	if err != nil {
		return err
	}
	if !device.Active() {
		_ = sess.Send(protocol.TypeAuthReply, &protocol.AuthReply{Code: protocol.CodeAuthRevoked})
		return errors.New("device revoked")
	}

	nonce, err := auth.NewNonce()
	if err != nil {
		return err
	}
	if err := sess.Send(protocol.TypeAuthChallenge, &protocol.AuthChallenge{Nonce: nonce}); err != nil {
		return err
	}
	proofFrame, err := sess.Recv()
	if err != nil {
		return err
	}
	if proofFrame.Type != protocol.TypeAuthProof {
		_ = sess.Send(protocol.TypeAuthReply, &protocol.AuthReply{Code: protocol.CodeAuthFailed})
		return errors.New("expected auth proof")
	}
	var proof protocol.AuthProof
	if err := protocol.Unmarshal(proofFrame.Body, &proof); err != nil {
		return err
	}
	if !auth.VerifyProof(device.PubKey, device.ID, nonce, proof.Signature) {
		_ = sess.Send(protocol.TypeAuthReply, &protocol.AuthReply{Code: protocol.CodeAuthFailed})
		return errors.New("signature verification failed")
	}

	_ = s.st.TouchDevice(device.ID, req.Platform, req.Arch, req.Version, time.Now().Unix())

	// The 15s first-frame deadline has served its purpose; clear it so the
	// steady-state control loop never times out an idle-but-healthy
	// session (multiplexer keepalives take over from here).
	sess.ClearReadDeadline()

	reply := protocol.AuthReply{OK: true, ConfigVersion: device.ConfigVersion}
	if req.ConfigVersion < device.ConfigVersion {
		if payload, ver, err := s.st.LatestConfigSnapshot(device.ID); err == nil && ver == device.ConfigVersion {
			reply.ConfigVersion = ver
			reply.Config = payload
		} else {
			doc, err := s.buildConfig(device.ID)
			if err != nil {
				return err
			}
			reply.ConfigVersion = device.ConfigVersion
			reply.Config = doc
		}
	}
	if err := sess.Send(protocol.TypeAuthReply, &reply); err != nil {
		return err
	}

	s.log.Info("device online", "device", device.ID, "name", device.Name,
		"remote", sess.RemoteAddr(), "version", req.Version, "platform", req.Platform+"/"+req.Arch)
	return s.serveDeviceSession(sess, device, req)
}

// serveDeviceSession is the steady-state control loop for one device.
func (s *Server) serveDeviceSession(sess transport.Link, device *store.Device, req protocol.AuthRequest) error {
	ds := newDeviceSession(sess, device.ID, req.ConfigVersion)
	if prev := s.sessions.Replace(ds); prev != nil {
		// A second live connection for the same device replaces the first;
		// this handles half-dead TCP sessions after network switches.
		_ = prev.sess.Close()
	}
	s.pub.OnDeviceOnline(device.ID)
	defer func() {
		s.pub.OnDeviceOffline(device.ID)
		s.paths.Forget(device.ID)
		s.peers.DeviceOffline(device.ID)
		s.sessions.Remove(device.ID, ds)
		s.log.Info("device offline", "device", device.ID, "name", device.Name)
	}()

	// Inbound device streams (peer relay attachments) arrive on the same
	// multiplexer; route them to the peer hub.
	go s.acceptDeviceStreams(ds)

	for {
		frame, err := sess.Recv()
		if err != nil {
			return fmt.Errorf("control stream: %w", err)
		}
		switch frame.Type {
		case protocol.TypeHeartbeatPing:
			if err := sess.Send(protocol.TypeHeartbeatPong, nil); err != nil {
				return err
			}
		case protocol.TypeConfigAck:
			var ack protocol.ConfigAck
			if err := protocol.Unmarshal(frame.Body, &ack); err != nil {
				return err
			}
			if ack.OK {
				ds.SetAppliedVersion(ack.Version)
			}
			// Per-app errors ride on an OK ack too (the rest of the
			// document applied); surface them or a broken mesh/visitor
			// stays invisible.
			for _, e := range ack.Errors {
				s.log.Warn("config apply error", "device", device.ID, "app", e.ID, "code", e.Code, "detail", e.Message)
			}
		case protocol.TypeStatusReport:
			var rep protocol.StatusReport
			if err := protocol.Unmarshal(frame.Body, &rep); err != nil {
				return err
			}
			s.stat.UpdateDeviceStatus(device.ID, rep.Apps)
		case protocol.TypeVisitorOpen:
			go s.handleVisitorOpen(ds, frame)
		case protocol.TypePathReport:
			var rep protocol.PathReport
			if err := protocol.Unmarshal(frame.Body, &rep); err == nil {
				s.paths.Update(device.ID, &rep)
				s.stat.UpdatePathFull(device.ID, &rep)
			}
		case protocol.TypePeerNegotiate:
			go s.peers.HandleNegotiate(ds, frame)
		case protocol.TypePeerState:
			var ps protocol.PathStateReport
			if err := protocol.Unmarshal(frame.Body, &ps); err == nil {
				s.stat.UpdatePeerStates(device.ID, ps.Peers)
			}
		case protocol.TypeWebSignal:
			var sig protocol.WebSignal
			if err := protocol.Unmarshal(frame.Body, &sig); err == nil {
				s.webaccel.SubmitAnswer(device.ID, &sig)
			}
		case protocol.TypeWebStat:
			var ws protocol.WebStat
			if err := protocol.Unmarshal(frame.Body, &ws); err == nil {
				if app, err := s.st.GetApp(ws.AppID); err == nil && app.DeviceID == device.ID && app.Enabled && app.P2PEnabled && !app.P2PHideOrigin {
					s.webaccel.RecordStat(device.ID, &ws)
				}
			}
		case protocol.TypeDataReady:
			var dr protocol.DataReady
			if err := protocol.Unmarshal(frame.Body, &dr); err == nil {
				if wait, ok := s.readyWait.Load(dr.ConnID); ok {
					if ch, ok := wait.(chan *protocol.DataReady); ok {
						select {
						case ch <- &dr:
						default:
						}
					}
				}
			}
		case protocol.TypeError:
			var eb protocol.ErrorBody
			_ = protocol.Unmarshal(frame.Body, &eb)
			s.log.Warn("device reported error", "device", device.ID, "code", eb.Code, "detail", eb.Message)
		default:
			// Unknown types are ignored for forward compatibility.
		}
	}
}

// acceptDeviceStreams consumes streams devices OPEN toward the server.
// Today the only producer is the peer relay fallback: a device attaches a
// stream tagged with the RelayID from its grant, and the hub matches the
// two halves.
func (s *Server) acceptDeviceStreams(ds *deviceSession) {
	for {
		stream, err := ds.sess.AcceptStream()
		if err != nil {
			return
		}
		go func() {
			defer func() {
				if r := recover(); r != nil {
					s.log.Error("panic in device stream handler", "device", ds.deviceID)
					_ = stream.Close()
				}
			}()
			hdrFrame, err := protocol.ReadFrame(stream)
			if err != nil {
				_ = stream.Close()
				return
			}
			if hdrFrame.Type != protocol.TypeDataHeader {
				_ = stream.Close()
				return
			}
			var h protocol.DataHeader
			if err := protocol.Unmarshal(hdrFrame.Body, &h); err != nil {
				_ = stream.Close()
				return
			}
			if h.RelayID != "" && h.Peer != "" {
				s.peers.AttachRelay(ds.deviceID, h.RelayID, stream)
				return // ownership transferred to the bridge
			}
			_ = stream.Close()
		}()
	}
}

// visitorDenied rejects a private-access request and records why: silent
// refusals are impossible to debug for operators.
func (s *Server) visitorDenied(ds *deviceSession, open *protocol.VisitorOpen, code, reason string) {
	s.log.Warn("private access denied", "visitor", open.VisitorID, "device", ds.deviceID, "code", code, "reason", reason)
	_ = ds.sess.Send(protocol.TypeVisitorReply, &protocol.VisitorReply{ConnID: open.ConnID, OK: false, Code: code})
}

// handleVisitorOpen brokers one private-access connection between a visitor
// device and the application's provider device.
func (s *Server) handleVisitorOpen(ds *deviceSession, f *protocol.Frame) {
	var open protocol.VisitorOpen
	if err := protocol.Unmarshal(f.Body, &open); err != nil {
		return
	}
	visitor, err := s.st.GetVisitor(open.VisitorID)
	if err != nil {
		s.visitorDenied(ds, &open, protocol.CodeVisitorDenied, "visitor not found")
		return
	}
	if visitor.DeviceID != ds.deviceID {
		s.visitorDenied(ds, &open, protocol.CodeVisitorDenied, "device mismatch")
		return
	}
	if !visitor.Enabled {
		s.visitorDenied(ds, &open, protocol.CodeAppDisabled, "visitor disabled")
		return
	}
	app, err := s.st.GetApp(visitor.TargetAppID)
	if err != nil || app.Kind != config.KindSTCP || !app.Enabled || appSpec(app).Validate() != nil {
		s.visitorDenied(ds, &open, protocol.CodeAppNotFound, "target app missing or not private")
		return
	}
	if visitor.TargetDeviceID != app.DeviceID || visitor.SecretHash == "" || visitor.SecretHash != app.SecretHash || visitorSpec(visitor).Validate() != nil {
		s.visitorDenied(ds, &open, protocol.CodeVisitorDenied, "private entry invalid")
		return
	}
	provider := s.sessions.Get(app.DeviceID)
	if provider == nil {
		s.visitorDenied(ds, &open, protocol.CodeDeviceOffline, "provider offline")
		return
	}

	// Provider side: TWO one-directional streams that make the provider
	// dial its local application. The provider answers with DataReady
	// once the local dial succeeded (or failed), so the visitor side is
	// established deterministically instead of racing. One stream per
	// direction gives relayed connections real half-close semantics on
	// transports whose streams cannot half-close (smux).
	connID := "v-" + util.RandomID(8)
	wait := make(chan *protocol.DataReady, 1)
	s.readyWait.Store(connID, wait)
	defer s.readyWait.Delete(connID)

	pUp, err := provider.sess.OpenStream(&protocol.DataHeader{AppID: app.ID, ConnID: connID, Dir: protocol.DirUp})
	if err != nil {
		s.visitorDenied(ds, &open, protocol.CodeDeviceOffline, "provider stream failed: "+err.Error())
		return
	}
	pDown, err := provider.sess.OpenStream(&protocol.DataHeader{AppID: app.ID, ConnID: connID, Dir: protocol.DirDown})
	if err != nil {
		_ = pUp.Close()
		s.visitorDenied(ds, &open, protocol.CodeDeviceOffline, "provider stream failed: "+err.Error())
		return
	}

	var ready *protocol.DataReady
	select {
	case ready = <-wait:
	case <-time.After(8 * time.Second):
		ready = &protocol.DataReady{OK: false, Message: "provider did not confirm the local connection in time"}
	}

	if !ready.OK {
		_ = pUp.Close()
		_ = pDown.Close()
		code := protocol.CodeLocalUnreachable
		if ready.Message != "" {
			s.log.Info("private access local dial failed", "visitor", open.VisitorID, "app", app.ID, "detail", ready.Message)
		}
		s.visitorDenied(ds, &open, code, ready.Message)
		return
	}

	vUp, err := ds.sess.OpenStream(&protocol.DataHeader{Visitor: open.ConnID, Dir: protocol.DirUp})
	if err != nil {
		_ = pUp.Close()
		_ = pDown.Close()
		s.visitorDenied(ds, &open, protocol.CodeDeviceOffline, "visitor stream failed: "+err.Error())
		return
	}
	vDown, err := ds.sess.OpenStream(&protocol.DataHeader{Visitor: open.ConnID, Dir: protocol.DirDown})
	if err != nil {
		_ = pUp.Close()
		_ = pDown.Close()
		_ = vUp.Close()
		s.visitorDenied(ds, &open, protocol.CodeDeviceOffline, "visitor stream failed: "+err.Error())
		return
	}
	if err := ds.sess.Send(protocol.TypeVisitorReply, &protocol.VisitorReply{ConnID: open.ConnID, OK: true}); err != nil {
		_ = pUp.Close()
		_ = pDown.Close()
		_ = vUp.Close()
		_ = vDown.Close()
		return
	}

	s.stat.App(app.ID).ConnOpened()
	bridgeRelay(vUp, vDown, pUp, pDown, s.stat.App(app.ID),
		func(firstErr, secondErr error) { logRelayEnd("private-access relay", firstErr, secondErr) })
}

func portOf(bind string) string {
	if _, p, err := net.SplitHostPort(bind); err == nil {
		return p
	}
	return ""
}

func isTemporary(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
