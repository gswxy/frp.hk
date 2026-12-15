package server

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"

	"github.com/gswxy/frp.hk/internal/natprobe"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/transport"
	"github.com/pion/stun"
	"github.com/quic-go/quic-go"
)

// UDPPlane owns the server's UDP surface for the hybrid kernel:
//
//   - the punch/probe port answers STUN binding requests (browser ICE and
//     native NAT classification) and is where the STUN responder records
//     each device's observed endpoint;
//   - the cone-test port sends the unsolicited echo used for full-cone
//     detection during classification probes;
//   - the optional QUIC port accepts control-plane sessions over QUIC.
//
// STUN discovery is public. Mapped addresses are routing hints only.
// Peer connections still require a grant and authenticated device keys.
type UDPPlane struct {
	srv   *Server
	log   *slog.Logger
	stun  *natprobe.Server
	pubIP []string // server's public IPv4/IPv6 addresses for candidates

	secondLn *net.UDPConn // second mapping probe
	punchLn  *net.UDPConn // probe/punch port (STUN)
	coneLn   *net.UDPConn // cone-test echo port
	quicLn   *quic.Listener

	wg       sync.WaitGroup
	closing  chan struct{}
	closeOne sync.Once
}

// NewUDPPlane prepares the UDP surface without binding.
func NewUDPPlane(s *Server) *UDPPlane {
	return &UDPPlane{
		srv:     s,
		log:     s.log,
		stun:    natprobe.NewServer(func(err error) { s.log.Debug("stun", "err", err) }),
		closing: make(chan struct{}),
	}
}

// PublicProbeAddrs returns the ip:port probe endpoints to advertise to
// clients (host:port strings).
func (u *UDPPlane) PublicProbeAddrs() (probe1, probe2, cone string) {
	p1, p2, c := u.srv.cfg.Server.PunchPort, u.srv.cfg.Server.PunchPort+1, u.srv.cfg.Server.ConePort()
	for _, ip := range u.pubIP {
		probe1 = net.JoinHostPort(ip, strconv.Itoa(p1))
		probe2 = net.JoinHostPort(ip, strconv.Itoa(p2))
		cone = net.JoinHostPort(ip, strconv.Itoa(c))
		if !strings.Contains(ip, ":") {
			break // prefer IPv4 form for the default advertisement
		}
	}
	return
}

// Start binds all configured UDP ports. Missing privileges or busy ports
// disable the affected feature with a log line instead of killing the
// server: forwarding must keep working when the kernel surface cannot.
func (u *UDPPlane) Start() error {
	cfg := &u.srv.cfg.Server
	if cfg.PunchPort > 0 {
		ln, err := net.ListenUDP("udp", &net.UDPAddr{Port: cfg.PunchPort})
		if err != nil {
			u.log.Warn("udp probe bind failed; direct connections disabled", "port", cfg.PunchPort, "err", err)
		} else {
			u.punchLn = ln
			u.secondLn, err = net.ListenUDP("udp", &net.UDPAddr{Port: cfg.PunchPort + 1})
			if err != nil {
				u.log.Warn("secondary mapping probe unavailable", "port", cfg.PunchPort+1, "err", err)
			}
			u.log.Info("udp probe/stun listening", "port", cfg.PunchPort)
		}
		coneLn, err := net.ListenUDP("udp", &net.UDPAddr{Port: cfg.ConePort()})
		if err != nil {
			u.log.Warn("udp cone-test bind failed", "port", cfg.ConePort(), "err", err)
		} else {
			u.coneLn = coneLn
			u.wg.Add(1)
			go u.serveCone(coneLn)
		}
		// Publish all probe sockets before a worker can read the cone listener.
		for _, sock := range []*net.UDPConn{u.punchLn, u.secondLn} {
			if sock != nil {
				u.wg.Add(1)
				go u.serveProbe(sock)
			}
		}
	}
	if cfg.QuicBind != "" {
		udpAddr, err := net.ResolveUDPAddr("udp", cfg.QuicBind)
		if err != nil {
			return fmt.Errorf("server: quic bind %s: %w", cfg.QuicBind, err)
		}
		conn, err := net.ListenUDP("udp", udpAddr)
		if err != nil {
			u.log.Warn("quic control bind failed; QUIC transport disabled", "addr", cfg.QuicBind, "err", err)
		} else {
			tlsCfg := u.srv.servingTLSConfig()
			tlsCfg.NextProtos = []string{transport.QuicALPN}
			qLn, err := quic.Listen(conn, tlsCfg, &quic.Config{MaxIdleTimeout: 0})
			if err != nil {
				u.log.Warn("quic listen failed", "err", err)
				_ = conn.Close()
			} else {
				u.quicLn = qLn
				u.wg.Add(1)
				go u.serveQuic()
				u.log.Info("quic control plane listening", "addr", cfg.QuicBind)
			}
		}
	}
	u.discoverPublicIPs()
	return nil
}

