package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/limiter"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/util"
	"github.com/gswxy/frp.hk/server/store"
)

// PublicManager owns all public-facing listeners: raw TCP ports, UDP ports
// and the virtual-host HTTP/HTTPS front doors. Routes live in memory;
// the database is only touched when configuration changes.
type PublicManager struct {
	srv *Server
	log *slog.Logger

	mu        sync.Mutex
	tcpPorts  map[int]*route
	udpPorts  map[int]*route
	tcpLn     map[int]net.Listener
	udpLn     map[int]*net.UDPConn
	httpSrv   *http.Server
	httpsSrv  *http.Server
	closing   bool
	closeOnce sync.Once

	// reservedPorts tracks ports bound in the database but whose device is
	// offline, so allocation never hands them out twice.
	reservedPorts map[int]bool
}

// route binds one public endpoint to one application on one device.
type route struct {
	app     *store.App
	device  string
	stat    *AppStat
	limiter *limiter.Limiter
	// udp peers keyed by remote address string; protected by PublicManager.mu.
	udpPeers map[string]*udpPeer
}

type udpPeer struct {
	sendCh    chan []byte
	lastWrite time.Time
	cancel    context.CancelFunc
}

func NewPublicManager(s *Server) *PublicManager {
	pm := &PublicManager{
		srv:           s,
		log:           s.log,
		tcpPorts:      make(map[int]*route),
		udpPorts:      make(map[int]*route),
		tcpLn:         make(map[int]net.Listener),
		udpLn:         make(map[int]*net.UDPConn),
		reservedPorts: make(map[int]bool),
	}
	return pm
}

// Close stops every public listener.
func (pm *PublicManager) Close() {
	pm.closeOnce.Do(func() {
		pm.mu.Lock()
		pm.closing = true
		listeners := make([]net.Listener, 0, len(pm.tcpLn))
		for _, l := range pm.tcpLn {
			listeners = append(listeners, l)
		}
		conns := make([]*net.UDPConn, 0, len(pm.udpLn))
		for _, c := range pm.udpLn {
			conns = append(conns, c)
		}
		httpSrv, httpsSrv := pm.httpSrv, pm.httpsSrv
		pm.mu.Unlock()
		for _, l := range listeners {
			_ = l.Close()
		}
		for _, c := range conns {
			_ = c.Close()
		}
		if httpSrv != nil {
			_ = httpSrv.Close()
		}
		if httpsSrv != nil {
			_ = httpsSrv.Close()
		}
	})
}

// OnDeviceOnline activates all enabled applications of a device.
func (pm *PublicManager) OnDeviceOnline(deviceID string) {
	apps, err := pm.srv.st.ListAppsByDevice(deviceID)
	if err != nil {
		pm.log.Error("list apps for online device", "device", deviceID, "err", err)
		return
	}
	for _, a := range apps {
		// Config errors are reflected in appStatus, not in the runtime
		// counters, so a repaired row clears its error immediately.
		if !a.Enabled || appSpec(a).Validate() != nil {
			continue
		}
		if err := pm.activateRoute(a); err != nil {
			pm.log.Error("activate app route", "device", deviceID, "app", a.ID, "err", err)
			pm.srv.stat.App(a.ID).setErr(err.Error())
		}
	}
}

// OnDeviceOffline removes all routes of a device and releases listeners.
func (pm *PublicManager) OnDeviceOffline(deviceID string) {
	pm.mu.Lock()
	var released []int
	for port, r := range pm.tcpPorts {
		if r.device == deviceID {
			delete(pm.tcpPorts, port)
			released = append(released, port)
		}
	}
	for port, r := range pm.udpPorts {
		if r.device == deviceID {
			for _, p := range r.udpPeers {
				p.cancel()
			}
			delete(pm.udpPorts, port)
			released = append(released, port)
		}
	}
	pm.mu.Unlock()
	for _, port := range released {
		pm.mu.Lock()
		l := pm.tcpLn[port]
		c := pm.udpLn[port]
		delete(pm.tcpLn, port)
		delete(pm.udpLn, port)
		pm.mu.Unlock()
		if l != nil {
			_ = l.Close()
		}
		if c != nil {
			_ = c.Close()
		}
	}
}

