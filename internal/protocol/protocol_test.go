package protocol

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestFrameRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	body := []byte(`{"hello":"world"}`)
	if err := WriteFrame(&buf, TypeConfigSync, 0, body); err != nil {
		t.Fatal(err)
	}
	f, err := ReadFrame(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if f.Type != TypeConfigSync || !bytes.Equal(f.Body, body) {
		t.Fatalf("roundtrip mismatch: %+v", f)
	}
}

func TestFrameEmptyBody(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteFrame(&buf, TypeHeartbeatPing, 0, nil); err != nil {
		t.Fatal(err)
	}
	f, err := ReadFrame(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if f.Type != TypeHeartbeatPing || len(f.Body) != 0 {
		t.Fatalf("empty frame mismatch: %+v", f)
	}
}

func TestFrameTooLarge(t *testing.T) {
	err := WriteFrame(io.Discard, TypeError, 0, make([]byte, MaxPayload+1))
	if err == nil {
		t.Fatal("oversized frame must be rejected on write")
	}
}

func TestFrameCorrupt(t *testing.T) {
	var buf bytes.Buffer
	_ = WriteFrame(&buf, TypeHeartbeatPing, 0, nil)
	raw := buf.Bytes()
	raw[1] = 0x7f // nonsense type is fine, but wrong version is not
	raw[0] = 99
	if _, err := ReadFrame(bytes.NewReader(raw)); err == nil || errors.Is(err, ErrShortFrame) {
		t.Fatalf("bad version must error, got %v", err)
	}
}

func TestTruncatedBody(t *testing.T) {
	var buf bytes.Buffer
	_ = WriteFrame(&buf, TypeAuthRequest, 0, []byte(`{"device_id":"x"}`))
	raw := buf.Bytes()
	if _, err := ReadFrame(bytes.NewReader(raw[:len(raw)-3])); !errors.Is(err, ErrShortFrame) {
		t.Fatalf("truncated body must yield ErrShortFrame, got %v", err)
	}
}

func TestUDPFrameRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	f := &UDPFrame{Key: "127.0.0.1:5555", Data: []byte("datagram!")}
	if err := WriteUDPFrame(&buf, f); err != nil {
		t.Fatal(err)
	}
	got, err := ReadUDPFrame(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if got.Key != f.Key || !bytes.Equal(got.Data, f.Data) {
		t.Fatalf("udp roundtrip mismatch: %+v", got)
	}
}

func TestUDPFrameLarge(t *testing.T) {
	var buf bytes.Buffer
	big := make([]byte, 100_000)
	f := &UDPFrame{Data: big}
	if err := WriteUDPFrame(&buf, f); err != nil {
		t.Fatal(err)
	}
	got, err := ReadUDPFrame(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Data) != len(big) {
		t.Fatalf("large datagram truncated: %d", len(got.Data))
	}
}
