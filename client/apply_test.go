package client

import (
	"io"
	"log/slog"
	"testing"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/protocol"
	"github.com/gswxy/frp.hk/internal/transport"
)

type configAckRecorder struct {
	transport.Link
	ack protocol.ConfigAck
}

func (l *configAckRecorder) Send(kind protocol.MsgType, payload any) error {
	if kind == protocol.TypeConfigAck {
		l.ack = *payload.(*protocol.ConfigAck)
	}
	return nil
}

func TestPartialConfigRemovesOnlyRejectedApp(t *testing.T) {
	c, err := New(ClientConfig{StateDir: t.TempDir()}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.teardownAll()
	rec := &configAckRecorder{}
	var link transport.Link = rec
	c.link.Store(&link)
	apply := func(d config.Document) {
		t.Helper()
		payload, err := config.MarshalDocument(&d)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.applyDocument(t.Context(), d.Version, payload); err != nil {
			t.Fatal(err)
		}
	}
	a := config.AppSpec{ID: "a", Name: "a", Kind: config.KindHTTP, Local: "127.0.0.1:8080", Domains: []string{"a.example.com"}}
	b := config.AppSpec{ID: "b", Name: "b", Kind: config.KindTCP, Local: "127.0.0.1:8081", RemotePort: 15000}
	apply(config.Document{Version: 1, Apps: []config.AppSpec{a, b}})
	healthy := c.active[b.ID]
	rejected := protocol.AppError{ID: a.ID, Code: protocol.CodeConfigInvalid, Message: "invalid domain"}
	apply(config.Document{Version: 2, Apps: []config.AppSpec{b}, AppErrors: []protocol.AppError{rejected}})
	if healthy == nil || c.active[b.ID] != healthy || c.active[a.ID] != nil {
		t.Fatal("expected the healthy app to stay running and the stale route to stop")
	}
	if !rec.ack.OK || rec.ack.Version != 2 || len(rec.ack.Errors) != 1 || rec.ack.Errors[0] != rejected {
		t.Fatalf("wrong partial config acknowledgement: %+v", rec.ack)
	}
	apply(config.Document{Version: 3, Apps: []config.AppSpec{a, b}})
	if c.active[a.ID] == nil || c.active[b.ID] != healthy || !rec.ack.OK || len(rec.ack.Errors) != 0 {
		t.Fatal("repair did not restore the rejected app and clear its error")
	}
}
