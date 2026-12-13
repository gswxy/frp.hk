package server

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/gswxy/frp.hk/server/store"
)

// newTestMeshMgr builds a minimal server with a mesh manager on a
// throwaway store.
func newTestMeshMgr(t *testing.T) (*Server, *MeshManager) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "frphk.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := &Server{
		cfg: DefaultConfig(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		st:  st,
	}
	s.stat = NewStats()
	s.sessions = NewSessionRegistry()
	s.paths = NewPathBook()
	s.webaccel = NewWebAccel(s)
	s.meshMgr = newMeshManager(s)
	return s, s.meshMgr
}

// TestMeshJoinNoDeadlock is a regression guard: Join (and every mesh
// mutation) pushes configs to members, and PushConfig ends in Render,
// which takes the manager mutex. Pushing while holding that mutex
// deadlocked the whole mesh API on the real deployment — with a member
// present the Join call below never returns.
func TestMeshJoinNoDeadlock(t *testing.T) {
	s, m := newTestMeshMgr(t)
	mk := func(id string) *store.Device {
		return &store.Device{ID: id, Name: id, PubKey: make([]byte, 32), Platform: "linux", Arch: "amd64"}
	}
	if err := s.st.CreateDevice(mk("dev-a")); err != nil {
		t.Fatal(err)
	}
	if err := s.st.CreateDevice(mk("dev-b")); err != nil {
		t.Fatal(err)
	}
	if err := m.SetEnabled(true); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}

	type joinRes struct {
		ip  string
		err error
	}
	done := make(chan joinRes, 1)
	go func() {
		ip, err := m.Join("dev-a")
		done <- joinRes{ip, err}
	}()
	select {
	case r := <-done:
		if r.err != nil || r.ip == "" {
			t.Fatalf("Join returned %q, %v", r.ip, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Join deadlocked (push under the manager mutex)")
	}

	// Leave/SetRoutes/SetACLs follow the same push path.
	if _, err := m.Join("dev-b"); err != nil {
		t.Fatalf("Join second: %v", err)
	}
	if err := m.SetRoutes("dev-b", []string{"192.168.50.0/24"}); err != nil {
		t.Fatalf("SetRoutes: %v", err)
	}
	if err := m.Leave("dev-b"); err != nil {
		t.Fatalf("Leave: %v", err)
	}
	_ = m.Snapshot()
}
