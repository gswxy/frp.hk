package server

import (
	"sync"
	"sync/atomic"

	"github.com/gswxy/frp.hk/internal/protocol"
)

// AppStat holds live counters for one application. Updates are atomic so
// the forwarding path never takes a lock; snapshots read them concurrently.
type AppStat struct {
	ConnsActive atomic.Int64
	ConnsTotal  atomic.Int64
	BytesIn     atomic.Int64
	BytesOut    atomic.Int64
	// State is one of the protocol app states plus client-side health.
	State   atomic.Value // string
	LocalOK atomic.Bool
	LastErr atomic.Value // string
}

// ConnOpened records a new connection.
func (a *AppStat) ConnOpened() {
	a.ConnsActive.Add(1)
	a.ConnsTotal.Add(1)
}

// ConnClosed records a finished connection.
func (a *AppStat) ConnClosed() { a.ConnsActive.Add(-1) }

func (a *AppStat) setState(s string) { a.State.Store(s) }
func (a *AppStat) setErr(s string)   { a.LastErr.Store(s) }

// AppStatView is a plain-data snapshot for the API.
type AppStatView struct {
	ConnsActive int64  `json:"conns_active"`
	ConnsTotal  int64  `json:"conns_total"`
	BytesIn     int64  `json:"bytes_in"`
	BytesOut    int64  `json:"bytes_out"`
	State       string `json:"state"`
	LocalOK     bool   `json:"local_ok"`
	LastError   string `json:"last_error,omitempty"`
}

// Stats aggregates per-application counters and per-device reported status.
type Stats struct {
	mu     sync.Mutex
	apps   map[string]*AppStat
	device map[string]map[string]string    // deviceID → appID → raw state json
	web    map[string]*WebStatAcc          // appID → browser direct stats
	paths  map[string]*PathInfo            // deviceID → connectivity info
	peers  map[string][]protocol.PeerState // deviceID → direct-link states
}

// NewStats creates an empty stats collection.
func NewStats() *Stats {
	return &Stats{
		apps:   make(map[string]*AppStat),
		device: make(map[string]map[string]string),
		web:    make(map[string]*WebStatAcc),
		paths:  make(map[string]*PathInfo),
		peers:  make(map[string][]protocol.PeerState),
	}
}

// WebStatAcc aggregates browser direct-connection counters for one app.
// Devices send cumulative counters; the aggregate keeps the max seen plus
// tracks currently active channels from the latest report.
type WebStatAcc struct {
	Sessions     atomic.Int64
	Failed       atomic.Int64
	BytesDirect  atomic.Int64
	ActiveNow    atomic.Int64
	RTTms        atomic.Int64
	LastFallback atomic.Value // string
}

// WebStat returns (creating on demand) the aggregate for an app.
func (s *Stats) WebStat(appID string) *WebStatAcc {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.web[appID]
	if w == nil {
		w = &WebStatAcc{}
		s.web[appID] = w
	}
	return w
}

// Merge folds one device report into the aggregate.
func (w *WebStatAcc) Merge(rep *protocol.WebStat) {
	if rep.Sessions > w.Sessions.Load() {
		w.Sessions.Store(rep.Sessions)
	}
	if rep.Failed > w.Failed.Load() {
		w.Failed.Store(rep.Failed)
	}
	if rep.BytesDirect > w.BytesDirect.Load() {
		w.BytesDirect.Store(rep.BytesDirect)
	}
	w.ActiveNow.Store(int64(rep.Active))
	if rep.RTTms > 0 {
		w.RTTms.Store(int64(rep.RTTms))
	}
	if rep.LastFallback != "" {
		w.LastFallback.Store(rep.LastFallback)
	}
}