// activateRoute registers and starts the public endpoint for one app.
func (pm *PublicManager) activateRoute(a *store.App) error {
	r := &route{
		app:      a,
		device:   a.DeviceID,
		stat:     pm.srv.stat.App(a.ID),
		limiter:  limiter.New(a.MaxMbps),
		udpPeers: make(map[string]*udpPeer),
	}
	switch a.Kind {
	case config.KindTCP:
		return pm.activatePort(pm.tcpPorts, a.RemotePort, r, pm.startTCP)
	case config.KindUDP:
		return pm.activatePort(pm.udpPorts, a.RemotePort, r, pm.startUDP)
	case config.KindTLS:
		return pm.activatePort(pm.tcpPorts, a.RemotePort, r, pm.startTCPPassthrough)
	default:
		// http / stcp need no per-device public listener here.
		return nil
	}
}

func (pm *PublicManager) activatePort(table map[int]*route, port int, r *route, start func(int, *route) error) error {
	if port <= 0 {
		return errors.New("public port not assigned")
	}
	pm.mu.Lock()
	if existing := table[port]; existing != nil && existing.device != r.device {
		pm.mu.Unlock()
		return fmt.Errorf("port %d already in use", port)
	}
	table[port] = r
	pm.mu.Unlock()
	if err := start(port, r); err != nil {
		pm.mu.Lock()
		delete(table, port)
		pm.mu.Unlock()
		return err
	}
	return nil
}

func (pm *PublicManager) startTCP(port int, r *route) error {
	pm.mu.Lock()
	if pm.closing {
		pm.mu.Unlock()
		return errors.New("shutting down")
	}
	if _, ok := pm.tcpLn[port]; ok {
		pm.mu.Unlock()
		return nil // listener shared with another device's route? impossible; ports unique
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		pm.mu.Unlock()
		return fmt.Errorf("listen tcp %d: %w", port, err)
	}
	pm.tcpLn[port] = ln
	pm.mu.Unlock()
	go pm.acceptLoopTCP(port, ln, r)
	pm.log.Info("tcp app published", "app", r.app.ID, "port", port)
	return nil
}

func (pm *PublicManager) startTCPPassthrough(port int, r *route) error {
	// kind=tls forwards raw bytes; SNI multiplexing on 443 is planned and
	// documented, so this behaves like TCP on its own public port.
	return pm.startTCP(port, r)
}

func (pm *PublicManager) startUDP(port int, r *route) error {
	pm.mu.Lock()
	if pm.closing {
		pm.mu.Unlock()
		return errors.New("shutting down")
	}
	if _, ok := pm.udpLn[port]; ok {
		pm.mu.Unlock()
		return nil
	}
	conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: port})
	if err != nil {
		pm.mu.Unlock()
		return fmt.Errorf("listen udp %d: %w", port, err)
	}
	pm.udpLn[port] = conn
	pm.mu.Unlock()
	go pm.readLoopUDP(port, conn, r)
	pm.log.Info("udp app published", "app", r.app.ID, "port", port)
	return nil
}

func (pm *PublicManager) acceptLoopTCP(port int, ln net.Listener, r *route) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return // listener closed or fatal
		}
		go pm.handleTCPConn(r, conn)
	}
}

// handleTCPConn bridges one public inbound connection to the device over
// two one-directional streams (half-close correct on any transport).
func (pm *PublicManager) handleTCPConn(r *route, conn net.Conn) {
	defer conn.Close()
	r.stat.ConnOpened()
	defer r.stat.ConnClosed()

	ds := pm.srv.sessions.Get(r.device)
	if ds == nil {
		return // device dropped between accept and now
	}
	connID := "c-" + util.RandomID(8)
	pUp, err := ds.sess.OpenStream(&protocol.DataHeader{AppID: r.app.ID, ConnID: connID, Dir: protocol.DirUp})
	if err != nil {
		r.stat.setErr("device stream: " + err.Error())
		return
	}
	pDown, err := ds.sess.OpenStream(&protocol.DataHeader{AppID: r.app.ID, ConnID: connID, Dir: protocol.DirDown})
	if err != nil {
		_ = pUp.Close()
		r.stat.setErr("device stream: " + err.Error())
		return
	}

	// Both directions throttled (read side) and counted (device side),
	// as before — the bridge itself is direction-aware now.
	lim := r.limiter
	bridgeRelay(limitedConn{conn, lim.Reader(conn)}, conn, pUp,
		limitedConn{pDown, lim.Reader(pDown)}, r.stat, nil)
}

