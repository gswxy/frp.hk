// Package punch implements the direct-connection data path of the hybrid
// kernel: authenticated UDP hole punching between two FRP.HK devices
// followed by a QUIC session over the punched path.
//
// Security model: every punch packet carries the sender's device ID and
// an ed25519 signature by the sender's device identity key; receivers
// only accept packets signed by the peer named in the server grant, so a
// hostile third party cannot inject traffic into the negotiation. The
// QUIC session itself is authenticated by pinning the peer's device key
// (the TLS certificate is self-signed from the same key), giving mutual
// device authentication without inventing any new cryptography.
package punch

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"sync"
	"time"

	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/quic-go/quic-go"
)

// ALPN is the protocol identifier for direct device links.
const ALPN = "frphk-p2p/1"

// Packet wire format (all punch datagrams):
//
//	magic "FRPHPNCH" | version(1)=1 | type(1) | grantLen(1) grant |
//	senderLen(1) sender | nonce(16) | sig(64)
//
// The signature covers every byte before it.
var magic = [8]byte{'F', 'R', 'P', 'H', 'P', 'N', 'C', 'H'}

const (
	pktPunch byte = 1
	pktPong  byte = 2
)

func buildPacket(pktType byte, sender, grant string, nonce []byte, priv ed25519.PrivateKey) []byte {
	buf := make([]byte, 0, 8+1+1+1+len(grant)+1+len(sender)+16+64)
	buf = append(buf, magic[:]...)
	buf = append(buf, 1, pktType)
	buf = append(buf, byte(len(grant)))
	buf = append(buf, grant...)
	buf = append(buf, byte(len(sender)))
	buf = append(buf, sender...)
	buf = append(buf, nonce...)
	sig := ed25519.Sign(priv, buf)
	return append(buf, sig...)
}

func parsePacket(data []byte) (pktType byte, grant, sender string, ok bool) {
	if len(data) < 8+2+2+16+64 {
		return 0, "", "", false
	}
	if string(data[:8]) != string(magic[:]) || data[8] != 1 {
		return 0, "", "", false
	}
	pktType = data[9]
	gl := int(data[10])
	if len(data) < 12+gl {
		return 0, "", "", false
	}
	grant = string(data[11 : 11+gl])
	sl := int(data[11+gl])
	rest := data[12+gl:] // sender bytes followed by nonce and signature
	if len(rest) < sl+16+64 {
		return 0, "", "", false
	}
	sender = string(rest[:sl])
	rest = rest[sl:]
	_ = rest // nonce(16)+sig(64) stay packed; verifier needs full buffer
	return pktType, grant, sender, true
}

func verifyPacket(data []byte, peerKey ed25519.PublicKey) (pktType byte, grant, sender string, err error) {
	pktType, grant, sender, ok := parsePacket(data)
	if !ok {
		return 0, "", "", errors.New("punch: malformed packet")
	}
	sigOff := len(data) - 64
	if !ed25519.Verify(peerKey, data[:sigOff], data[sigOff:]) {
		return 0, "", "", errors.New("punch: bad signature")
	}
	return pktType, grant, sender, nil
}

func packetNonce(data []byte) []byte {
	// nonce sits directly before the trailing signature
	n := len(data) - 64 - 16
	if n < 0 {
		return nil
	}
	return data[n : n+16]
}

// Params describes one coordinated punch attempt.
type Params struct {
	GrantID string
	PeerID  string
	PeerKey ed25519.PublicKey
	// Targets are candidate ip:port endpoints of the peer (server-observed
	// plus local candidates). Each entry is host:port.
	Targets []string
	// Initiator is true when this side dials QUIC (both sides learn the
	// role from a deterministic rule, e.g. smaller device ID dials).
	Initiator bool
}

// Result reports the punch outcome.
type Result struct {
	Conn      *quic.Conn
	RemoteUDP *net.UDPAddr // the peer's working address
	Elapsed   time.Duration
}