// Snapshot copies the aggregate for the API.
func (w *WebStatAcc) Snapshot() *protocol.WebStat {
	rep := &protocol.WebStat{
		Sessions:    w.Sessions.Load(),
		Failed:      w.Failed.Load(),
		BytesDirect: w.BytesDirect.Load(),
		Active:      int(w.ActiveNow.Load()),
		RTTms:       int(w.RTTms.Load()),
	}
	if f, ok := w.LastFallback.Load().(string); ok {
		rep.LastFallback = f
	}
	return rep
}

// DropWebStat removes counters for a deleted app.
func (s *Stats) DropWebStat(appID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.web, appID)
}

// PathInfo is a device's connectivity snapshot for the console.
type PathInfo struct {
	NATClass string `json:"nat_class"`
	HasV6    bool   `json:"has_v6"`
	PublicV4 string `json:"public_v4,omitempty"`
	PublicV6 string `json:"public_v6,omitempty"`
}

// UpdatePathInfo records the latest device connectivity info.
func (s *Stats) UpdatePathInfo(deviceID string, natClass string, hasV6 bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paths[deviceID] = &PathInfo{NATClass: natClass, HasV6: hasV6}
}

// UpdatePathFull records the full report (probe path).
func (s *Stats) UpdatePathFull(deviceID string, rep *protocol.PathReport) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paths[deviceID] = &PathInfo{
		NATClass: rep.NATClass, HasV6: rep.HasV6,
		PublicV4: rep.PublicV4, PublicV6: rep.PublicV6,
	}
}

// UpdatePeerStates records the latest direct-link states of a device.
func (s *Stats) UpdatePeerStates(deviceID string, peers []protocol.PeerState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.peers[deviceID] = peers
}

// PathSnapshot returns the connectivity info map.
func (s *Stats) PathSnapshot() map[string]*PathInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]*PathInfo, len(s.paths))
	for k, v := range s.paths {
		cp := *v
		out[k] = &cp
	}
	return out
}

// PeerSnapshot returns direct-link states keyed by device.
func (s *Stats) PeerSnapshot() map[string][]protocol.PeerState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string][]protocol.PeerState, len(s.peers))
	for k, v := range s.peers {
		out[k] = append([]protocol.PeerState(nil), v...)
	}
	return out
}

// App returns the stat record for an application, creating it on demand.
func (s *Stats) App(appID string) *AppStat {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.apps[appID]
	if a == nil {
		a = &AppStat{}
		s.apps[appID] = a
	}
	return a
}

// DropApp removes counters for a deleted application.
func (s *Stats) DropApp(appID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.apps, appID)
}

// UpdateDeviceStatus records the latest status report from a device so the
// console can distinguish real service health from mere connectivity.
func (s *Stats) UpdateDeviceStatus(deviceID string, apps []protocol.AppStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, as := range apps {
		// Create on demand (private-access apps have no route record);
		// s.mu is already held, so use the map directly, not s.App().
		a := s.apps[as.ID]
		if a == nil {
			a = &AppStat{}
			s.apps[as.ID] = a
		}
		a.setState(as.State)
		a.LocalOK.Store(as.LocalOK)
		if as.Code != "" || as.Message != "" {
			a.setErr(as.Code + ": " + as.Message)
		} else {
			a.setErr("")
		}
	}
}

// Snapshot returns current counters for an application.
func (s *Stats) Snapshot(appID string) AppStatView {
	s.mu.Lock()
	a := s.apps[appID]
	s.mu.Unlock()
	if a == nil {
		return AppStatView{State: "unknown"}
	}
	v := AppStatView{
		ConnsActive: a.ConnsActive.Load(),
		ConnsTotal:  a.ConnsTotal.Load(),
		BytesIn:     a.BytesIn.Load(),
		BytesOut:    a.BytesOut.Load(),
		LocalOK:     a.LocalOK.Load(),
	}
	if st, ok := a.State.Load().(string); ok {
		v.State = st
	}
	if e, ok := a.LastErr.Load().(string); ok {
		v.LastError = e
	}
	return v
}
