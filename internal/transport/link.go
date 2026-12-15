package transport

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/quic-go/quic-go"
)

// Link is the transport-neutral session API shared by the TLS+smux and
// QUIC transports. The server and client control loops only depend on
// this interface, so the wire can be chosen per deployment without
// touching protocol logic.
type Link interface {
	// Send writes one control frame.
	Send(t protocol.MsgType, payload any) error
	// Recv reads one control frame.
	Recv() (*protocol.Frame, error)
	// AcceptControl returns the control stream (server side).
	AcceptControl() (net.Conn, error)
	// ClearReadDeadline removes handshake-phase deadlines.
	ClearReadDeadline()
	// OpenStream opens a data stream toward the other side and writes the
	// DataHeader.
	OpenStream(hdr *protocol.DataHeader) (net.Conn, error)
	// AcceptStream returns the next data stream opened by the other side.
	AcceptStream() (net.Conn, error)
	// Close tears the session down.
	Close() error
	// IsClosed reports whether the session terminated.
	IsClosed() bool
	// RemoteAddr is the underlying peer address.
	RemoteAddr() net.Addr
	// Transport names the wire ("tcp+tls" or "quic").
	Transport() string
}

// Compile-time checks that both transports satisfy Link.
var (
	_ Link = (*Session)(nil)
	_ Link = (*QuicLink)(nil)
)

// QuicALPN identifies FRP.HK control traffic on QUIC.
const QuicALPN = "frphk-ctrl/1"

// quicStreamConn adapts *quic.Stream to net.Conn for the Link surface
// (QUIC streams lack LocalAddr; the session's address stands in).
type quicStreamConn struct {
	*quic.Stream
	sess *quic.Conn
}

func (c quicStreamConn) LocalAddr() net.Addr  { return c.sess.LocalAddr() }
func (c quicStreamConn) RemoteAddr() net.Addr { return c.sess.RemoteAddr() }

// QuicLink is a Link backed by a QUIC connection. Streams map one-to-one
// to multiplexed streams; the first stream opened by the client is the
// control stream, exactly like the smux transport.
type QuicLink struct {
	conn   net.PacketConn
	sess   *quic.Conn
	ctrl   *quic.Stream
	ctrlMu sync.Mutex // header and payload form one control frame
}

// DialQuic dials the server control plane over QUIC with fingerprint
// pinning, then opens the control stream.
func DialQuic(ctx context.Context, addr string, tlsCfg *tls.Config) (*QuicLink, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("transport: bad address %q: %w", addr, err)
	}
	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, err
	}
	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{})
	if err != nil {
		return nil, err
	}
	cfg := &tls.Config{
		MinVersion:            tls.VersionTLS12,
		InsecureSkipVerify:    true, //nolint:gosec // fingerprint pinning replaces chain verification
		VerifyPeerCertificate: tlsCfg.VerifyPeerCertificate,
		ServerName:            host,
		NextProtos:            []string{QuicALPN},
	}
	qsess, err := quic.Dial(ctx, udpConn, udpAddr, cfg, &quic.Config{
		MaxIdleTimeout:  45 * time.Second,
		KeepAlivePeriod: 15 * time.Second,
		EnableDatagrams: false,
	})
	if err != nil {
		_ = udpConn.Close()
		return nil, fmt.Errorf("transport: quic dial: %w", err)
	}
	ctrl, err := qsess.OpenStreamSync(ctx)
	if err != nil {
		_ = qsess.CloseWithError(0, "")
		return nil, fmt.Errorf("transport: quic control stream: %w", err)
	}
	_ = ctrl.SetDeadline(time.Time{})
	return &QuicLink{conn: udpConn, sess: qsess, ctrl: ctrl}, nil
}

// AcceptQuic wraps an inbound QUIC connection; the control stream is the
// first stream the client opens.
func AcceptQuic(qconn *quic.Conn) *QuicLink {
	return &QuicLink{sess: qconn}
}

// Send implements Link.
func (q *QuicLink) Send(t protocol.MsgType, payload any) error {
	var body []byte
	var err error
	if payload != nil {
		body, err = protocol.Marshal(payload)
		if err != nil {
			return err
		}
	}
	q.ctrlMu.Lock()
	defer q.ctrlMu.Unlock()
	return protocol.WriteFrame(q.ctrl, t, 0, body)
}

// Recv implements Link.
func (q *QuicLink) Recv() (*protocol.Frame, error) { return protocol.ReadFrame(q.ctrl) }

// AcceptControl implements Link.
func (q *QuicLink) AcceptControl() (net.Conn, error) {
	if q.ctrl != nil {
		return quicStreamConn{Stream: q.ctrl, sess: q.sess}, nil
	}
	s, err := q.sess.AcceptStream(context.Background())
	if err != nil {
		return nil, fmt.Errorf("transport: quic accept control: %w", err)
	}
	q.ctrl = s
	return quicStreamConn{Stream: s, sess: q.sess}, nil
}

// ClearReadDeadline implements Link.
func (q *QuicLink) ClearReadDeadline() {
	if q.ctrl != nil {
		_ = q.ctrl.SetReadDeadline(time.Time{})
		_ = q.ctrl.SetWriteDeadline(time.Time{})
	}
}

// OpenStream implements Link.
func (q *QuicLink) OpenStream(hdr *protocol.DataHeader) (net.Conn, error) {
	s, err := q.sess.OpenStreamSync(context.Background())
	if err != nil {
		return nil, fmt.Errorf("transport: quic open stream: %w", err)
	}
	body, err := protocol.Marshal(hdr)
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := protocol.WriteFrame(s, protocol.TypeDataHeader, 0, body); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("transport: quic write header: %w", err)
	}
	return quicStreamConn{Stream: s, sess: q.sess}, nil
}

// AcceptStream implements Link.
func (q *QuicLink) AcceptStream() (net.Conn, error) {
	s, err := q.sess.AcceptStream(context.Background())
	if err != nil {
		return nil, err
	}
	return quicStreamConn{Stream: s, sess: q.sess}, nil
}

// Close implements Link.
func (q *QuicLink) Close() error {
	_ = q.sess.CloseWithError(0, "closed")
	if q.conn != nil {
		_ = q.conn.Close()
	}
	return nil
}

// IsClosed implements Link.
func (q *QuicLink) IsClosed() bool { return q.sess.Context().Err() != nil }

// RemoteAddr implements Link.
func (q *QuicLink) RemoteAddr() net.Addr { return q.sess.RemoteAddr() }

// Transport implements Link.
func (q *QuicLink) Transport() string { return "quic" }

// Transport names the wire for the smux transport.
func (s *Session) Transport() string { return "tcp+tls" }
