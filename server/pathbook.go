package server

import (
	"sync"

	"github.com/gswxy/frp.hk/internal/protocol"
)

// PathBook remembers each device's latest connectivity report: observed
// public endpoints, NAT class and LAN candidates. The peer hub consults
// it when coordinating direct links; the console reads it for display.
type PathBook struct {
	mu     sync.RWMutex
	report map[string]*protocol.PathReport
}

// NewPathBook creates an empty book.
func NewPathBook() *PathBook { return &PathBook{report: map[string]*protocol.PathReport{}} }

// Update stores the latest report for a device.
func (p *PathBook) Update(deviceID string, rep *protocol.PathReport) {
	if rep == nil {
		return
	}
	cp := *rep
	p.mu.Lock()
	p.report[deviceID] = &cp
	p.mu.Unlock()
}

// Get returns a copy of the latest report for a device.
func (p *PathBook) Get(deviceID string) *protocol.PathReport {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if r, ok := p.report[deviceID]; ok {
		cp := *r
		return &cp
	}
	return nil
}

// Snapshot returns copies of all reports keyed by device id.
func (p *PathBook) Snapshot() map[string]*protocol.PathReport {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make(map[string]*protocol.PathReport, len(p.report))
	for id, r := range p.report {
		cp := *r
		out[id] = &cp
	}
	return out
}

// Forget drops a device's report (device went offline).
func (p *PathBook) Forget(deviceID string) {
	p.mu.Lock()
	delete(p.report, deviceID)
	p.mu.Unlock()
}
