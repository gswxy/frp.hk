package limiter

import (
	"bytes"
	"io"
	"testing"
	"time"
)

func TestUnlimited(t *testing.T) {
	l := New(0)
	if l != nil {
		t.Fatal("0 must mean unlimited")
	}
}

func TestWriterThrottle(t *testing.T) {
	l := New(8) // 8 Mbps = 1 MB/s
	var buf bytes.Buffer
	w := l.Writer(&buf)
	payload := make([]byte, 512*1024) // 512 KiB at 1 MiB/s ⇒ ~0.5s
	start := time.Now()
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	if elapsed < 400*time.Millisecond {
		t.Fatalf("512KiB at 8Mbps wrote in %v; limiter not enforced", elapsed)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("512KiB took %v; limiter absurdly slow", elapsed)
	}
}

func TestReaderThrottle(t *testing.T) {
	l := New(16) // 2 MiB/s
	payload := make([]byte, 256*1024)
	r := l.Reader(bytes.NewReader(payload))
	start := time.Now()
	n, err := io.Copy(io.Discard, r)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if n != int64(len(payload)) {
		t.Fatalf("short read: %d", n)
	}
	if elapsed < 120*time.Millisecond {
		t.Fatalf("256KiB at 16Mbps read in %v; limiter not enforced", elapsed)
	}
}
