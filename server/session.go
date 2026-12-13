package server

import (
	"sync"
	"sync/atomic"

	"github.com/gswxy/frp.hk/internal/transport"
)

// deviceSession is one live, authenticated device connection.
type deviceSession struct {
	sess     *transport.Session
	deviceID string

	applied atomic.Int64
	rttMs   atomic.Int64
}

func newDeviceSession(sess *transport.Session, deviceID string, appliedVersion int64) *deviceSession {
	ds := &deviceSession{sess: sess, deviceID: deviceID}
	ds.applied.Store(appliedVersion)
	return ds
}

func (ds *deviceSession) SetAppliedVersion(v int64) { ds.applied.Store(v) }
func (ds *deviceSession) AppliedVersion() int64     { return ds.applied.Load() }
func (ds *deviceSession) SetRTT(ms int64)           { ds.rttMs.Store(ms) }
func (ds *deviceSession) RTTms() int64              { return ds.rttMs.Load() }

// SessionRegistry tracks live device sessions.
type SessionRegistry struct {
	mu       sync.RWMutex
	sessions map[string]*deviceSession
}

// NewSessionRegistry creates an empty registry.
func NewSessionRegistry() *SessionRegistry {
	return &SessionRegistry{sessions: make(map[string]*deviceSession)}
}

// Replace registers ds as the live session for its device and returns the
// previous one, if any.
func (r *SessionRegistry) Replace(ds *deviceSession) *deviceSession {
	r.mu.Lock()
	defer r.mu.Unlock()
	prev := r.sessions[ds.deviceID]
	r.sessions[ds.deviceID] = ds
	return prev
}

// Get returns the live session for a device, or nil.
func (r *SessionRegistry) Get(deviceID string) *deviceSession {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.sessions[deviceID]
}

// Remove deletes a session only if it is still the registered one (guards
// against a stale reconnect removing its successor).
func (r *SessionRegistry) Remove(deviceID string, ds *deviceSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessions[deviceID] == ds {
		delete(r.sessions, deviceID)
	}
}

// Snapshot returns a copy of all live sessions.
func (r *SessionRegistry) Snapshot() []*deviceSession {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*deviceSession, 0, len(r.sessions))
	for _, ds := range r.sessions {
		out = append(out, ds)
	}
	return out
}

// Online reports whether a device currently has a live session.
func (r *SessionRegistry) Online(deviceID string) bool { return r.Get(deviceID) != nil }
