package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/transport"
)

// appRuntime is one running application forwarder.
type appRuntime struct {
	spec    config.AppSpec
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	lastErr atomic.Value // string
}

func (rt *appRuntime) stop() {
	rt.cancel()
	rt.wg.Wait()
}

// startApp registers a forwarder for the application. Public traffic
// arrives as multiplexed streams; local connections are dialed lazily per
// stream, so "starting" costs almost nothing until someone actually
// connects.
func (c *Client) startApp(ctx context.Context, spec config.AppSpec) *appRuntime {
	ctx, cancel := context.WithCancel(ctx)
	rt := &appRuntime{spec: spec, cancel: cancel}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		c.runHealthCheck(ctx, rt)
	}()
	return rt
}

// handleStream routes one incoming data stream.
//
// Ownership: the visitor path hands the stream to completeVisitor, which
// takes over closing it; the application paths consume the stream
// synchronously, so their Close lives here.
func (c *Client) handleStream(ctx context.Context, sess transport.Link, stream net.Conn) {
	// Every data stream starts with a DataHeader frame.
	hdr, err := protocol.ReadFrame(stream)
	if err != nil {
		_ = stream.Close()
		return
	}
	if hdr.Type != protocol.TypeDataHeader {
		_ = stream.Close()
		return
	}
	var h protocol.DataHeader
	if err := protocol.Unmarshal(hdr.Body, &h); err != nil {
		_ = stream.Close()
		return
	}

	if h.Visitor != "" {
		c.completeVisitor(h.Visitor, h.Dir, stream) // ownership transferred
		return
	}

	if h.Dir != protocol.DirDuplex {
		// Relayed connection: one stream per direction; the pair is
		// joined by ConnID and served once both halves arrive.
		c.joinRelayStream(ctx, h.AppID, h.ConnID, h.Dir, stream)
		return
	}

	c.mu.Lock()
	rt := c.active[h.AppID]
	c.mu.Unlock()
	if rt == nil {
		_ = stream.Close() // app removed meanwhile
		return
	}
	defer stream.Close()

	switch rt.spec.Kind {
	case config.KindUDP:
		c.pipeUDP(ctx, rt, stream, h.ConnID)
	default:
		c.pipeTCP(ctx, rt, stream, h.ConnID)
	}
}

// notifyReady tells the server whether the local dial for this forwarded
// stream succeeded. The server turns this into a deterministic visitor
// reply instead of racing stream establishment.
func (c *Client) notifyReady(connID string, ok bool, message string) {
	if connID == "" || !strings.HasPrefix(connID, "v-") {
		return // plain forwarding: nobody is waiting on this signal
	}
	lp := c.link.Load()
	if lp == nil {
		return
	}
	if err := (*lp).Send(protocol.TypeDataReady, &protocol.DataReady{ConnID: connID, OK: ok, Message: message}); err != nil {
		c.log.Warn("data ready signal failed", "conn", connID, "err", err)
	}
}

// pipeTCP dials the local application and pipes both directions.
func (c *Client) pipeTCP(ctx context.Context, rt *appRuntime, stream net.Conn, connID string) {
	d := net.Dialer{Timeout: 5 * time.Second}
	local, err := d.DialContext(ctx, "tcp", rt.spec.Local)
	if err != nil {
		msg := fmt.Sprintf("local application %s unreachable: %v", rt.spec.Local, err)
		rt.lastErr.Store(msg)
		c.setLocalHealth(rt.spec.ID, false)
		c.notifyReady(connID, false, msg)
		return
	}
	c.notifyReady(connID, true, "")
	rt.lastErr.Store("")
	c.setLocalHealth(rt.spec.ID, true)

	done := make(chan struct{}, 2)
	go func() {
		io.Copy(local, stream) //nolint:errcheck // stream close propagates
		done <- struct{}{}
	}()
	go func() {
		io.Copy(stream, local) //nolint:errcheck // local close propagates
		done <- struct{}{}
	}()
	<-done // first direction finished: tear both down (see platforms.md)
	_ = stream.Close()
	_ = local.Close()
	<-done
}

// pipeUDP handles one remote-peer UDP session stream: frames in, datagrams
// to the local application, replies back as frames.
func (c *Client) pipeUDP(ctx context.Context, rt *appRuntime, stream net.Conn, connID string) {
	lconn, err := net.Dial("udp", rt.spec.Local)
	if err != nil {
		rt.lastErr.Store(fmt.Sprintf("local udp application %s unreachable: %v", rt.spec.Local, err))
		c.setLocalHealth(rt.spec.ID, false)
		c.notifyReady(connID, false, "local udp application unreachable")
		return
	}
	c.notifyReady(connID, true, "")
	defer lconn.Close()
	rt.lastErr.Store("")

	// Local replies → stream.
	go func() {
		buf := make([]byte, 64*1024)
		for {
			n, err := lconn.Read(buf)
			if err != nil {
				return
			}
			if err := protocol.WriteUDPFrame(stream, &protocol.UDPFrame{Data: buf[:n]}); err != nil {
				return
			}
		}
	}()

	// Stream frames → local.
	for {
		f, err := protocol.ReadUDPFrame(stream)
		if err != nil {
			return
		}
		if _, err := lconn.Write(f.Data); err != nil {
			return
		}
	}
}