// Exchange punches toward every target from sock until the peer's packets
// arrive, then upgrades to QUIC: the initiator dials, the responder
// accepts. The socket must be the same one used for NAT probing so the
// server-observed mapping stays valid.
func Exchange(ctx context.Context, sock *net.UDPConn, selfID string, priv ed25519.PrivateKey, p Params, timeout time.Duration) (*Result, error) {
	if len(p.PeerKey) != ed25519.PublicKeySize || len(priv) != ed25519.PrivateKeySize {
		return nil, errors.New("punch: invalid device key")
	}
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	// The socket passes through three phases: discovery writes, punch
	// receives, then QUIC owns it exclusively. Wait for both workers
	// before handing ownership over to the QUIC listener or dialer.
	var workers sync.WaitGroup
	workers.Add(2)

	var writeMu sync.Mutex
	send := func(t byte) {
		nonce := make([]byte, 16)
		_, _ = rand.Read(nonce)
		pkt := buildPacket(t, selfID, p.GrantID, nonce, priv)
		writeMu.Lock()
		defer writeMu.Unlock()
		for _, tgt := range p.Targets {
			addr, err := net.ResolveUDPAddr("udp", tgt)
			if err != nil {
				continue
			}
			_, _ = sock.WriteToUDP(pkt, addr)
		}
	}

	// Discovery cadence: fast at first, slowing down; total under timeout.
	go func() {
		defer workers.Done()
		interval := 250 * time.Millisecond
		t := time.NewTimer(0)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				send(pktPunch)
				interval = interval * 3 / 2
				if interval > time.Second {
					interval = time.Second
				}
				t.Reset(interval)
			}
		}
	}()

	// Receive loop: hands the peer address (and phase ownership) back.
	peerCh := make(chan *net.UDPAddr, 1) // first valid PUNCH (responder)
	pongCh := make(chan *net.UDPAddr, 1) // PONG seen (initiator)
	go func() {
		defer workers.Done()
		buf := make([]byte, 2048)
		for ctx.Err() == nil {
			_ = sock.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
			n, from, err := sock.ReadFromUDP(buf)
			if err != nil {
				select {
				case <-ctx.Done():
					return
				default:
					if ne, ok := err.(net.Error); ok && ne.Timeout() {
						continue
					}
					return
				}
			}
			pktType, grant, sender, err := verifyPacket(buf[:n], p.PeerKey)
			if err != nil || grant != p.GrantID || sender != p.PeerID {
				continue
			}
			// Valid peer packet: reply immediately from the same path so
			// the peer's NAT opens toward us too.
			if pktType == pktPunch {
				writeMu.Lock()
				nonce := packetNonce(buf[:n])
				ack := buildPacket(pktPong, selfID, p.GrantID, nonce, priv)
				_, _ = sock.WriteToUDP(ack, from)
				writeMu.Unlock()
				if !p.Initiator {
					peerCh <- from
					return
				}
			}
			if pktType == pktPong && p.Initiator {
				pongCh <- from
				return
			}
		}
	}()

	// Release the socket before QUIC or another probe can start. In
	// particular, a timed-out exchange must not leave a stray reader.
	ready := peerCh
	if p.Initiator {
		ready = pongCh
	}
	var peer *net.UDPAddr
	select {
	case peer = <-ready:
	case <-ctx.Done():
	}
	cancel()
	workers.Wait()
	_ = sock.SetReadDeadline(time.Time{})
	if peer == nil {
		return nil, fmt.Errorf("punch: no reply from %s: %w", p.PeerID, ctx.Err())
	}

	// Both sides pin the identity from the same coordination grant.
	peerCfg, err := peerTLS(priv, p.PeerKey)
	if err != nil {
		return nil, err
	}

	handshake, stop := context.WithTimeout(parent, timeout+4*time.Second)
	defer stop()
	start := time.Now()
	if p.Initiator {
		qcfg := highBDPConfig()
		conn, err := quic.Dial(handshake, sock, peer, peerCfg, qcfg)
		if err != nil {
			return nil, fmt.Errorf("punch: quic dial: %w", err)
		}
		return &Result{Conn: conn, RemoteUDP: peer, Elapsed: time.Since(start)}, nil
	}

	// Responder: run a QUIC listener bound to the punched socket. The
	// accept window slightly exceeds the overall punch timeout so a slow
	// initiator still gets in.
	listener, err := quic.Listen(sock, peerCfg, highBDPConfig())
	if err != nil {
		return nil, fmt.Errorf("punch: quic listen: %w", err)
	}
	conn, err := listener.Accept(handshake)
	if err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("punch: quic accept: %w", err)
	}
	context.AfterFunc(conn.Context(), func() { _ = listener.Close() })
	return &Result{Conn: conn, RemoteUDP: peer, Elapsed: time.Since(start)}, nil
}

