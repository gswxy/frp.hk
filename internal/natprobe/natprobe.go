// Package natprobe implements the connectivity discovery layer of the
// hybrid kernel: a small RFC 5389 STUN responder used by both native
// clients and browsers, plus a client-side probe that classifies the
// local NAT and reports usable endpoints.
//
// The classification intentionally answers one question — "how likely is
// UDP hole punching from here" — instead of building a full NAT taxonomy:
//
//   - public:          the machine's own address is the mapped address
//   - full_cone:       unsolicited packets from a third port get through
//   - port_restricted: same mapping for all destinations (punchable)
//   - symmetric:       different mapping per destination (hard; relay)
//
// Detection method (no external services involved):
//  1. one socket sends STUN binding requests to two server ports;
//     different mapped ports ⇒ symmetric NAT
//  2. the server additionally answers one probe from a third port;
//     if that unsolicited echo arrives ⇒ full-cone behavior
package natprobe

import (
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/pion/stun"
)

const coneTestMarker = "FRPHKCONE1" // payload of the unsolicited third-port echo

// NAT classification labels (mirrored in the protocol package's
// PathReport; both sides treat them as opaque strings).
const (
	NATPublic         = "public"
	NATFullCone       = "full_cone"
	NATPortRestricted = "port_restricted"
	NATSymmetric      = "symmetric"
	NATUnknown        = "unknown"
)

// Result is one probe outcome.
type Result struct {
	PublicV4   string   // mapped ip:port of the probe socket (IPv4 path)
	PublicV6   string   // mapped ip:port of the probe socket (IPv6 path)
	NATClass   string   // one of the classes above, or "unknown"
	Candidates []string // local interface addresses (host candidates)
	HasV4      bool
	HasV6      bool
}

// ObserveFunc receives (deviceID, observed ip:port) for every STUN probe
// carrying a device identity; the server uses it to learn peer endpoints.
type ObserveFunc func(deviceID, observed string)

// Server answers STUN binding requests on one UDP socket and sends
// full-cone test echoes from another. Both sockets are shared with the
// punch machinery via the caller-owned read loop.
type Server struct {
	logErr func(err error)

	mu        sync.Mutex
	observed  map[string]observation
	nextSweep time.Time
}

// NewServer creates a STUN responder.
func NewServer(logErr func(error)) *Server {
	if logErr == nil {
		logErr = func(error) {}
	}
	return &Server{logErr: logErr, observed: map[string]observation{}}
}

// HandlePacket processes one inbound UDP payload. It returns the response
// bytes to send back to addr (nil when the packet is not a STUN request)
// and reports whether the packet was handled at all.
func (s *Server) HandlePacket(data []byte, addr *net.UDPAddr) (resp []byte, handled bool) {
	if !stun.IsMessage(data) {
		return nil, false
	}
	msg := &stun.Message{Raw: append([]byte(nil), data...)}
	if err := msg.Decode(); err != nil {
		return nil, true // STUN but unreadable: swallow it
	}
	if msg.Type.Class != stun.ClassRequest {
		return nil, true
	}
	// Record the probe source when the request identifies its device via
	// USERNAME. Public STUN semantics: no authentication, just discovery.
	var username stun.Username
	if uerr := username.GetFrom(msg); uerr == nil && validDeviceID(string(username)) {
		s.record(string(username), addr.String(), time.Now())
	}
	xor := stun.XORMappedAddress{IP: addr.IP, Port: addr.Port}
	mapped := stun.MappedAddress{IP: addr.IP, Port: addr.Port}
	out, err := stun.Build(stun.BindingSuccess, stun.NewTransactionIDSetter(msg.TransactionID), &xor, &mapped)
	if err != nil {
		s.logErr(err)
		return nil, true
	}
	return out.Raw, true
}

// ConeTestEcho returns the unsolicited marker payload sent from the
// third port during classification probes.
func ConeTestEcho() []byte { return []byte(coneTestMarker) }

// IsConeEcho reports whether data is the cone-test marker.
func IsConeEcho(data []byte) bool { return string(data) == coneTestMarker }