// limitedConn applies a read-side rate limit to one direction of a relay
// bridge without changing write/close behavior.
type limitedConn struct {
	net.Conn
	r io.Reader
}

func (l limitedConn) Read(p []byte) (int, error) { return l.r.Read(p) }

func (pm *PublicManager) readLoopUDP(port int, conn *net.UDPConn, r *route) {
	buf := make([]byte, 64*1024)
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		key := addr.String()
		pm.mu.Lock()
		peer := r.udpPeers[key]
		if peer == nil {
			ctx, cancel := context.WithCancel(context.Background())
			// The channel exists before the writer goroutine starts, so
			// the very first datagram is never dropped on the race.
			peer = &udpPeer{sendCh: make(chan []byte, 64), lastWrite: time.Now(), cancel: cancel}
			r.udpPeers[key] = peer
			go pm.udpPeerWriter(r, conn, addr, peer, ctx)
		}
		peer.lastWrite = time.Now()
		ch := peer.sendCh
		pm.mu.Unlock()
		select {
		case ch <- append([]byte(nil), buf[:n]...):
		default:
			// Drop rather than block the public socket: UDP semantics.
		}
	}
}

// udpPeerWriter owns one multiplexed stream for one remote UDP peer.
func (pm *PublicManager) udpPeerWriter(r *route, conn *net.UDPConn, addr *net.UDPAddr, peer *udpPeer, ctx context.Context) {
	defer func() {
		pm.mu.Lock()
		if r.udpPeers[addr.String()] == peer {
			delete(r.udpPeers, addr.String())
		}
		pm.mu.Unlock()
	}()

	ds := pm.srv.sessions.Get(r.device)
	if ds == nil {
		return
	}
	stream, err := ds.sess.OpenStream(&protocol.DataHeader{AppID: r.app.ID, ConnID: "udp"})
	if err != nil {
		r.stat.setErr("device stream: " + err.Error())
		return
	}
	defer stream.Close()

	// Local app replies are read on this same stream and written back.
	go func() {
		for {
			f, err := protocol.ReadUDPFrame(stream)
			if err != nil {
				return
			}
			r.stat.BytesOut.Add(int64(len(f.Data)))
			if _, err := conn.WriteToUDP(f.Data, addr); err != nil {
				return
			}
		}
	}()

	ch := peer.sendCh

	idle := time.NewTimer(90 * time.Second)
	defer idle.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case data := <-ch:
			if !idle.Stop() {
				select {
				case <-idle.C:
				default:
				}
			}
			idle.Reset(90 * time.Second)
			if err := protocol.WriteUDPFrame(stream, &protocol.UDPFrame{Key: addr.String(), Data: data}); err != nil {
				return
			}
			r.stat.BytesIn.Add(int64(len(data)))
		case <-idle.C:
			return
		}
	}
}