// highBDPConfig tunes QUIC for long-fat links (e.g. carrier NAT paths at
// 50-200ms RTT): larger receive windows and a longer idle budget so
// large transfers don't stall on flow control or die mid-flight.
func highBDPConfig() *quic.Config {
	return &quic.Config{
		MaxIdleTimeout:                 60 * time.Second,
		KeepAlivePeriod:                10 * time.Second,
		EnableDatagrams:                true,
		InitialStreamReceiveWindow:     8 * 1024 * 1024,
		InitialConnectionReceiveWindow: 16 * 1024 * 1024,
	}
}

// verifyPeerKey returns a certificate verifier that accepts exactly the
// pinned device key. The certificate chain itself is self-signed; only
// the key identity matters.
func verifyPeerKey(want ed25519.PublicKey) func([][]byte, [][]*x509.Certificate) error {
	return func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		if len(rawCerts) == 0 {
			return errors.New("punch: peer presented no certificate")
		}
		cert, err := x509.ParseCertificate(rawCerts[0])
		if err != nil {
			return err
		}
		got, ok := cert.PublicKey.(ed25519.PublicKey)
		if !ok {
			return errors.New("punch: peer certificate key type mismatch")
		}
		if !got.Equal(want) {
			return errors.New("punch: peer key does not match the granted device")
		}
		return nil
	}
}

// peerTLS creates the ephemeral self-signed certificate presented on
// direct links. Its key is the device identity key, so the certificate is
// never a secret and rotating it means re-enrolling.
func peerTLS(priv ed25519.PrivateKey, peerKey ed25519.PublicKey) (*tls.Config, error) {
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "frphk-device"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, priv.Public(), priv)
	if err != nil {
		return nil, err
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
	return &tls.Config{
		MinVersion:            tls.VersionTLS13,
		NextProtos:            []string{ALPN},
		Certificates:          []tls.Certificate{cert},
		ClientAuth:            tls.RequireAnyClientCert,
		InsecureSkipVerify:    true, //nolint:gosec // exact device key pinned below
		VerifyPeerCertificate: verifyPeerKey(peerKey),
	}, nil
}

// PeerKeyFromState extracts the ed25519 device key from a QUIC
// connection's client certificate; used by listeners to confirm identity.
func PeerKeyFromState(cs quic.ConnectionState) (ed25519.PublicKey, bool) {
	if len(cs.TLS.PeerCertificates) == 0 {
		return nil, false
	}
	pub, ok := cs.TLS.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
	return pub, ok
}

const maxRelayDatagram = 1 << 18

// WriteRelayDatagram writes a [length(4)][packet] frame. Callers must
// serialize all writers and retire the stream after a failed write.
func WriteRelayDatagram(w io.Writer, packet []byte) error {
	if len(packet) == 0 || len(packet) > maxRelayDatagram {
		return errors.New("punch: relay datagram size out of range")
	}
	buf := make([]byte, 4+len(packet))
	binary.BigEndian.PutUint32(buf[:4], uint32(len(packet)))
	copy(buf[4:], packet)
	n, err := w.Write(buf)
	if err == nil && n != len(buf) {
		return io.ErrShortWrite
	}
	return err
}

// ReadRelayDatagram accepts arbitrarily fragmented stream reads.
func ReadRelayDatagram(r io.Reader) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > maxRelayDatagram {
		return nil, errors.New("punch: relay datagram size out of range")
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// Grant provides a tiny helper for deterministic role selection.
func Initiator(selfID, peerID string) bool { return selfID < peerID }

var _ = protocol.PeerPunch{} // keep the protocol definition linked to this wire format
