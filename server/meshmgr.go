package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"sync"
	"time"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/server/store"
)

// MeshManager owns the virtual network plan: membership, address
// allocation, subnet routes and access rules. State persists via the
// settings store so both the SQLite and file backends serve it alike.
type MeshManager struct {
	srv *Server
	mu  sync.Mutex
}

// meshState is the persisted shape (settings key "mesh.state").
type meshState struct {
	Enabled   bool                 `json:"enabled"`
	NetworkID string               `json:"network_id"`
	CIDR      string               `json:"cidr"` // default 100.78.0.0/16
	MTU       int                  `json:"mtu"`
	RelayOnly bool                 `json:"relay_only"`
	Assign    map[string]string    `json:"assign"` // deviceID → virtual IP
	Routes    map[string][]string  `json:"routes"` // deviceID → advertised subnets
	ACLs      []config.MeshACLRule `json:"acls"`
}

// defaultMeshCIDR sits inside the RFC 6598 carrier-grade NAT range, which
// is by convention not routed on any real LAN.
const defaultMeshCIDR = "100.78.0.0/16"

func newMeshManager(s *Server) *MeshManager {
	return &MeshManager{srv: s}
}

func (m *MeshManager) load() (*meshState, error) {
	raw, err := m.srv.st.Setting("mesh.state")
	if errors.Is(err, store.ErrNotFound) {
		return &meshState{
			CIDR:      defaultMeshCIDR,
			MTU:       config.DefaultMeshMTU(),
			NetworkID: "net-" + fmt.Sprint(time.Now().Unix()),
			Assign:    map[string]string{},
			Routes:    map[string][]string{},
		}, nil
	}
	if err != nil {
		return nil, err
	}
	var st meshState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return nil, fmt.Errorf("mesh: corrupt state: %w", err)
	}
	if st.Assign == nil {
		st.Assign = map[string]string{}
	}
	if st.Routes == nil {
		st.Routes = map[string][]string{}
	}
	if st.CIDR == "" {
		st.CIDR = defaultMeshCIDR
	}
	return &st, nil
}

func (m *MeshManager) save(st *meshState) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return m.srv.st.SetSetting("mesh.state", string(raw))
}

// MeshView is the console/API projection of the mesh state.
type MeshView struct {
	Enabled   bool                 `json:"enabled"`
	NetworkID string               `json:"network_id"`
	CIDR      string               `json:"cidr"`
	MTU       int                  `json:"mtu"`
	RelayOnly bool                 `json:"relay_only"`
	Members   []MeshMemberView     `json:"members"`
	ACLs      []config.MeshACLRule `json:"acls"`
}

// MeshMemberView is one member device.
type MeshMemberView struct {
	DeviceID   string   `json:"device_id"`
	DeviceName string   `json:"device_name"`
	VirtualIP  string   `json:"virtual_ip"`
	Online     bool     `json:"online"`
	Routes     []string `json:"routes"`
}

// Snapshot returns the current mesh state for display.
func (m *MeshManager) Snapshot() *MeshView {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return nil
	}
	view := &MeshView{
		Enabled:   st.Enabled,
		NetworkID: st.NetworkID,
		CIDR:      st.CIDR,
		MTU:       st.MTU,
		RelayOnly: st.RelayOnly,
		ACLs:      st.ACLs,
	}
	devices, _ := m.srv.st.ListDevices()
	byID := map[string]*store.Device{}
	for _, d := range devices {
		byID[d.ID] = d
	}
	for id, ip := range st.Assign {
		member := MeshMemberView{DeviceID: id, VirtualIP: ip, Online: m.srv.sessions.Online(id)}
		if d := byID[id]; d != nil {
			member.DeviceName = d.Name
		}
		member.Routes = st.Routes[id]
		view.Members = append(view.Members, member)
	}
	sort.Slice(view.Members, func(i, j int) bool { return view.Members[i].VirtualIP < view.Members[j].VirtualIP })
	return view
}

// meshRuntime is the PeerHub-facing probe view.
type meshRuntime struct{ view *MeshView }

func (m *MeshManager) runtime() *meshRuntime {
	return &meshRuntime{view: m.Snapshot()}
}

// pairPolicy reads both memberships and the relay policy from the same
// snapshot, without loading device details or running a console query.
func (m *MeshManager) pairPolicy(a, b string) (allowed, relayOnly bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil || !st.Enabled || a == b {
		return false, false
	}
	return st.Assign[a] != "" && st.Assign[b] != "", st.RelayOnly
}

// HasDevice reports membership.
func (m *MeshManager) HasDevice(deviceID string) bool {
	v := m.Snapshot()
	if v == nil {
		return false
	}
	for _, mem := range v.Members {
		if mem.DeviceID == deviceID {
			return true
		}
	}
	return false
}

