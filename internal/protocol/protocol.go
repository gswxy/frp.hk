// Package protocol defines the FRP.HK control-plane wire protocol (version 1).
//
// All control messages travel over a single multiplexed stream protected by
// TLS. Frames are length-prefixed with a compact header; payloads are JSON
// with stable, language-neutral error codes so clients and the web console
// can localize messages independently.
package protocol

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// ProtoVersion is the current wire protocol version.
const ProtoVersion byte = 1

// MaxPayload caps any single control frame payload at 1 MiB.
const MaxPayload = 1 << 20

// HeaderSize is the fixed frame header length in bytes:
// [version(1) | type(1) | flags(2) | length(4)], all big-endian.
const HeaderSize = 8

// ErrShortFrame indicates a truncated or corrupted frame stream.
var ErrShortFrame = errors.New("protocol: short frame")

// MsgType identifies a control-plane message kind.
type MsgType uint8

// Control message types.
const (
	TypeError         MsgType = iota + 1 // generic error reply
	TypeEnrollRequest                    // client → server: bind new device
	TypeEnrollReply                      // server → client: enrollment result
	TypeAuthRequest                      // client → server: identify device
	TypeAuthChallenge                    // server → client: nonce to sign
	TypeAuthProof                        // client → server: signature over nonce
	TypeAuthReply                        // server → client: session result + config
	TypeConfigSync                       // server → client: authoritative config push
	TypeConfigAck                        // client → server: applied version or errors
	TypeStatusReport                     // client → server: per-app runtime status
	TypeHeartbeatPing                    // client → server: liveness + RTT probe
	TypeHeartbeatPong                    // server → client
	TypeVisitorOpen                      // visitor client → server: request private access
	TypeVisitorReply                     // server → visitor client
	TypeDataReady                        // provider client → server: local dial result
	TypeDataHeader                       // first frame on every data stream
	TypePathReport                       // client → server: connectivity + NAT snapshot
	TypePeerNegotiate                    // client → server: request direct path to a peer
	TypePeerGrant                        // server → client: punch/relay coordination
	TypePeerSignal                       // both ways: QUIC/P2P establishment signals
	TypePeerState                        // client → server: direct link health
	TypeWebSignal                        // server → client: browser WebRTC signaling
	TypeWebStat                          // client → server: browser direct stats
)

// String names a message type (used in logs).
func (t MsgType) String() string {
	names := [...]string{
		"error", "enroll_request", "enroll_reply", "auth_request",
		"auth_challenge", "auth_proof", "auth_reply", "config_sync",
		"config_ack", "status_report", "heartbeat_ping", "heartbeat_pong",
		"visitor_open", "visitor_reply", "data_ready", "data_header",
		"path_report", "peer_negotiate", "peer_grant", "peer_signal",
		"peer_state", "web_signal", "web_stat",
	}
	if int(t) < len(names) && t > 0 {
		return names[t-1]
	}
	return fmt.Sprintf("msg(%d)", t)
}

// Frame is one protocol message on the wire.
type Frame struct {
	Type  MsgType
	Flags uint16
	Body  []byte
}

// WriteFrame serializes one frame to w.
func WriteFrame(w io.Writer, t MsgType, flags uint16, body []byte) error {
	if len(body) > MaxPayload {
		return fmt.Errorf("protocol: frame body %d exceeds %d", len(body), MaxPayload)
	}
	var hdr [HeaderSize]byte
	hdr[0] = ProtoVersion
	hdr[1] = byte(t)
	binary.BigEndian.PutUint16(hdr[2:4], flags)
	binary.BigEndian.PutUint32(hdr[4:8], uint32(len(body)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(body) > 0 {
		if _, err := w.Write(body); err != nil {
			return err
		}
	}
	return nil
}

// ReadFrame reads one frame from r, enforcing a version check.
func ReadFrame(r io.Reader) (*Frame, error) {
	var hdr [HeaderSize]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err // io.EOF means clean stream close
	}
	if hdr[0] != ProtoVersion {
		return nil, fmt.Errorf("protocol: unsupported version %d", hdr[0])
	}
	n := binary.BigEndian.Uint32(hdr[4:8])
	if n > MaxPayload {
		return nil, fmt.Errorf("protocol: frame body %d exceeds %d", n, MaxPayload)
	}
	f := Frame{
		Type:  MsgType(hdr[1]),
		Flags: binary.BigEndian.Uint16(hdr[2:4]),
	}
	if n > 0 {
		f.Body = make([]byte, n)
		if _, err := io.ReadFull(r, f.Body); err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) {
				return nil, ErrShortFrame
			}
			return nil, err
		}
	}
	return &f, nil
}