// setLocalHealth records a health-check result and reports status changes.
func (c *Client) setLocalHealth(appID string, ok bool) {
	c.mu.Lock()
	prev, known := c.healthState[appID]
	c.healthState[appID] = ok
	report := !known || prev != ok
	c.reportStatusLocked()
	c.mu.Unlock()
	_ = report
}

// runHealthCheck periodically probes the local application. It keeps the
// console truthful: "device online" must not be confused with "the
// application actually answers".
func (c *Client) runHealthCheck(ctx context.Context, rt *appRuntime) {
	if !rt.spec.Health.Enabled {
		return
	}
	interval := time.Duration(rt.spec.Health.IntervalSec) * time.Second
	if interval <= 0 {
		interval = 30 * time.Second
	}
	probe := func() bool {
		conn, err := net.DialTimeout("tcp", rt.spec.Local, 3*time.Second)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}
	// Initial probe shortly after start.
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		ok := probe()
		if !ok {
			rt.lastErr.Store("local application does not answer health checks")
		} else {
			rt.lastErr.Store("")
		}
		c.setLocalHealth(rt.spec.ID, ok)
		timer.Reset(interval)
	}
}

// ---- visitors ---------------------------------------------------------------

type visitorRuntime struct {
	spec   config.VisitorSpec
	ln     net.Listener
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func (rt *visitorRuntime) stop() {
	rt.cancel()
	_ = rt.ln.Close()
	rt.wg.Wait()
}

// startVisitor opens the local private-access listener. The user connects
// to this port as if the remote application were running locally.
func (c *Client) startVisitor(ctx context.Context, spec config.VisitorSpec) (*visitorRuntime, error) {
	bind := spec.BindAddr
	if bind == "" {
		bind = "127.0.0.1"
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(bind, fmt.Sprintf("%d", spec.LocalPort)))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	rt := &visitorRuntime{spec: spec, ln: ln, cancel: cancel}
	c.log.Info("visitor listener started", "visitor", spec.ID, "addr", ln.Addr().String())
	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			c.log.Debug("visitor conn accepted", "visitor", spec.ID)
			go c.handleVisitorConn(ctx, spec, conn)
		}
	}()
	return rt, nil
}

// handleVisitorConn requests a private-access path for one local
// connection: a direct peer link when one is authorized and up, else the
// server-relayed stream pair.
func (c *Client) handleVisitorConn(ctx context.Context, spec config.VisitorSpec, conn net.Conn) {
	defer conn.Close()
	lp := c.link.Load()
	if lp == nil {
		c.log.Warn("visitor conn refused: no session", "visitor", spec.ID)
		return
	}
	sess := *lp
	// Direct path first: when an authorized peer link to the provider is
	// up, the traffic skips the server relay entirely. Direct links are
	// QUIC streams with native half-close.
	if direct := c.dialSTCPDirect(spec); direct != nil {
		c.pipeVisitor(spec, conn, direct, "direct")
		return
	}
	connID := newConnID()
	ch := make(chan streamPair, 1)
	c.mu.Lock()
	c.pending[connID] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, connID)
		c.mu.Unlock()
	}()

	c.log.Info("visitor open request", "visitor", spec.ID, "conn", connID)
	if err := sess.Send(protocol.TypeVisitorOpen, &protocol.VisitorOpen{VisitorID: spec.ID, ConnID: connID}); err != nil {
		c.log.Warn("visitor open send failed", "visitor", spec.ID, "err", err)
		return
	}

	// The server answers with a VisitorReply and then bridges a pair of
	// data streams identified by ConnID. Either may arrive first.
	pair, ok := c.awaitVisitorPair(ctx, connID, ch, 15*time.Second)
	if !ok {
		c.log.Warn("visitor stream never arrived", "visitor", spec.ID, "conn", connID)
		return
	}
	c.pipeVisitorPair(spec, conn, pair, "relay")
}

// halfCloser is implemented by TCP connections and the QUIC stream
// adapter; closing only the send direction lets echo-style flows finish
// downloading after the upload completes.
type halfCloser interface{ CloseWrite() error }

