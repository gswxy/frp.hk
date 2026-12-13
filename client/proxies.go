package client

import (
	"context"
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
		c.completeVisitor(h.Visitor, stream) // ownership transferred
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

	// EOF forwarding: when the visitor stops sending, half-close the
	// LOCAL socket so echo-style applications flush their replies.
	if connID != "" {
		eofCh := make(chan struct{}, 1)
		c.mu.Lock()
		c.streamEOF[connID] = eofCh
		c.mu.Unlock()
		defer func() {
			c.mu.Lock()
			delete(c.streamEOF, connID)
			c.mu.Unlock()
		}()
		go func() {
			select {
			case <-eofCh:
				if tc, ok := local.(*net.TCPConn); ok {
					_ = tc.CloseWrite()
				}
			case <-ctx.Done():
			}
		}()
	}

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
// server-relayed stream.
func (c *Client) handleVisitorConn(ctx context.Context, spec config.VisitorSpec, conn net.Conn) {
	defer conn.Close()
	lp := c.link.Load()
	if lp == nil {
		c.log.Warn("visitor conn refused: no session", "visitor", spec.ID)
		return
	}
	sess := *lp
	// Direct path first: when an authorized peer link to the provider is
	// up, the traffic skips the server relay entirely.
	if direct := c.dialSTCPDirect(spec); direct != nil {
		c.pipeVisitor(spec, conn, direct, "direct", "")
		return
	}
	connID := newConnID()
	ch := make(chan net.Conn, 1)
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

	// The server answers with a VisitorReply and then bridges a data
	// stream identified by ConnID. Either may arrive first.
	remote, ok := c.awaitVisitorSide(ctx, connID, ch, 15*time.Second)
	if !ok {
		c.log.Warn("visitor stream never arrived", "visitor", spec.ID, "conn", connID)
		return
	}
	c.pipeVisitor(spec, conn, remote, "relay", connID)
}

// halfCloser is implemented by TCP connections and the QUIC stream
// adapter; closing only the send direction lets echo-style flows finish
// downloading after the upload completes.
type halfCloser interface{ CloseWrite() error }

// pipeVisitor bridges the user connection and the remote path with
// half-close semantics: when the upload finishes, the remote's receive
// direction sees EOF while the download keeps flowing until the remote
// closes. Both sides are torn down only when the download completes (or
// errors).
func (c *Client) pipeVisitor(spec config.VisitorSpec, conn, remote net.Conn, via string, currentConnID string) {
	defer remote.Close()
	defer conn.Close()
	c.log.Info("visitor path established", "visitor", spec.ID, "via", via)

	upDone := make(chan error, 1)
	downDone := make(chan error, 1)
	go func() {
		_, err := io.Copy(remote, conn)
		if err == nil {
			// Upload finished: signal EOF without killing the download.
			// QUIC streams half-close natively; relayed smux streams get
			// an explicit control signal the provider turns into a local
			// TCP half-close.
			if hc, ok := remote.(halfCloser); ok {
				_ = hc.CloseWrite()
			} else if lp := c.link.Load(); lp != nil {
				_ = (*lp).Send(protocol.TypeHalfClose, &protocol.HalfClose{ConnID: currentConnID})
			} else {
				_ = remote.Close()
			}
			if hc, ok := conn.(halfCloser); ok {
				_ = hc.CloseWrite()
			}
		}
		upDone <- err
	}()
	go func() {
		_, err := io.Copy(conn, remote)
		downDone <- err
	}()
	upErr := <-upDone
	downErr := <-downDone
	_ = remote.Close()
	_ = conn.Close()
	c.log.Info("visitor path finished", "visitor", spec.ID, "via", via,
		"user_to_remote", fmt.Sprintf("%v", upErr), "remote_to_user", fmt.Sprintf("%v", downErr))
}

// awaitVisitorSide waits for the bridged data stream. A nil value on the
// channel signals that the server refused the request.
func (c *Client) awaitVisitorSide(ctx context.Context, connID string, ch chan net.Conn, timeout time.Duration) (net.Conn, bool) {
	select {
	case got := <-ch:
		if got == nil {
			c.log.Warn("visitor request refused by server", "conn", connID)
			return nil, false
		}
		return got, true
	case <-time.After(timeout):
		c.log.Warn("visitor stream timeout", "conn", connID)
		return nil, false
	case <-ctx.Done():
		c.log.Warn("visitor wait cancelled", "conn", connID)
		return nil, false
	}
}

// completeVisitor hands a bridged data stream to the waiting local
// connection, or parks it briefly when the stream arrived before the
// waiter started selecting.
func (c *Client) completeVisitor(connID string, stream net.Conn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ch, ok := c.pending[connID]; ok {
		select {
		case ch <- stream:
			return
		default:
		}
	}
	// Nobody is waiting yet: park the stream and drop it after a grace
	// period so a stale stream cannot leak.
	c.visitorStreams[connID] = stream
	time.AfterFunc(15*time.Second, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if s, ok := c.visitorStreams[connID]; ok {
			delete(c.visitorStreams, connID)
			_ = s.Close()
		}
	})
}
