package client

import (
	"context"
	"net"
	"sync"
	"time"

	"github.com/gswxy/frp.hk/internal/natprobe"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/transport"
)

// pathAgent owns the client's connectivity discovery: one UDP socket
// reused for NAT classification, STUN keepalives and hole punching, a
// periodic report to the server, and local network change detection that
// triggers re-probing and (when the control session dies) reconnection.
type pathAgent struct {
	c    *Client
	mu   sync.Mutex
	sock *net.UDPConn // the shared punch/probe socket
	use  sync.Mutex   // serializes probes and punches on that socket

	last    *natprobe.Result
	stopped chan struct{}
	once    sync.Once
}

// probeAddrs are the server's probe endpoints (v4 preferred).
func (p *pathAgent) probeEndpoints() (a1, a2, cone *net.UDPAddr, ok bool) {
	srv := p.c.cfg.Server
	host, _, err := net.SplitHostPort(srv)
	if err != nil {
		return nil, nil, nil, false
	}
	port1 := p.c.probePort()
	if port1 <= 0 {
		return nil, nil, nil, false
	}
	resolve := func(port int) *net.UDPAddr {
		addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(host, itoa(port)))
		if err != nil {
			return nil
		}
		return addr
	}
	a1, a2, cone = resolve(port1), resolve(port1+1), resolve(port1+2)
	if a1 == nil {
		return nil, nil, nil, false
	}
	return a1, a2, cone, true
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// socket lazily creates the shared UDP socket. IPv4 is bound explicitly:
// a dual-stack wildcard socket would report v4-mapped endpoints as IPv6
// and confuse both NAT classification and punch targets. (IPv6 probes
// get their own socket when the server advertises a v6 address.)
func (p *pathAgent) socket() (*net.UDPConn, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sock != nil {
		return p.sock, nil
	}
	sock, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return nil, err
	}
	p.sock = sock
	return sock, nil
}

// run performs an initial probe, reports to the server and re-probes on
// network changes or a timer. It exits with the control session.
func (p *pathAgent) run(ctx context.Context, sess transport.Link) {
	p.stopped = make(chan struct{})
	defer p.once.Do(func() { close(p.stopped) })

	probeAndReport := func() {
		a1, a2, cone, ok := p.probeEndpoints()
		if !ok {
			return
		}
		sock, err := p.socket()
		if err != nil {
			p.c.log.Warn("probe socket unavailable", "err", err)
			return
		}
		// Probes and punches share one socket (and therefore one NAT
		// mapping); whoever holds the mutex owns its reads.
		p.use.Lock()
		res, err := natprobe.ProbeOn(sock, p.c.st.DeviceID, a1, a2, cone, 6*time.Second)
		p.use.Unlock()
		if err != nil {
			p.c.log.Warn("nat probe failed", "err", err)
			return
		}
		p.mu.Lock()
		p.last = res
		p.mu.Unlock()
		rep := protocol.PathReport{
			HasV4:         res.HasV4,
			HasV6:         res.HasV6,
			PublicV4:      res.PublicV4,
			PublicV6:      res.PublicV6,
			NATClass:      res.NATClass,
			Candidates:    withPorts(res.Candidates, sock.LocalAddr()),
			ClientVersion: p.c.version(),
		}
		if err := sess.Send(protocol.TypePathReport, &rep); err != nil {
			p.c.log.Debug("path report failed", "err", err)
		} else {
			p.c.log.Info("path reported", "nat", res.NATClass, "v4", res.PublicV4, "v6", res.PublicV6)
		}
	}

	probeAndReport()

	watch := newNetWatch()
	defer watch.Stop()
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-sessDone(sess):
			return
		case <-watch.Changed():
			// Network changed (interface or address set): re-probe soon so
			// the server's view of our endpoints stays current.
			p.c.log.Info("network change detected; re-probing")
			p.resetSocket()
			probeAndReport()
		case <-ticker.C:
			probeAndReport()
		}
	}
}

// sessDone signals control session termination generically: Link has no
// Done channel, so the caller checks closed state via a poller.
func sessDone(sess transport.Link) <-chan struct{} {
	ch := make(chan struct{})
	go func() {
		for !sess.IsClosed() {
			time.Sleep(500 * time.Millisecond)
		}
		close(ch)
	}()
	return ch
}

// adoptSocket hands the current socket to a direct peer link: future
// probes and punches automatically create a fresh one.
func (p *pathAgent) adoptSocket() {
	p.mu.Lock()
	p.sock = nil
	p.mu.Unlock()
}

// resetSocket drops the shared socket so the next probe rebinds (and
// punches from a fresh port after network switches).
func (p *pathAgent) resetSocket() {
	p.mu.Lock()
	old := p.sock
	p.sock = nil
	p.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
}

// Snapshot returns the latest probe result.
func (p *pathAgent) Snapshot() *natprobe.Result {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last == nil {
		return nil
	}
	cp := *p.last
	return &cp
}

// withPorts appends the socket's port to bare IP candidates so peers get
// complete punch targets.
func withPorts(ips []string, local net.Addr) []string {
	_, port, err := net.SplitHostPort(local.String())
	if err != nil || port == "0" {
		return ips
	}
	out := make([]string, 0, len(ips))
	for _, ip := range ips {
		if _, _, err := net.SplitHostPort(ip); err == nil {
			out = append(out, ip)
			continue
		}
		host := ip
		if net.ParseIP(ip) != nil && net.ParseIP(ip).To4() == nil {
			host = "[" + ip + "]"
		}
		out = append(out, net.JoinHostPort(host, port))
	}
	return out
}

// ---- network change detection ----------------------------------------------

// netWatch reports local network changes by hashing interface addresses.
// A route-monitor per OS is deliberately avoided: polling keeps the code
// portable (Linux/macOS/Windows/BSD/OpenWrt) and the cadence is low.
type netWatch struct {
	stop chan struct{}
	once sync.Once
	ch   chan struct{}
}

func newNetWatch() *netWatch {
	w := &netWatch{stop: make(chan struct{}), ch: make(chan struct{}, 1)}
	go w.loop()
	return w
}

func (w *netWatch) loop() {
	last := ifaceFingerprint()
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-t.C:
			cur := ifaceFingerprint()
			if cur != last {
				last = cur
				select {
				case w.ch <- struct{}{}:
				default:
				}
			}
		}
	}
}

// Changed yields whenever the local interface set changes.
func (w *netWatch) Changed() <-chan struct{} { return w.ch }

// Stop ends the watcher.
func (w *netWatch) Stop() { w.once.Do(func() { close(w.stop) }) }

func ifaceFingerprint() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	out := ""
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		out += ifc.Name + "|"
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			out += a.String() + ","
		}
		out += ";"
	}
	return out
}
