package server

import (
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
func pipePair(a, b net.Conn) {
	pipeBidir(a, a, a, b, b, b, nil)
}

// pipeBidir copies a↔b. As soon as EITHER direction finishes (EOF or
// error), both sides are closed so the other direction cannot block
// forever on a peer that will never send again; the second copy then
// drains. This trades TCP half-close for guaranteed teardown — see the
// platform notes.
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
