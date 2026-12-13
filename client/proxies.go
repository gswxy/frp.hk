package client

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/transport"
)

// appRuntime is one running application forwarder.
type appRuntime struct {
	spec   config.AppSpec
	cancel context.CancelFunc
	wg     sync.WaitGroup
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
func (c *Client) handleStream(ctx context.Context, sess *transport.Session, stream *transport.Stream) {
	defer stream.Close()

	// Every data stream starts with a DataHeader frame.
	hdr, err := protocol.ReadFrame(stream)
	if err != nil {
		return
	}
	if hdr.Type != protocol.TypeDataHeader {
		return
	}
	var h protocol.DataHeader
	if err := protocol.Unmarshal(hdr.Body, &h); err != nil {
		return
	}

	if h.Visitor != "" {
		c.completeVisitor(h.Visitor, stream)
		return
	}

	c.mu.Lock()
	rt := c.active[h.AppID]
	c.mu.Unlock()
	if rt == nil {
		return // app removed meanwhile
	}

	switch rt.spec.Kind {
	case config.KindUDP:
		c.pipeUDP(ctx, rt, stream)
	default:
		c.pipeTCP(ctx, rt, stream)
	}
}

// pipeTCP dials the local application and pipes both directions.
func (c *Client) pipeTCP(ctx context.Context, rt *appRuntime, stream *transport.Stream) {
	d := net.Dialer{Timeout: 5 * time.Second}
	local, err := d.DialContext(ctx, "tcp", rt.spec.Local)
	if err != nil {
		msg := fmt.Sprintf("local application %s unreachable: %v", rt.spec.Local, err)
		rt.lastErr.Store(msg)
		c.setLocalHealth(rt.spec.ID, false)
		return
	}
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
	<-done
	<-done
	_ = local.Close()
}

// pipeUDP handles one remote-peer UDP session stream: frames in, datagrams
// to the local application, replies back as frames.
func (c *Client) pipeUDP(ctx context.Context, rt *appRuntime, stream *transport.Stream) {
	lconn, err := net.Dial("udp", rt.spec.Local)
	if err != nil {
		rt.lastErr.Store(fmt.Sprintf("local udp application %s unreachable: %v", rt.spec.Local, err))
		c.setLocalHealth(rt.spec.ID, false)
		return
	}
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
	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go c.handleVisitorConn(ctx, spec, conn)
		}
	}()
	return rt, nil
}

// handleVisitorConn requests a private-access relay for one local
// connection and pipes it to the data stream the server opens for us.
func (c *Client) handleVisitorConn(ctx context.Context, spec config.VisitorSpec, conn net.Conn) {
	defer conn.Close()
	sess := c.sess.Load()
	if sess == nil {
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

	if err := sess.Send(protocol.TypeVisitorOpen, &protocol.VisitorOpen{VisitorID: spec.ID, ConnID: connID}); err != nil {
		return
	}

	// The server answers with a VisitorReply and then bridges a data
	// stream identified by ConnID. Either may arrive first.
	remote, ok := c.awaitVisitorSide(ctx, connID, ch, 10*time.Second)
	if !ok {
		return
	}
	defer remote.Close()

	done := make(chan struct{}, 2)
	go func() {
		io.Copy(remote, conn) //nolint:errcheck // close propagates
		done <- struct{}{}
	}()
	go func() {
		io.Copy(conn, remote) //nolint:errcheck // close propagates
		done <- struct{}{}
	}()
	<-done
	<-done
}

// awaitVisitorSide waits for the bridged data stream. A nil value on the
// channel signals that the server refused the request.
func (c *Client) awaitVisitorSide(ctx context.Context, connID string, ch chan net.Conn, timeout time.Duration) (*transport.Stream, bool) {
	select {
	case got := <-ch:
		if got == nil {
			return nil, false
		}
		s, ok := got.(*transport.Stream)
		if !ok {
			return nil, false
		}
		return s, true
	case <-time.After(timeout):
		return nil, false
	case <-ctx.Done():
		return nil, false
	}
}

// completeVisitor hands a bridged data stream to the waiting local
// connection, or parks it briefly when the stream arrived before the
// waiter started selecting.
func (c *Client) completeVisitor(connID string, stream *transport.Stream) {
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
		if s, ok := c.visitorStreams[connID]; ok && s == stream {
			delete(c.visitorStreams, connID)
			_ = s.Close()
		}
	})
}
