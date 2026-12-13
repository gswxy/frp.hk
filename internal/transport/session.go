package transport

import (
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/xtaci/smux/v2"
)

// MuxConfig tunes the multiplexer. Frames are large enough for high
// throughput while stream windows keep head-of-line blocking bounded.
func MuxConfig() *smux.Config {
	cfg := smux.DefaultConfig()
	cfg.KeepAliveInterval = 10 * time.Second
	cfg.KeepAliveTimeout = 30 * time.Second
	cfg.MaxFrameSize = 32768
	cfg.MaxReceiveBuffer = 4 * 1024 * 1024
	cfg.MaxStreamBuffer = 2 * 1024 * 1024
	return cfg
}

// Stream aliases the multiplexer's stream type.
type Stream = smux.Stream

// MuxSession exposes the underlying multiplexer for callers that need
// stream-level control beyond the Link interface.
func (s *Session) MuxSession() *smux.Session { return s.sess }

// Session wraps one multiplexed connection between a device and the server.
//
// Stream layout:
//   - The client opens exactly one control stream right after connecting;
//     it carries protocol frames in both directions.
//   - The server opens data streams as needed (public inbound connections,
//     visitor connections). Every data stream starts with a DataHeader.
type Session struct {
	sess *smux.Session
	ctrl net.Conn

	ctrlMu sync.Mutex
	closed bool
}

// DialSession is the client-side entry: it creates the multiplexer and
// opens the control stream.
func DialSession(conn net.Conn) (*Session, error) {
	sess, err := smux.Client(conn, MuxConfig())
	if err != nil {
		return nil, fmt.Errorf("transport: mux: %w", err)
	}
	ctrl, err := sess.OpenStream()
	if err != nil {
		_ = sess.Close()
		return nil, fmt.Errorf("transport: control stream: %w", err)
	}
	return &Session{sess: sess, ctrl: ctrl}, nil
}

// AcceptSession is the server-side entry: it wraps an incoming TLS
// connection. The control stream is the first stream the client opens.
func AcceptSession(conn net.Conn) (*Session, error) {
	sess, err := smux.Server(conn, MuxConfig())
	if err != nil {
		return nil, fmt.Errorf("transport: mux: %w", err)
	}
	return &Session{sess: sess}, nil
}

// ClearReadDeadline removes the handshake-phase deadline from the control
// stream once authentication has completed; steady-state liveness is
// handled by multiplexer keepalives instead.
func (s *Session) ClearReadDeadline() {
	s.ctrlMu.Lock()
	defer s.ctrlMu.Unlock()
	if s.ctrl != nil {
		_ = s.ctrl.SetReadDeadline(time.Time{})
	}
}

// AcceptControl returns the control stream established by the client.
// It must be called once before any data streams are accepted.
func (s *Session) AcceptControl() (net.Conn, error) {
	if s.ctrl != nil {
		return s.ctrl, nil
	}
	stream, err := s.sess.AcceptStream()
	if err != nil {
		return nil, fmt.Errorf("transport: accept control stream: %w", err)
	}
	s.ctrl = stream
	return stream, nil
}

// AcceptStream returns the next server-opened data stream.
func (s *Session) AcceptStream() (net.Conn, error) {
	return s.sess.AcceptStream()
}

// OpenStream opens a data stream toward the device and writes the header.
func (s *Session) OpenStream(hdr *protocol.DataHeader) (net.Conn, error) {
	stream, err := s.sess.OpenStream()
	if err != nil {
		return nil, fmt.Errorf("transport: open data stream: %w", err)
	}
	body, err := protocol.Marshal(hdr)
	if err != nil {
		_ = stream.Close()
		return nil, err
	}
	if err := protocol.WriteFrame(stream, protocol.TypeDataHeader, 0, body); err != nil {
		_ = stream.Close()
		return nil, fmt.Errorf("transport: write data header: %w", err)
	}
	return stream, nil
}

// Send writes one control frame. Writes are serialized because the control
// stream is shared by all senders.
func (s *Session) Send(t protocol.MsgType, payload any) error {
	s.ctrlMu.Lock()
	defer s.ctrlMu.Unlock()
	if s.closed {
		return errors.New("transport: session closed")
	}
	var body []byte
	var err error
	if payload != nil {
		body, err = protocol.Marshal(payload)
		if err != nil {
			return err
		}
	}
	return protocol.WriteFrame(s.ctrl, t, 0, body)
}

// Recv reads one control frame. It blocks until a frame arrives or the
// session dies.
func (s *Session) Recv() (*protocol.Frame, error) {
	return protocol.ReadFrame(s.ctrl)
}

// Close tears the session down.
func (s *Session) Close() error {
	s.ctrlMu.Lock()
	s.closed = true
	s.ctrlMu.Unlock()
	return s.sess.Close()
}

// IsClosed reports whether the multiplexer has terminated.
func (s *Session) IsClosed() bool { return s.sess.IsClosed() }

// RemoteAddr returns the underlying remote address.
func (s *Session) RemoteAddr() net.Addr { return s.sess.RemoteAddr() }
