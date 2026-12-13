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
	l := New(8) // 8 Mbps = 1 MiB/s; burst allowance is 256 KiB
	var buf bytes.Buffer
	w := l.Writer(&buf)
	payload := make([]byte, 2<<20)
	start := time.Now()
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	if elapsed < 1200*time.Millisecond {
		t.Fatalf("2MiB at 8Mbps wrote in %v; limiter not enforced", elapsed)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("2MiB took %v; limiter absurdly slow", elapsed)
	}
}

func TestReaderThrottle(t *testing.T) {
	l := New(16) // 2 MiB/s; burst allowance is 512 KiB
	payload := make([]byte, 2<<20)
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
	if elapsed < 600*time.Millisecond {
		t.Fatalf("2MiB at 16Mbps read in %v; limiter not enforced", elapsed)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("2MiB took %v; limiter absurdly slow", elapsed)
	}
}