// Enabled reports whether the network is on.
func (m *MeshManager) Enabled() bool {
	v := m.Snapshot()
	return v != nil && v.Enabled
}

// SetEnabled turns the network on or off and pushes configs to members.
func (m *MeshManager) SetEnabled(enabled bool) error {
	m.mu.Lock()
	st, err := m.load()
	if err != nil {
		m.mu.Unlock()
		return err
	}
	st.Enabled = enabled
	err = m.save(st)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if !enabled && m.srv.peers != nil {
		m.srv.peers.removeMeshLinks("")
	}
	return m.pushMembers()
}

// SetParams updates cidr/mtu/relay_only (cidr change requires no members).
func (m *MeshManager) SetParams(cidr string, mtu int, relayOnly bool) error {
	m.mu.Lock()
	st, err := m.load()
	if err != nil {
		m.mu.Unlock()
		return err
	}
	if cidr != "" && cidr != st.CIDR {
		if len(st.Assign) > 0 {
			m.mu.Unlock()
			return errors.New("mesh: remove all members before changing the address range")
		}
		if _, _, err := net.ParseCIDR(cidr); err != nil {
			m.mu.Unlock()
			return fmt.Errorf("mesh: invalid cidr: %w", err)
		}
		st.CIDR = cidr
	}
	if mtu != 0 {
		if mtu < 576 || mtu > 9000 {
			m.mu.Unlock()
			return errors.New("mesh: mtu out of range")
		}
		st.MTU = mtu
	}
	st.RelayOnly = relayOnly
	err = m.save(st)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return m.pushMembers()
}

// SetACLs replaces the access-control list.
func (m *MeshManager) SetACLs(acls []config.MeshACLRule) error {
	for i, r := range acls {
		if r.Action != "allow" && r.Action != "deny" {
			return fmt.Errorf("mesh: acl %d: action must be allow or deny", i)
		}
		if r.DestCIDR != "" {
			if _, _, err := net.ParseCIDR(r.DestCIDR); err != nil {
				return fmt.Errorf("mesh: acl %d: invalid cidr: %w", i, err)
			}
		}
	}
	m.mu.Lock()
	st, err := m.load()
	if err != nil {
		m.mu.Unlock()
		return err
	}
	st.ACLs = acls
	err = m.save(st)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return m.pushMembers()
}

// Join adds a device to the network with a fresh virtual IP.
//
// The config push runs AFTER releasing m.mu: PushConfig ends in Render,
// which takes the same mutex — pushing while holding it deadlocks every
// mesh API call (found on the real deployment via a goroutine dump).
func (m *MeshManager) Join(deviceID string) (string, error) {
	if _, err := m.srv.st.GetDevice(deviceID); err != nil {
		return "", errors.New("mesh: unknown device")
	}
	m.mu.Lock()
	st, err := m.load()
	if err != nil {
		m.mu.Unlock()
		return "", err
	}
	if ip, ok := st.Assign[deviceID]; ok {
		m.mu.Unlock()
		return ip, nil
	}
	ip, err := allocateIP(st)
	if err != nil {
		m.mu.Unlock()
		return "", err
	}
	st.Assign[deviceID] = ip
	err = m.save(st)
	m.mu.Unlock()
	if err != nil {
		return "", err
	}
	if err := m.pushMembers(); err != nil {
		return ip, err
	}
	return ip, nil
}

// Leave removes a device and frees its address. Like Join, the push
// runs after the lock is released.
func (m *MeshManager) Leave(deviceID string) error {
	m.mu.Lock()
	st, err := m.load()
	if err != nil {
		m.mu.Unlock()
		return err
	}
	if _, member := st.Assign[deviceID]; !member {
		m.mu.Unlock()
		return nil
	}
	delete(st.Assign, deviceID)
	delete(st.Routes, deviceID)
	err = m.save(st)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if m.srv.peers != nil {
		m.srv.peers.removeMeshLinks(deviceID)
	}
	// The former member must also receive a document without a mesh.
	_, leaveErr := m.srv.PushConfig(deviceID)
	return errors.Join(leaveErr, m.pushMembers())
}