// AllocatePort finds a free public port of the given kind. preferred == 0
// picks the next available port from the configured range.
func (pm *PublicManager) AllocatePort(kind config.Kind, preferred int) (int, error) {
	var lo, hi int
	table := pm.tcpPorts
	if kind == config.KindUDP {
		table = pm.udpPorts
		lo, hi = pm.srv.cfg.Server.UDPPortRange[0], pm.srv.cfg.Server.UDPPortRange[1]
	} else {
		lo, hi = pm.srv.cfg.Server.TCPPortRange[0], pm.srv.cfg.Server.TCPPortRange[1]
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()
	if preferred > 0 {
		if _, taken := table[preferred]; taken || pm.reservedPorts[preferred] {
			return 0, fmt.Errorf("port %d already in use", preferred)
		}
		pm.reservedPorts[preferred] = true
		return preferred, nil
	}
	for p := lo; p <= hi; p++ {
		if _, taken := table[p]; taken || pm.reservedPorts[p] {
			continue
		}
		pm.reservedPorts[p] = true
		return p, nil
	}
	return 0, errors.New("no free port in configured range")
}

// activateAppOnDevice starts the public route for an app whose device is
// currently online (create/enable/rename flows).
func (pm *PublicManager) activateAppOnDevice(a *store.App) error {
	pm.RemoveRoute(a) // idempotent: drop any stale route first
	if !a.Enabled {
		return nil
	}
	return pm.activateRoute(a)
}

// RemoveRoute tears down the public endpoint of one application.
func (pm *PublicManager) RemoveRoute(a *store.App) {
	pm.mu.Lock()
	var port int
	var conn *net.UDPConn
	var ln net.Listener
	switch a.Kind {
	case config.KindTCP, config.KindTLS:
		if r, ok := pm.tcpPorts[a.RemotePort]; ok && r.app.ID == a.ID {
			delete(pm.tcpPorts, a.RemotePort)
			port = a.RemotePort
			ln = pm.tcpLn[port]
			delete(pm.tcpLn, port)
		}
	case config.KindUDP:
		if r, ok := pm.udpPorts[a.RemotePort]; ok && r.app.ID == a.ID {
			for _, p := range r.udpPeers {
				p.cancel()
			}
			delete(pm.udpPorts, a.RemotePort)
			port = a.RemotePort
			conn = pm.udpLn[port]
			delete(pm.udpLn, port)
		}
	}
	pm.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	if conn != nil {
		_ = conn.Close()
	}
	pm.ReleasePort(a.RemotePort)
}

// RestartVhost stops and restarts the HTTP/HTTPS front doors, e.g. after
// binding changes in settings.
func (pm *PublicManager) RestartVhost() {
	pm.mu.Lock()
	httpSrv, httpsSrv := pm.httpSrv, pm.httpsSrv
	pm.httpSrv, pm.httpsSrv = nil, nil
	pm.mu.Unlock()
	if httpSrv != nil {
		_ = httpSrv.Close()
	}
	if httpsSrv != nil {
		_ = httpsSrv.Close()
	}
	if err := pm.StartVhostServers(); err != nil {
		pm.log.Error("restart vhost servers", "err", err)
	}
}

// ReleasePort returns a reserved port to the pool when an app is deleted
// or disabled.
func (pm *PublicManager) ReleasePort(port int) {
	pm.mu.Lock()
	delete(pm.reservedPorts, port)
	pm.mu.Unlock()
}

// logRelayEnd records why a relay ended. A relay dying bytes after
// establishment is exactly what operators need to see.
var logRelayEnd = func(what string, firstErr, secondErr error) {}

// CloseAll closes every live device session.
func (r *SessionRegistry) CloseAll(reason string) {
	for _, ds := range r.Snapshot() {
		_ = ds.sess.Close()
	}
}

// HTTP virtual host front door -------------------------------------------

// StartVhostServers starts the HTTP/HTTPS front doors if configured.
func (pm *PublicManager) StartVhostServers() error {
	if pm.srv.cfg.Server.VhostHTTPBind != "" {
		// ACME HTTP-01 challenges pass through; everything else routes.
		h := pm.srv.vhostHTTPHandler(pm.httpHandler(false))
		pm.httpSrv = &http.Server{
			Addr:              pm.srv.cfg.Server.VhostHTTPBind,
			Handler:           h,
			ReadHeaderTimeout: 15 * time.Second,
		}
		ln, err := net.Listen("tcp", pm.srv.cfg.Server.VhostHTTPBind)
		if err != nil {
			return fmt.Errorf("vhost http bind: %w", err)
		}
		go func() {
			if err := pm.httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				pm.log.Error("vhost http server", "err", err)
			}
		}()
		pm.log.Info("http vhost listening", "addr", pm.srv.cfg.Server.VhostHTTPBind)
	}
	if pm.srv.cfg.Server.VhostHTTPSBind != "" {
		// Public certificates (operator files or ACME), never the device
		// identity certificate except as an explicit fallback.
		tlsCfg := pm.srv.vhostTLSConfig()
		pm.httpsSrv = &http.Server{
			Addr:              pm.srv.cfg.Server.VhostHTTPSBind,
			Handler:           pm.httpHandler(true),
			ReadHeaderTimeout: 15 * time.Second,
			TLSConfig:         tlsCfg,
		}
		ln, err := net.Listen("tcp", pm.srv.cfg.Server.VhostHTTPSBind)
		if err != nil {
			return fmt.Errorf("vhost https bind: %w", err)
		}
		go func() {
			if err := pm.httpsSrv.ServeTLS(ln, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
				pm.log.Error("vhost https server", "err", err)
			}
		}()
		pm.log.Info("https vhost listening", "addr", pm.srv.cfg.Server.VhostHTTPSBind)
	}
	return nil
}