// eofAsNil normalizes an io.Copy result for teardown decisions: smux's
// Stream.WriteTo surfaces a clean stream end as io.EOF, which here means
// "this direction finished", not failure.
func eofAsNil(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// pipeVisitor bridges the user connection and a DIRECT peer stream.
// QUIC streams half-close natively: when the upload finishes, its FIN
// tells the provider's receive side EOF while the download keeps flowing
// until the provider closes. The user's connection must NOT be
// half-closed on upload EOF — its read side carries the download.
func (c *Client) pipeVisitor(spec config.VisitorSpec, conn, remote net.Conn, via string) {
	defer remote.Close()
	defer conn.Close()
	c.log.Info("visitor path established", "visitor", spec.ID, "via", via)

	upDone := make(chan error, 1)
	downDone := make(chan error, 1)
	go func() {
		_, err := io.Copy(remote, conn)
		if err == nil {
			// Upload finished: FIN toward the provider without touching
			// the download direction.
			if hc, ok := remote.(halfCloser); ok {
				_ = hc.CloseWrite()
			}
		}
		upDone <- eofAsNil(err)
	}()
	go func() {
		_, err := io.Copy(conn, remote)
		downDone <- eofAsNil(err)
	}()
	var upErr, downErr error
	for finished := 0; finished < 2; {
		select {
		case upErr = <-upDone:
			finished++
		case downErr = <-downDone:
			finished++
		}
		if (upErr != nil || downErr != nil) && finished < 2 {
			_ = remote.Close()
			_ = conn.Close()
		}
	}
	c.log.Info("visitor path finished", "visitor", spec.ID, "via", via,
		"user_to_remote", fmt.Sprintf("%v", upErr), "remote_to_user", fmt.Sprintf("%v", downErr))
}

// pipeVisitorPair bridges the user connection and the server-relayed
// stream pair. Each direction has its own stream, so an EOF ends exactly
// that direction: after the upload the provider still drains the
// download, and a download EOF reaches the user even while their upload
// is idle.
func (c *Client) pipeVisitorPair(spec config.VisitorSpec, conn net.Conn, p streamPair, via string) {
	defer p.close()
	defer conn.Close()
	c.log.Info("visitor path established", "visitor", spec.ID, "via", via)

	upDone := make(chan error, 1)
	downDone := make(chan error, 1)
	go func() {
		_, err := io.Copy(p.up, conn)
		_ = p.up.Close() // upload done → server closes the app-side stream
		upDone <- eofAsNil(err)
	}()
	go func() {
		_, err := io.Copy(conn, p.down)
		// Download done: deliver EOF to the user without killing a
		// possibly still-running upload.
		if hc, ok := conn.(halfCloser); ok {
			_ = hc.CloseWrite()
		} else {
			_ = conn.Close()
		}
		_ = p.down.Close()
		downDone <- eofAsNil(err)
	}()
	var upErr, downErr error
	for finished := 0; finished < 2; {
		select {
		case upErr = <-upDone:
			finished++
		case downErr = <-downDone:
			finished++
		}
		if (upErr != nil || downErr != nil) && finished < 2 {
			p.close()
			_ = conn.Close()
		}
	}
	c.log.Info("visitor path finished", "visitor", spec.ID, "via", via,
		"user_to_remote", fmt.Sprintf("%v", upErr), "remote_to_user", fmt.Sprintf("%v", downErr))
}

// awaitVisitorPair waits for the bridged stream pair. An empty pair on
// the channel signals that the server refused the request.
func (c *Client) awaitVisitorPair(ctx context.Context, connID string, ch chan streamPair, timeout time.Duration) (streamPair, bool) {
	select {
	case got := <-ch:
		if got.up == nil || got.down == nil {
			c.log.Warn("visitor request refused by server", "conn", connID)
			return streamPair{}, false
		}
		return got, true
	case <-time.After(timeout):
		c.log.Warn("visitor stream timeout", "conn", connID)
		return streamPair{}, false
	case <-ctx.Done():
		c.log.Warn("visitor wait cancelled", "conn", connID)
		return streamPair{}, false
	}
}

// completeVisitor joins the visitor-side relay pair (two one-direction
// streams identified by the same ConnID) and hands it to the waiting
// local connection, parking complete pairs briefly when they arrived
// before the waiter started selecting.
func (c *Client) completeVisitor(connID string, dir uint8, stream net.Conn) {
	if dir == protocol.DirDuplex {
		// Legacy single-stream bridge (old server): both directions on
		// one stream; half-close flows truncate as before the pair
		// protocol, but basic forwarding keeps working across upgrades.
		c.deliverVisitorPair(connID, streamPair{up: stream, down: stream})
		return
	}
	c.mu.Lock()
	parts := c.visitorParts[connID]
	if parts == nil {
		parts = &streamPair{}
		c.visitorParts[connID] = parts
		// Drop half-joined pairs after a grace period so a lost stream
		// cannot leak.
		time.AfterFunc(15*time.Second, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			if p, ok := c.visitorParts[connID]; ok {
				delete(c.visitorParts, connID)
				p.close()
			}
		})
	}
	if dir == protocol.DirDown {
		parts.down = stream
	} else {
		parts.up = stream
	}
	if parts.up == nil || parts.down == nil {
		c.mu.Unlock()
		return
	}
	delete(c.visitorParts, connID)
	pair := *parts
	c.mu.Unlock()
	c.deliverVisitorPair(connID, pair)
}