// serveProbe answers STUN binding requests and records observations.
func (u *UDPPlane) serveProbe(ln *net.UDPConn) {
	defer u.wg.Done()
	buf := make([]byte, 2048)
	for {
		n, addr, err := ln.ReadFromUDP(buf)
		if err != nil {
			return
		}
		resp, handled := u.stun.HandlePacket(buf[:n], addr)
		if !handled {
			// Non-STUN packets on this port are ignored; native punch
			// traffic flows between devices, not through the server.
			continue
		}
		if resp != nil {
			_, _ = ln.WriteToUDP(resp, addr)
		}
		// Full-cone classification: a probe whose USERNAME starts with
		// "cone:" gets one unsolicited echo from the third port. Receiving
		// it proves inbound-allowing (full-cone) NAT behavior.
		if u.coneLn != nil && strings.HasPrefix(stunUsername(buf[:n]), "cone:") {
			_, _ = u.coneLn.WriteToUDP(natprobe.ConeTestEcho(), addr)
		}
	}
}

// stunUsername extracts the USERNAME attribute from a STUN packet.
func stunUsername(pkt []byte) string {
	msg := &stun.Message{Raw: append([]byte(nil), pkt...)}
	if err := msg.Decode(); err != nil {
		return ""
	}
	var u stun.Username
	if err := u.GetFrom(msg); err != nil {
		return ""
	}
	return string(u)
}

// serveCone is the third-port echo socket.
func (u *UDPPlane) serveCone(ln *net.UDPConn) {
	defer u.wg.Done()
	buf := make([]byte, 2048)
	for {
		// The cone socket never needs inbound data; drain to keep the
		// buffer empty. Writes happen from serveProbe.
		_, _, err := ln.ReadFromUDP(buf)
		if err != nil {
			return
		}
	}
}

// serveQuic accepts QUIC control sessions.
func (u *UDPPlane) serveQuic() {
	defer u.wg.Done()
	for {
		qconn, err := u.quicLn.Accept(context.Background())
		if err != nil {
			return
		}
		go func() {
			defer qconn.CloseWithError(0, "")
			link := transport.AcceptQuic(qconn)
			if err := u.srv.serveLink(link); err != nil {
				u.log.Debug("quic device connection ended", "remote", qconn.RemoteAddr(), "reason", err)
			}
		}()
	}
}

// Observed returns the server-observed UDP endpoint for a device.
func (u *UDPPlane) Observed(deviceID string) (string, bool) {
	return u.stun.Observed(deviceID)
}

// discoverPublicIPs records the server's own addresses as seen outbound.
func (u *UDPPlane) discoverPublicIPs() {
	var ips []string
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
				ips = append(ips, n.IP.String())
			}
		}
	}
	u.pubIP = ips
}

// Close shuts the UDP surface down.
func (u *UDPPlane) Close() {
	u.closeOne.Do(func() {
		close(u.closing)
		if u.punchLn != nil {
			_ = u.punchLn.Close()
		}
		if u.secondLn != nil {
			_ = u.secondLn.Close()
		}
		if u.coneLn != nil {
			_ = u.coneLn.Close()
		}
		if u.quicLn != nil {
			_ = u.quicLn.Close()
		}
		u.wg.Wait()
	})
}

// sendPeerGrant is a small helper so the hub stays transport-agnostic.
func (u *UDPPlane) sendPeerGrant(ds *deviceSession, g *protocol.PeerGrant) {
	if err := ds.sess.Send(protocol.TypePeerGrant, g); err != nil {
		u.log.Debug("peer grant send failed", "device", ds.deviceID, "peer", g.PeerID, "err", err)
	}
}
