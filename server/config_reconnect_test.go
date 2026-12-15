package server

import (
	"bytes"
	"crypto/tls"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gswxy/frp.hk/internal/auth"
	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/transport"
	"github.com/gswxy/frp.hk/server/store"
)

func TestRejectedAppEditPreservesPortsAndState(t *testing.T) {
	s, _ := newTestMeshMgr(t)
	s.pub = NewPublicManager(s)
	defer s.pub.Close()
	if err := s.st.CreateDevice(&store.Device{ID: "dev", Name: "test", PubKey: make([]byte, 32)}); err != nil {
		t.Fatal(err)
	}
	app := &store.App{ID: "tcp", Name: "site", DeviceID: "dev", Kind: config.KindTCP,
		LocalAddr: "127.0.0.1:8080", RemotePort: 15000, Enabled: true}
	if _, err := s.pub.AllocatePort(app.Kind, app.RemotePort); err != nil {
		t.Fatal(err)
	}
	if err := s.st.CreateApp(app); err != nil {
		t.Fatal(err)
	}
	post := func(handler apiHandler, body string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/apps/tcp", strings.NewReader(body))
		req.SetPathValue("id", app.ID)
		w := httptest.NewRecorder()
		handler(w, req)
		if w.Code != want {
			t.Fatalf("got HTTP %d, want %d", w.Code, want)
		}
	}
	post(s.handleAppUpdate, `{"remote_port":15001,"local_addr":"no-port"}`, 400)
	post(s.handleAppUpdate, `{"remote_port":15001,"max_mbps":-1}`, 400)
	post(s.handleAppUpdate, `{"remote_port":-1}`, 400)
	post(s.handleAppUpdate, `{"name":""}`, 400)
	saved, err := s.st.GetApp(app.ID)
	if err != nil || saved.Name != "site" || saved.RemotePort != 15000 || saved.LocalAddr != "127.0.0.1:8080" || saved.MaxMbps != 0 {
		t.Fatalf("rejected update changed app: %+v, %v", saved, err)
	}
	if !s.pub.reservedPorts[15000] || s.pub.reservedPorts[15001] {
		t.Fatal("rejected edit changed public port reservations")
	}

	// An invalid legacy row can be disabled, but not re-enabled until fixed.
	bad := *saved
	bad.LocalAddr = "no-port"
	if err := s.st.UpdateApp(&bad); err != nil {
		t.Fatal(err)
	}
	post(s.handleAppEnable(false), "", 200)
	post(s.handleAppEnable(true), "", 400)
	if saved, err = s.st.GetApp(app.ID); err != nil || saved.Enabled {
		t.Fatal("rejected enable reactivated the invalid app")
	}
	post(s.handleAppUpdate, `{"local_addr":"127.0.0.1:8081"}`, 200)
	post(s.handleAppEnable(true), "", 200)
}

