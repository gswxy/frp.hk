package server

import (
	"errors"
	"io"
	"net"
	"sync/atomic"
)

// statConn wraps a device-side connection and accounts traffic as it
// flows, so the console shows live numbers instead of end-of-connection
// totals. Direction semantics from the server's viewpoint:
//
//	Write → BytesIn  (internet traffic toward the application)
//	Read  → BytesOut (application responses toward the internet)
type statConn struct {
	net.Conn
	in  *atomic.Int64
	out *atomic.Int64
}

func newStatConn(c net.Conn, in, out *atomic.Int64) *statConn {
	return &statConn{Conn: c, in: in, out: out}
}

func (c *statConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.in.Add(int64(n))
	return n, err
}

func (c *statConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.out.Add(int64(n))
	return n, err
}

// pipeCloser is one side of a bidirectional pipe.
type pipeCloser interface {
	io.Reader
	io.Writer
	Close() error
}

// pipePair bridges two streams without traffic accounting (peer relays
// keep their own counters on the devices).
//
// pipeBidir's arguments are per-copy: aR feeds copy1, bW receives it
// (and mirrored for copy2). Passing the same conn as a copy's reader
// AND writer loops a stream into itself — the args must cross.
func pipePair(a, b net.Conn) {
	pipeBidir(a, b, a, b, a, b, nil)
}

// pipeBidir copies a↔b. As soon as EITHER direction finishes (EOF or
// error), both sides are closed so the other direction cannot block
// forever on a peer that will never send again; the second copy then
// drains. This trades TCP half-close for guaranteed teardown — see the
// platform notes. Used by packet-style paths (mesh, peer relays) where
// directions end together.
// onRelayEnd receives both copy errors when a relay tears down (nil = EOF).
type onRelayEnd func(firstErr, secondErr error)

func pipeBidir(aR io.Reader, aW io.Writer, aC io.Closer, bR io.Reader, bW io.Writer, bC io.Closer, onEnd onRelayEnd) {
	done := make(chan struct{}, 2)
	var firstErr, secondErr error
	go func() {
		_, firstErr = io.Copy(aW, aR)
		done <- struct{}{}
	}()
	go func() {
		_, secondErr = io.Copy(bW, bR)
		done <- struct{}{}
	}()
	<-done
	if aC != nil {
		_ = aC.Close()
	}
	if bC != nil {
		_ = bC.Close()
	}
	<-done
	if onEnd != nil {
		onEnd(firstErr, secondErr)
	}
}

// copyRet normalizes an io.Copy result for teardown decisions: smux's
// Stream.WriteTo surfaces a clean stream end as io.EOF, which here means
// "this direction finished", not failure.
func copyRet(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// bridgeRelay connects a visitor/user side to an application side over
// TWO unidirectional streams each: vUp/pUp carry user→app bytes, vDown/
// pDown carry app→user bytes. An EOF on one stream closes only that
// direction — TCP half-close semantics on transports whose streams
// cannot half-close (smux), so upload-then-download flows drain fully.
// A transport error tears the whole bridge down so a dead peer cannot
// stall it. Bytes are accounted on the application streams.
func bridgeRelay(vUp, vDown, pUp, pDown net.Conn, stat *AppStat, onEnd onRelayEnd) {
	aUp := newStatConn(pUp, &stat.BytesIn, &stat.BytesOut)
	aDown := newStatConn(pDown, &stat.BytesIn, &stat.BytesOut)
	upDone := make(chan error, 1)
	downDone := make(chan error, 1)
	go func() {
		_, err := io.Copy(aUp, vUp)
		upDone <- copyRet(err)
	}()
	go func() {
		_, err := io.Copy(vDown, aDown)
		downDone <- copyRet(err)
	}()
	var upErr, downErr error
	teardown := func() {
		_ = pUp.Close()
		_ = pDown.Close()
		_ = vUp.Close()
		_ = vDown.Close()
	}
	for finished := 0; finished < 2; {
		select {
		case upErr = <-upDone:
			finished++
			_ = pUp.Close() // upload done → the app side learns EOF
		case downErr = <-downDone:
			finished++
			_ = vDown.Close() // download done → the user side learns EOF
		}
		if (upErr != nil || downErr != nil) && finished < 2 {
			teardown() // error: fail fast instead of waiting for the peer
		}
	}
	if onEnd != nil {
		onEnd(upErr, downErr)
	}
}
