package client

import (
	"log/slog"
	"testing"

	"github.com/gswxy/frp.hk/internal/config"
	"github.com/gswxy/frp.hk/internal/mesh"
)

type unusedDevice struct{ mesh.PacketDevice }

func TestPacketClientDoesNotPublishOrListen(t *testing.T) {
	c, err := NewPacketClient(ClientConfig{P2P: true, Transport: "quic", StateDir: t.TempDir()}, slog.New(slog.DiscardHandler), unusedDevice{})
	if err != nil {
		t.Fatal(err)
	}
	doc := &config.Document{
		Apps:     []config.AppSpec{{ID: "app-test", Name: "Gateway", Local: "127.0.0.1:8080", Kind: config.KindTCP}},
		Visitors: []config.VisitorSpec{{ID: "entry-test", BindAddr: "127.0.0.1", LocalPort: 28080, TargetDeviceID: "peer-test", TargetAppID: "other-test"}},
	}
	body, err := config.MarshalDocument(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.applyDocument(t.Context(), 1, body); err != nil {
		t.Fatal(err)
	}
	defer c.teardownAll()
	if c.cfg.P2P || c.cfg.Transport != "tcp" || len(c.active) != 0 || len(c.visitors) != 0 {
		t.Fatal("packet-only connection enabled a device service")
	}
}