// deliverVisitorPair hands a complete pair to the waiter or parks it.
func (c *Client) deliverVisitorPair(connID string, pair streamPair) {
	c.mu.Lock()
	if ch, ok := c.pending[connID]; ok {
		c.mu.Unlock()
		select {
		case ch <- pair:
			return
		default:
			pair.close() // waiter gone (timeout/cancel); drop the streams
			return
		}
	}
	c.visitorParked[connID] = pair
	c.mu.Unlock()
	time.AfterFunc(15*time.Second, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if p, ok := c.visitorParked[connID]; ok {
			delete(c.visitorParked, connID)
			p.close()
		}
	})
}

// ---- provider-side relay pairs ----------------------------------------------

// streamPair is one relayed connection: two unidirectional streams. smux
// streams cannot half-close, so the relay uses one stream per direction
// and an EOF ends exactly that direction.
type streamPair struct {
	up, down net.Conn // up: user → application, down: application → user
}

func (p *streamPair) close() {
	if p.up != nil {
		_ = p.up.Close()
	}
	if p.down != nil {
		_ = p.down.Close()
	}
}

// complete reports whether both halves arrived.
func (p *streamPair) complete() bool { return p.up != nil && p.down != nil }

// relayJoin accumulates the two halves of a provider-side relay pair.
type relayJoin struct {
	pair streamPair
	app  string
}

func (j *relayJoin) close() { j.pair.close() }

// joinRelayStream accumulates one half of a provider-side relay pair and
// serves the connection once both halves arrived.
func (c *Client) joinRelayStream(ctx context.Context, appID, connID string, dir uint8, stream net.Conn) {
	c.mu.Lock()
	j := c.relayParts[connID]
	if j == nil {
		j = &relayJoin{app: appID}
		c.relayParts[connID] = j
		// The counterpart is opened back-to-back; if it never arrives
		// (server died mid-open), do not leak the half.
		time.AfterFunc(15*time.Second, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			if jj, ok := c.relayParts[connID]; ok {
				delete(c.relayParts, connID)
				jj.close()
			}
		})
	}
	if dir == protocol.DirDown {
		j.pair.down = stream
	} else {
		j.pair.up = stream
	}
	if !j.pair.complete() {
		c.mu.Unlock()
		return
	}
	delete(c.relayParts, connID)
	pair := j.pair
	appID = j.app
	rt := c.active[appID]
	c.mu.Unlock()
	if rt == nil {
		c.log.Warn("relay pair for unknown app", "app", appID, "conn", connID)
		pair.close()
		return
	}
	go c.pipeRelayLocal(ctx, rt, connID, pair)
}

// pipeRelayLocal serves a relayed connection: dial the local application
// and bridge it to the stream pair with per-direction EOF.
func (c *Client) pipeRelayLocal(ctx context.Context, rt *appRuntime, connID string, p streamPair) {
	defer p.close()
	d := net.Dialer{Timeout: 5 * time.Second}
	local, err := d.DialContext(ctx, "tcp", rt.spec.Local)
	if err != nil {
		msg := fmt.Sprintf("local application %s unreachable: %v", rt.spec.Local, err)
		rt.lastErr.Store(msg)
		c.setLocalHealth(rt.spec.ID, false)
		c.notifyReady(connID, false, msg)
		return
	}
	defer local.Close()
	c.notifyReady(connID, true, "")
	rt.lastErr.Store("")
	c.setLocalHealth(rt.spec.ID, true)
	c.log.Debug("relay pair established", "app", rt.spec.ID, "conn", connID)

	upDone := make(chan error, 1)   // user → app
	downDone := make(chan error, 1) // app → user
	go func() {
		_, err := io.Copy(local, p.up)
		// Upload EOF: the local application sees a write-side close and
		// can flush its replies; the download direction keeps flowing.
		if tc, ok := local.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		_ = p.up.Close()
		upDone <- eofAsNil(err)
	}()
	go func() {
		_, err := io.Copy(p.down, local)
		_ = p.down.Close()
		downDone <- eofAsNil(err)
	}()
	var upErr, downErr error
	for finished := 0; finished < 2; {
		select {
		case upErr = <-upDone:
			finished++
		case downErr = <-downDone:
			finished++
		}
		if (upErr != nil || downErr != nil) && finished < 2 {
			p.close()
			_ = local.Close()
		}
	}
}