// Marshal encodes v as the frame body.
func Marshal(v any) ([]byte, error) { return json.Marshal(v) }

// Unmarshal decodes a frame body into v.
func Unmarshal(body []byte, v any) error {
	if len(body) == 0 {
		return errors.New("protocol: empty frame body")
	}
	return json.Unmarshal(body, v)
}

// DataHeader is the first frame on every data stream opened by the server
// on a device session. After this frame the stream carries raw application
// bytes in both directions (except UDP streams, see UDPFrame).
type DataHeader struct {
	AppID   string `json:"app,omitempty"`
	ConnID  string `json:"conn,omitempty"`
	Dir     uint8  `json:"dir,omitempty"`     // stream direction for relay pairs (see Dir*)
	Visitor string `json:"visitor,omitempty"` // set for visitor-side streams
	Peer    string `json:"peer,omitempty"`    // server-relayed peer stream: other device
	RelayID string `json:"relay,omitempty"`   // correlation id for peer relay bridges
	Mesh    bool   `json:"mesh,omitempty"`    // stream carries mesh datagrams
}

// Stream direction for relayed TCP connections. smux streams have no
// wire-level half-close, so the server relays one connection as TWO
// unidirectional streams: an EOF on a stream ends only that direction,
// which is exactly TCP half-close semantics. Upload-then-download flows
// (uploads, echo protocols) drain correctly on every transport; peers
// with native half-close (direct QUIC links) use a single duplex stream.
const (
	DirDuplex uint8 = iota // single bidirectional stream (direct links, UDP, legacy)
	DirUp                  // visitor/user → application direction
	DirDown                // application → visitor/user direction
)

// UDPFrame is one datagram carried over a UDP data stream. It uses a
// compact binary layout to avoid base64 inflation:
// [keyLen(2) | key(keyLen) | dataLen(4) | data(dataLen)].
type UDPFrame struct {
	Key  string // per-client session key identifying the remote UDP peer
	Data []byte
}

// WriteUDPFrame serializes a UDPFrame to w.
func WriteUDPFrame(w io.Writer, f *UDPFrame) error {
	if len(f.Key) > 0xFFFF || len(f.Data) > MaxPayload-6 {
		return errors.New("protocol: udp frame too large")
	}
	var hdr [6]byte
	binary.BigEndian.PutUint16(hdr[0:2], uint16(len(f.Key)))
	binary.BigEndian.PutUint32(hdr[2:6], uint32(len(f.Data)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if _, err := w.Write([]byte(f.Key)); err != nil {
		return err
	}
	_, err := w.Write(f.Data)
	return err
}

// ReadUDPFrame reads one UDPFrame from r.
func ReadUDPFrame(r io.Reader) (*UDPFrame, error) {
	var hdr [6]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	keyLen := int(binary.BigEndian.Uint16(hdr[0:2]))
	dataLen := int(binary.BigEndian.Uint32(hdr[2:6]))
	if keyLen > 512 || dataLen > MaxPayload-6 {
		return nil, errors.New("protocol: udp frame too large")
	}
	f := UDPFrame{Key: string(make([]byte, keyLen)), Data: make([]byte, dataLen)}
	keyBuf := []byte(f.Key)
	if _, err := io.ReadFull(r, keyBuf); err != nil {
		return nil, err
	}
	f.Key = string(keyBuf)
	if _, err := io.ReadFull(r, f.Data); err != nil {
		return nil, err
	}
	return &f, nil
}