type httpLimitedConn struct {
	net.Conn
	read  io.Reader
	write io.Writer
}

func (c httpLimitedConn) Read(p []byte) (int, error)  { return c.read.Read(p) }
func (c httpLimitedConn) Write(p []byte) (int, error) { return c.write.Write(p) }

// httpHandler builds the Host-routed reverse proxy handler.
func (pm *PublicManager) httpHandler(https bool) http.Handler {
	signaling := pm.srv.webaccel.serveSDK(pm.srv.HandleBrowserAPI(http.NotFound))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(r.Host)
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		route := pm.lookupHTTPRoute(host)
		if route == nil {
			pm.serveNotFoundPage(w, https)
			return
		}
		// Smart-direct endpoints and assets apply only to apps that
		// enabled acceleration; everything else proxies untouched.
		if strings.HasPrefix(r.URL.Path, "/.frphk/") {
			if route.app.P2PEnabled && !route.app.P2PHideOrigin {
				r = r.WithContext(context.WithValue(r.Context(), ctxKeyApp{}, route.app))
				signaling(w, r)
				return
			}
			http.NotFound(w, r)
			return
		}
		route.stat.ConnOpened()
		defer route.stat.ConnClosed()

		ds := pm.srv.sessions.Get(route.device)
		if ds == nil {
			pm.serveErrorPage(w, http.StatusServiceUnavailable)
			return
		}
		inject := route.app.P2PEnabled && !route.app.P2PHideOrigin && r.Method == http.MethodGet
		target := &url.URL{Scheme: "http", Host: "frphk-device.internal"}
		rp := &httputil.ReverseProxy{
			Rewrite: func(pr *httputil.ProxyRequest) {
				// Point the outbound request at a synthetic target: the
				// transport dials the device through the mux stream below,
				// so the URL only needs to be well-formed. The original
				// Host header is preserved for the local application.
				pr.SetURL(target)
				pr.Out.Host = r.Host
				// Preserve real visitor information for the local app.
				if clientIP, _, err := net.SplitHostPort(pr.In.RemoteAddr); err == nil {
					pr.Out.Header.Set("X-Forwarded-For", clientIP)
					pr.Out.Header.Set("X-Real-IP", clientIP)
				}
				if r.TLS != nil {
					pr.Out.Header.Set("X-Forwarded-Proto", "https")
				} else {
					pr.Out.Header.Set("X-Forwarded-Proto", "http")
				}
				pr.Out.Header.Set("X-Forwarded-Host", r.Host)
			},
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
					connID := "h-" + util.RandomID(8)
					stream, err := ds.sess.OpenStream(&protocol.DataHeader{AppID: route.app.ID, ConnID: connID})
					if err != nil {
						return nil, err
					}
					c := newStatConn(stream, &route.stat.BytesIn, &route.stat.BytesOut)
					lim := limiter.New(route.app.MaxMbps)
					if lim == nil {
						return c, nil
					}
					return httpLimitedConn{Conn: c, read: lim.Reader(c), write: lim.Writer(c)}, nil
				},
				DisableKeepAlives: true, // each request mux stream is single-use
			},
			FlushInterval: 100 * time.Millisecond, // stream responses (SSE etc.)
			ModifyResponse: func(resp *http.Response) error {
				if !inject || resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Security-Policy") != "" || resp.ContentLength > 4<<20 {
					return nil
				}
				ct := resp.Header.Get("Content-Type")
				if !strings.HasPrefix(ct, "text/html") {
					return nil
				}
				if resp.Header.Get("Content-Encoding") != "" {
					return nil // compressed upstream: never re-write encoded bodies
				}
				body, err := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
				if err != nil {
					_ = resp.Body.Close()
					return err
				}
				if len(body) > 4<<20 {
					resp.Body = struct {
						io.Reader
						io.Closer
					}{io.MultiReader(bytes.NewReader(body), resp.Body), resp.Body}
					return nil
				}
				_ = resp.Body.Close()
				out := injectScript(body)
				if out == nil {
					resp.Body = io.NopCloser(bytes.NewReader(body))
					return nil
				}
				resp.Body = io.NopCloser(bytes.NewReader(out))
				resp.ContentLength = int64(len(out))
				resp.Header.Del("ETag")
				resp.Header.Del("Content-MD5")
				resp.Header.Set("Content-Length", fmt.Sprint(len(out)))
				resp.Header.Del("Transfer-Encoding")
				return nil
			},
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				pm.log.Warn("http app request failed", "app", route.app.ID, "host", r.Host, "err", err)
				pm.serveErrorPage(w, http.StatusBadGateway)
			},
		}
		rp.ServeHTTP(w, r)
	})
}