// The public STUN interface also receives browser usernames. Bound both
// memory and cleanup work, and let legitimate devices refresh at capacity.
const maxObservations = 8192

type observation struct {
	address string
	expires time.Time
}

func (s *Server) record(id, addr string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !now.Before(s.nextSweep) {
		for k, v := range s.observed {
			if !now.Before(v.expires) {
				delete(s.observed, k)
			}
		}
		s.nextSweep = now.Add(time.Minute)
	}
	if _, ok := s.observed[id]; ok || len(s.observed) < maxObservations {
		s.observed[id] = observation{addr, now.Add(12 * time.Minute)}
	}
}

// Observed returns the latest observed address for a device.
func (s *Server) Observed(deviceID string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.observed[deviceID]
	if !ok || !time.Now().Before(a.expires) {
		return "", false
	}
	return a.address, true
}

// Forget drops the observation for a device.
func (s *Server) Forget(deviceID string) {
	s.mu.Lock()
	delete(s.observed, deviceID)
	s.mu.Unlock()
}

func validDeviceID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for _, c := range id {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// ---- client side -----------------------------------------------------------

// Probe performs the classification against a server reachable at the
// given UDP addresses (addr1/addr2 are two ports on the server, coneAddr
// is the third-port socket used for the full-cone test). When sock is
// non-nil it is REUSED (uniquely identifies the socket whose mapping the
// caller will punch with); otherwise a fresh socket is bound. The socket
// must not be read concurrently during the probe.
func ProbeOn(sock *net.UDPConn, deviceID string, addr1, addr2, coneAddr *net.UDPAddr, timeout time.Duration) (*Result, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	var families []string
	if sock != nil {
		if sock.LocalAddr().(*net.UDPAddr).IP.To4() != nil {
			families = []string{"udp4"}
		} else {
			families = []string{"udp6"}
		}
	} else {
		if hasFamily("udp4") {
			families = append(families, "udp4")
		}
		if hasFamily("udp6") && addr1.IP.To4() == nil {
			families = append(families, "udp6")
		}
	}
	res := &Result{NATClass: "unknown"}
	any := false
	for _, fam := range families {
		r, err := probeFamily(sock, deviceID, fam, addr1, addr2, coneAddr, timeout)
		if err != nil {
			continue
		}
		any = true
		if fam == "udp4" {
			res.HasV4 = r.HasV4
			if r.Public != "" {
				res.PublicV4 = r.Public
				if r.NATClass != "" {
					res.NATClass = r.NATClass
				}
			}
		} else {
			res.HasV6 = r.HasV6
			if r.Public != "" {
				res.PublicV6 = r.Public
			}
		}
	}
	if !any {
		return res, fmt.Errorf("natprobe: no reachable probe path")
	}
	res.Candidates = LocalCandidates()
	if res.NATClass == "unknown" && (res.PublicV4 != "" || res.PublicV6 != "") {
		res.NATClass = "port_restricted" // same mapping observed, conservative label
	}
	return res, nil
}

type familyResult struct {
	Public   string
	M2       string
	NATClass string
	HasV4    bool
	HasV6    bool
}

func probeFamily(shared *net.UDPConn, deviceID, network string, addr1, addr2, coneAddr *net.UDPAddr, timeout time.Duration) (*familyResult, error) {
	// Reuse the caller's socket when provided so the reported mapping is
	// exactly the one later punches travel on.
	sock := shared
	if sock == nil {
		bind := &net.UDPAddr{}
		// Loopback targets (tests, same-host deployments) bind the same
		// host so the identity-mapping check compares equal addresses.
		if addr1.IP != nil && addr1.IP.IsLoopback() {
			bind.IP = addr1.IP
		}
		var err error
		sock, err = net.ListenUDP(network, bind)
		if err != nil {
			return nil, err
		}
		defer sock.Close()
	}
	_ = sock.SetReadDeadline(time.Now().Add(timeout))

	m1, err := binding(sock, addr1, deviceID)
	if err != nil {
		return nil, err
	}
	out := &familyResult{Public: m1}
	if addr1.IP.To4() != nil {
		out.HasV4 = true
	} else {
		out.HasV6 = true
	}

	// Second destination on the same socket: differing mapping ⇒ symmetric.
	m2, err2 := binding(sock, addr2, deviceID)
	if err2 == nil {
		out.M2 = m2
	}

	// Full-cone test: a "cone:"-tagged probe makes the server send one
	// unsolicited echo from its third port.
	_, _ = binding(sock, addr1, "cone:"+deviceID)

	// Wait briefly for the unsolicited third-port echo.
	deadline := time.Now().Add(1200 * time.Millisecond)
	_ = sock.SetReadDeadline(deadline)
	buf := make([]byte, 1500)
	coneSeen := false
	for {
		n, from, err := sock.ReadFromUDP(buf)
		if err != nil {
			break // timeout: not full cone
		}
		if from != nil && from.IP.Equal(coneAddr.IP) && IsConeEcho(buf[:n]) {
			coneSeen = true
			break
		}
		if stun.IsMessage(buf[:n]) {
			continue // late binding responses from step one/two
		}
	}
	out.NATClass = classify(m1, out.M2, sock.LocalAddr().String(), coneSeen)
	return out, nil
}

// classify derives the NAT class from the probe evidence. Split out as a
// pure function so behavior is unit-testable without faking NATs.
//
//   - m1/m2: mapped addresses from two destinations on the same socket
//   - local: the probe socket's own address
//   - coneEcho: whether an unsolicited packet from a third port arrived
func classify(m1, m2, local string, coneEcho bool) string {
	if m1 != "" && hostOf(m1) == hostOf(local) {
		return NATPublic
	}
	if m2 != "" && portOf(m1) != portOf(m2) {
		return NATSymmetric
	}
	if coneEcho {
		return NATFullCone
	}
	return NATPortRestricted
}

// binding sends one STUN binding request and returns the mapped address.
func binding(sock *net.UDPConn, dst *net.UDPAddr, deviceID string) (string, error) {
	setters := []stun.Setter{stun.BindingRequest, stun.TransactionID}
	if deviceID != "" {
		setters = append(setters, stun.Username(deviceID))
	}
	req, err := stun.Build(setters...)
	if err != nil {
		return "", err
	}
	_ = sock.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := sock.WriteToUDP(req.Raw, dst); err != nil {
		return "", err
	}
	buf := make([]byte, 1500)
	for {
		n, _, err := sock.ReadFromUDP(buf)
		if err != nil {
			return "", err
		}
		if !stun.IsMessage(buf[:n]) {
			continue
		}
		msg := &stun.Message{Raw: append([]byte(nil), buf[:n]...)}
		if err := msg.Decode(); err != nil || msg.Type.Class != stun.ClassSuccessResponse {
			continue
		}
		if msg.TransactionID != req.TransactionID {
			continue
		}
		var xa stun.XORMappedAddress
		if err := xa.GetFrom(msg); err == nil {
			return net.JoinHostPort(xa.IP.String(), fmt.Sprint(xa.Port)), nil
		}
		var ma stun.MappedAddress
		if err := ma.GetFrom(msg); err == nil {
			return net.JoinHostPort(ma.IP.String(), fmt.Sprint(ma.Port)), nil
		}
	}
}

// Probe is ProbeOn without a shared socket (fresh bind per call).
func Probe(deviceID string, addr1, addr2, coneAddr *net.UDPAddr, timeout time.Duration) (*Result, error) {
	return ProbeOn(nil, deviceID, addr1, addr2, coneAddr, timeout)
}

// LocalCandidates lists private and public unicast addresses of all
// usable interfaces, formatted host:port-less ("ip" only; the punch
// socket port is appended by the caller).
func LocalCandidates() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipnet.IP
			if ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() {
				continue
			}
			out = append(out, ip.String())
		}
	}
	return out
}

func hasFamily(network string) bool {
	c, err := net.ListenUDP(network, &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func portOf(hostport string) string {
	_, p, err := net.SplitHostPort(hostport)
	if err != nil {
		return ""
	}
	return p
}

func hostOf(hostport string) string {
	h, _, err := net.SplitHostPort(hostport)
	if err != nil {
		return hostport
	}
	return h
}