// SetRoutes updates the subnets a member advertises (gateway mode).
// Overlapping claims by different devices are rejected so two LANs can
// never silently fight for the same address space.
func (m *MeshManager) SetRoutes(deviceID string, subnets []string) error {
	parsed := make([]*net.IPNet, 0, len(subnets))
	for _, s := range subnets {
		_, n, err := net.ParseCIDR(s)
		if err != nil {
			return fmt.Errorf("mesh: invalid subnet %q: %w", s, err)
		}
		for _, claimed := range parsed {
			if netEqualOrOverlap(n, claimed) {
				return errors.New("mesh: overlapping subnets in one advertisement")
			}
		}
		parsed = append(parsed, n)
	}
	m.mu.Lock()
	st, err := m.load()
	if err != nil {
		m.mu.Unlock()
		return err
	}
	if _, member := st.Assign[deviceID]; !member {
		m.mu.Unlock()
		return errors.New("mesh: only members can advertise routes")
	}
	// The virtual network itself is never routable as a LAN prefix.
	if _, virtual, cerr := net.ParseCIDR(st.CIDR); cerr == nil && virtual != nil {
		for _, p := range parsed {
			if netEqualOrOverlap(p, virtual) {
				m.mu.Unlock()
				return errors.New("mesh: subnet overlaps the virtual network range")
			}
		}
	}
	for other, routes := range st.Routes {
		if other == deviceID {
			continue
		}
		for _, s := range routes {
			_, n, err := net.ParseCIDR(s)
			if err != nil {
				continue
			}
			for _, p := range parsed {
				if netEqualOrOverlap(p, n) {
					m.mu.Unlock()
					return fmt.Errorf("mesh: subnet overlaps %s already advertised by %s", s, other)
				}
			}
		}
	}
	st.Routes[deviceID] = subnets
	err = m.save(st)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return m.pushMembers()
}

// Render produces the MeshSpec section of a device configuration.
func (m *MeshManager) Render(deviceID string) *config.MeshSpec {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil || !st.Enabled {
		return nil
	}
	myIP, ok := st.Assign[deviceID]
	if !ok {
		return nil
	}
	spec := &config.MeshSpec{
		Enabled:   true,
		NetworkID: st.NetworkID,
		VirtualIP: myIP,
		CIDR:      st.CIDR,
		MTU:       st.MTU,
		ACLs:      st.ACLs,
		RelayOnly: st.RelayOnly,
	}
	for id, ip := range st.Assign {
		if id == deviceID {
			continue
		}
		peer := config.MeshPeer{DeviceID: id, VirtualIP: ip, Routes: []config.MeshRoute{}}
		if d, err := m.srv.st.GetDevice(id); err == nil {
			peer.Name = d.Name
			peer.PubKey = d.PubKey
		}
		for _, s := range st.Routes[id] {
			peer.Routes = append(peer.Routes, config.MeshRoute{CIDR: s})
		}
		spec.Peers = append(spec.Peers, peer)
	}
	return spec
}

// pushMembers re-renders and pushes configs for all member devices.
//
// The member list is snapshotted under the lock, but the pushes run
// WITHOUT it: PushConfig ends in Render, which takes m.mu — pushing
// under the lock deadlocks every mesh API call.
func (m *MeshManager) pushMembers() error {
	m.mu.Lock()
	st, err := m.load()
	if err != nil {
		m.mu.Unlock()
		return err
	}
	ids := make([]string, 0, len(st.Assign))
	for id := range st.Assign {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	var firstErr error
	for _, id := range ids {
		if _, err := m.srv.PushConfig(id); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// allocateIP picks the next free /32 inside the configured range. The
// first addresses are skipped (.0 network, .1 server convention).
func allocateIP(st *meshState) (string, error) {
	_, ipnet, err := net.ParseCIDR(st.CIDR)
	if err != nil {
		return "", err
	}
	used := map[string]bool{}
	for _, ip := range st.Assign {
		used[ip] = true
	}
	ip := ipnet.IP.To4()
	if ip == nil {
		ip16 := ipnet.IP.To16()
		// IPv6 meshes allocate upward from the network base too.
		ip = nil
		_ = ip16
	}
	if ip == nil {
		return "", errors.New("mesh: ipv6 allocation not supported yet")
	}
	base := uint32(ip[0])<<24 | uint32(ip[1])<<16 | uint32(ip[2])<<8 | uint32(ip[3])
	ones, _ := ipnet.Mask.Size()
	size := uint32(1) << (32 - ones)
	// Start at .2; cap the scan at 64k hosts to stay responsive.
	for off := uint32(2); off < size && off < 65536; off++ {
		cand := base + off
		s := fmt.Sprintf("%d.%d.%d.%d", byte(cand>>24), byte(cand>>16), byte(cand>>8), byte(cand))
		if !used[s] {
			return s, nil
		}
	}
	return "", errors.New("mesh: address range exhausted")
}

// netEqualOrOverlap reports whether two CIDRs intersect.
func netEqualOrOverlap(a, b *net.IPNet) bool {
	return a.Contains(b.IP) || b.Contains(a.IP)
}

// compat helper referenced by peerhub
func (m *MeshManager) MeshEnabled() bool { return m.Enabled() }
