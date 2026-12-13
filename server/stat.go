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
	device map[string]map[string]string // deviceID → appID → raw state json
}

// NewStats creates an empty stats collection.
func NewStats() *Stats {
	return &Stats{apps: make(map[string]*AppStat), device: make(map[string]map[string]string)}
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