// lookupHTTPRoute finds an HTTP app by exact domain or subdomain wildcard.
func (pm *PublicManager) lookupHTTPRoute(host string) *route {
	apps, err := pm.srv.st.ListAllApps()
	if err != nil {
		return nil
	}
	subHost := strings.ToLower(pm.srv.cfg.Server.SubdomainHost)
	for _, a := range apps {
		if a.Kind != config.KindHTTP || !a.Enabled {
			continue
		}
		matches := a.SubDomain != "" && subHost != "" && host == a.SubDomain+"."+subHost
		for _, d := range a.Domains {
			if config.NormalizeDomain(d) == host {
				matches = true
				break
			}
		}
		// Skip a malformed legacy app even when one alias is valid. A
		// healthy app later in the list may serve the same hostname.
		if matches && appSpec(a).Validate() == nil {
			return pm.httpRouteFor(a)
		}
	}
	// Wildcard subdomain support: *.subdomain_host routes to the matching
	// explicit subdomain registration only (no catch-all by design).
	return nil
}

func (pm *PublicManager) httpRouteFor(a *store.App) *route {
	return &route{
		app:    a,
		device: a.DeviceID,
		stat:   pm.srv.stat.App(a.ID),
	}
}

func (pm *PublicManager) serveNotFoundPage(w http.ResponseWriter, https bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(vhostNotFoundHTML))
}

func (pm *PublicManager) serveErrorPage(w http.ResponseWriter, code int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(vhostErrorHTML))
}

const vhostNotFoundHTML = `<!doctype html><meta charset="utf-8"><title>404</title>
<div style="font-family:system-ui,sans-serif;max-width:32rem;margin:15vh auto;text-align:center;color:#334">
<h2 style="font-weight:600">此域名尚未绑定应用 / No application is bound to this domain</h2>
<p style="color:#667">请在服务端管理界面检查域名配置。<br>Check the domain configuration in your server console.</p></div>`

const vhostErrorHTML = `<!doctype html><meta charset="utf-8"><title>Service unavailable</title>
<div style="font-family:system-ui,sans-serif;max-width:32rem;margin:15vh auto;text-align:center;color:#334">
<h2 style="font-weight:600">应用暂时不可用 / The application is temporarily unavailable</h2>
<p style="color:#667">设备可能已离线,请稍后重试。<br>The device may be offline; please try again shortly.</p></div>`

// pipeBoth is defined above; the helpers below exist purely for clarity.
