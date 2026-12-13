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
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// The socket passes through three phases: discovery writes, punch
	// receives, then QUIC owns it exclusively. The stop channel hands
	// reads over without the receive loop stealing QUIC handshake
	// packets.
	stopRx := make(chan struct{})
	rxStopped := make(chan struct{})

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
		interval := 250 * time.Millisecond
		t := time.NewTimer(0)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stopRx:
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
		defer close(rxStopped)
		buf := make([]byte, 2048)
		for {
			_ = sock.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
			n, from, err := sock.ReadFromUDP(buf)
			if err != nil {
				select {
				case <-ctx.Done():
					return
				case <-stopRx:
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
				select {
				case peerCh <- from:
				default:
				}
			}
			if pktType == pktPong {
				select {
				case pongCh <- from:
				default:
				}
				return
			}
		}
	}()

	var peer *net.UDPAddr
	if p.Initiator {
		select {
		case peer = <-pongCh:
		case <-ctx.Done():
			return nil, fmt.Errorf("punch: no reply from %s within %s", p.PeerID, timeout)
		}
	} else {
		select {
		case peer = <-peerCh:
		case <-ctx.Done():
			return nil, fmt.Errorf("punch: no packets from %s within %s", p.PeerID, timeout)
		}
	}

	// Hand the socket to QUIC: stop discovery and punch reads, wait for
	// the read loop to release the socket, clear the loop's expired
	// deadline and dial or listen. quic-go never sets read deadlines
	// itself, so a stale one would break all of its receives.
	close(stopRx)
	<-rxStopped
	_ = sock.SetReadDeadline(time.Time{})
	cancel()

	// Both roles present their device certificate and require one from
	// the peer: the dialer additionally pins the exact peer device key.
	tlsCfg, err := selfTLS(priv)
	if err != nil {
		return nil, err
	}
	peerCfg := tlsCfg.Clone()
	peerCfg.InsecureSkipVerify = true //nolint:gosec // peer device key pinned below
	peerCfg.VerifyPeerCertificate = verifyPeerKey(p.PeerKey)

	start := time.Now()
	if p.Initiator {
		qcfg := highBDPConfig()
		conn, err := quic.Dial(context.Background(), sock, peer, peerCfg, qcfg)
		if err != nil {
			return nil, fmt.Errorf("punch: quic dial: %w", err)
		}
		return &Result{Conn: conn, RemoteUDP: peer, Elapsed: time.Since(start)}, nil
	}

	// Responder: run a QUIC listener bound to the punched socket. The
	// accept window slightly exceeds the overall punch timeout so a slow
	// initiator still gets in.
	listener, err := quic.Listen(sock, tlsCfg, highBDPConfig())
	if err != nil {
		return nil, fmt.Errorf("punch: quic listen: %w", err)
	}
	acceptCtx, acceptCancel := context.WithTimeout(context.Background(), timeout+4*time.Second)
	defer acceptCancel()
	conn, err := listener.Accept(acceptCtx)
	if err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("punch: quic accept: %w", err)
	}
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

// SelfTLS creates the ephemeral self-signed certificate presented on
// direct links. Its key is the device identity key, so the certificate is
// never a secret and rotating it means re-enrolling.
func selfTLS(priv ed25519.PrivateKey) (*tls.Config, error) {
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
		MinVersion:   tls.VersionTLS13,
		NextProtos:   []string{ALPN},
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequireAnyClientCert,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			// Server-side role: accept any client cert here; per-peer key
			// pinning happens after the handshake via ConnectionState when
			// needed. Punch dialers always pin (see verifyPeerKey).
			if len(rawCerts) == 0 {
				return errors.New("punch: client presented no certificate")
			}
			return nil
		},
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

// RelayHeader prefixes datagrams sent over server-relayed peer streams so
// both sides can frame IP packets without inventing a new wire protocol:
// [len(4)][packet] repeated.
func WriteRelayDatagram(w interface{ Write([]byte) (int, error) }, packet []byte) error {
	// ONE Write for header+body: two separate writes can leave a bare
	// length prefix behind if the stream dies between them, permanently
	// desyncing the peer's reader.
	buf := make([]byte, 4+len(packet))
	binary.BigEndian.PutUint32(buf[:4], uint32(len(packet)))
	copy(buf[4:], packet)
	_, err := w.Write(buf)
	return err
}

// ReadRelayDatagram reads one length-prefixed datagram.
func ReadRelayDatagram(r interface{ Read([]byte) (int, error) }) ([]byte, error) {
	var hdr [4]byte
	if _, err := readFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > 1<<18 {
		return nil, errors.New("punch: relay datagram size out of range")
	}
	buf := make([]byte, n)
	if _, err := readFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func readFull(r interface{ Read([]byte) (int, error) }, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := r.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// Grant provides a tiny helper for deterministic role selection.
func Initiator(selfID, peerID string) bool { return selfID < peerID }

var _ = protocol.PeerPunch{} // keep the protocol definition linked to this wire format