// A legacy edit advanced the device version but failed to save its snapshot.
// Rebuilding it during authentication used to close the entire control link.
func TestReconnectWithInvalidStoredApp(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	s, _ := newTestMeshMgr(t)
	s.pub = NewPublicManager(s)
	defer s.pub.Close()
	s.peers = NewPeerHub(s)
	s.cfg.Server.DataDir = t.TempDir()
	must(s.ensureServerCertificate())
	id, err := auth.Generate()
	must(err)
	must(s.st.CreateDevice(&store.Device{ID: id.DeviceID, Name: "test", PubKey: id.Pub, ConfigVersion: 2}))
	good := &store.App{ID: "good", DeviceID: id.DeviceID, Name: "good", Kind: config.KindHTTP,
		Enabled: true, LocalAddr: "127.0.0.1:8080", Domains: []string{"good.example.com"}}
	bad := &store.App{ID: "bad", DeviceID: id.DeviceID, Name: "bad", Kind: config.KindHTTP,
		Enabled: true, LocalAddr: "127.0.0.1:8081", Domains: []string{"bad.example.com", "localhost", "good.example.com"}, P2PEnabled: true}
	must(s.st.CreateApp(bad))
	must(s.st.CreateApp(good))

	cfg, err := transport.ClientTLSConfig(s.Fingerprint())
	must(err)
	client, server := net.Pipe()
	must(client.SetDeadline(time.Now().Add(5 * time.Second)))
	done := make(chan error, 1)
	go func() { done <- s.handleDeviceConn(server) }()
	defer func() {
		_ = client.Close()
		_ = server.Close()
		select {
		case err := <-done:
			if t.Failed() {
				t.Log("server exited:", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("session did not shut down")
		}
	}()
	sess, err := transport.DialSession(tls.Client(client, cfg))
	must(err)
	defer sess.Close()
	recv := func(kind protocol.MsgType, msg any) {
		t.Helper()
		f, err := sess.Recv()
		if err != nil {
			t.Fatalf("receive %s: %v", kind, err)
		}
		if f.Type != kind {
			t.Fatalf("got %s, want %s", f.Type, kind)
		}
		if msg != nil {
			must(protocol.Unmarshal(f.Body, msg))
		}
	}
	checkConfig := func(payload []byte, version int64) {
		t.Helper()
		doc, err := config.UnmarshalDocument(payload)
		must(err)
		must(doc.Validate())
		if doc.Version != version || len(doc.Apps) != 1 || doc.Apps[0].ID != good.ID || doc.Apps[0].P2PEnabled {
			t.Fatalf("expected only the healthy app without smart direct in version %d", version)
		}
		if len(doc.AppErrors) != 1 || doc.AppErrors[0].ID != bad.ID ||
			doc.AppErrors[0].Code != protocol.CodeConfigInvalid || doc.AppErrors[0].Message == "" {
			t.Fatalf("expected a validation error for the broken app, got %+v", doc.AppErrors)
		}
	}

	must(sess.Send(protocol.TypeAuthRequest, protocol.AuthRequest{DeviceID: id.DeviceID, ConfigVersion: 1}))
	var challenge protocol.AuthChallenge
	recv(protocol.TypeAuthChallenge, &challenge)
	sig := auth.SignProof(id.Priv, id.DeviceID, challenge.Nonce)
	must(sess.Send(protocol.TypeAuthProof, protocol.AuthProof{Signature: sig}))
	var reply protocol.AuthReply
	recv(protocol.TypeAuthReply, &reply)
	if !reply.OK || reply.ConfigVersion != 2 {
		t.Fatalf("auth failed or wrong config version: code=%q version=%d", reply.Code, reply.ConfigVersion)
	}
	checkConfig(reply.Config, 2)

	// The pong also guarantees that OnDeviceOnline has finished before the push.
	must(sess.Send(protocol.TypeHeartbeatPing, nil))
	recv(protocol.TypeHeartbeatPong, nil)
	healthy := s.pub.lookupHTTPRoute("good.example.com")
	if healthy == nil || healthy.app.ID != good.ID || s.pub.lookupHTTPRoute("bad.example.com") != nil {
		t.Error("only the healthy app should be routable")
	}
	if status := s.appView(bad).Status; status.State != protocol.StateError || status.LastError == "" {
		t.Errorf("missing configuration error on broken app: %+v", status)
	}
	version, err := s.PushConfig(id.DeviceID)
	must(err)
	var push protocol.ConfigSync
	recv(protocol.TypeConfigSync, &push)
	checkConfig(push.Config, 3)
	snapshot, saved, err := s.st.LatestConfigSnapshot(id.DeviceID)
	if err != nil || saved != 3 || version != saved || push.Version != saved || !bytes.Equal(snapshot, push.Config) {
		t.Fatalf("snapshot mismatch: saved=%d version=%d pushed=%d err=%v", saved, version, push.Version, err)
	}

	// The same session should receive the repaired app without a reconnect.
	req := httptest.NewRequest("POST", "/api/apps/bad", strings.NewReader(`{"domains":["fixed.example.com"]}`))
	req.SetPathValue("id", bad.ID)
	w := httptest.NewRecorder()
	s.handleAppUpdate(w, req)
	if w.Code != 200 {
		t.Fatalf("repair failed: %d", w.Code)
	}
	recv(protocol.TypeConfigSync, &push)
	doc, err := config.UnmarshalDocument(push.Config)
	must(err)
	if doc.Version != 4 || len(doc.Apps) != 2 || len(doc.AppErrors) != 0 || !doc.Apps[0].P2PEnabled && !doc.Apps[1].P2PEnabled {
		t.Fatal("new config did not restore the repaired app and its smart-direct setting")
	}
	fixed := s.pub.lookupHTTPRoute("fixed.example.com")
	if fixed == nil || s.appStatus(fixed.app).LastError != "" {
		t.Error("repair did not restore the route and clear its error")
	}
}
