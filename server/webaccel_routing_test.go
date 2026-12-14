package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gswxy/frp.hk/server/store"
)

func TestBrowserSessionHostRouting(t *testing.T) {
	s, _ := newTestMeshMgr(t)
	s.pub, s.udp = NewPublicManager(s), NewUDPPlane(s)
	s.udp.pubIP = []string{"10.0.0.5"}
	s.cfg.Server.PublicIP, s.cfg.Server.PunchPort = "192.0.2.42", 3478
	app := testApp(true, false)
	app.Domains = []string{"site.example.test"}
	if err := s.st.CreateDevice(&store.Device{ID: app.DeviceID, Name: "web", PubKey: make([]byte, 32)}); err != nil {
		t.Fatal(err)
	}
	if err := s.st.CreateApp(app); err != nil {
		t.Fatal(err)
	}

	handler := s.pub.httpHandler(false)
	post := func(host string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://"+host+sessionAPI, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("session for %s: got %d, want %d", host, rec.Code, want)
		}
		return rec
	}
	rec := post("Site.Example.Test:8080", http.StatusOK)
	var session struct{ SID, Token, Stun string }
	if err := json.NewDecoder(rec.Body).Decode(&session); err != nil {
		t.Fatal(err)
	}
	if !s.webaccel.VerifyToken(session.Token, session.SID, app.ID) {
		t.Fatal("session token does not match the routed app")
	}
	if session.Stun != "stun:192.0.2.42:3478" {
		t.Fatalf("unexpected browser STUN address %q", session.Stun)
	}
	post("other.example.test", http.StatusNotFound)
	app.P2PEnabled = false
	if err := s.st.UpdateApp(app); err != nil {
		t.Fatal(err)
	}
	post("site.example.test", http.StatusNotFound)
}

func TestBrowserStunURL(t *testing.T) {
	s, _ := newTestMeshMgr(t)
	s.udp = NewUDPPlane(s)
	s.udp.pubIP = []string{"10.0.0.5"}
	for _, tc := range []struct {
		ip   string
		port int
		want string
	}{
		{"192.0.2.42", 3478, "stun:192.0.2.42:3478"},
		{"2001:db8::42", 3479, "stun:[2001:db8::42]:3479"},
		{"192.0.2.42", 0, ""},
		{"", 0, ""},
	} {
		s.cfg.Server.PublicIP, s.cfg.Server.PunchPort = tc.ip, tc.port
		if got := s.webaccel.StunURL(); got != tc.want {
			t.Errorf("public_ip=%q punch_port=%d: got %q, want %q", tc.ip, tc.port, got, tc.want)
		}
	}
}
