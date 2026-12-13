// Package limiter provides enforced bandwidth throttling. Limits are applied
// on the server side of every forwarded connection so they hold regardless
// of client behavior.
package limiter

import (
	"context"
	"io"
	"time"

	"golang.org/x/time/rate"
)

// Limiter caps read/write throughput. It is symmetric: each direction is
// limited independently, so "10 Mbps" means up to 10 Mbps in and out.
type Limiter struct {
	rl *rate.Limiter
}

// New creates a limiter for maxMbps; 0 or negative means unlimited.
func New(maxMbps int) *Limiter {
	if maxMbps <= 0 {
		return nil
	}
	bytesPerSec := maxMbps * 1024 * 1024 / 8
	burst := bytesPerSec / 4
	if burst < 64*1024 {
		burst = 64 * 1024
	}
	return &Limiter{rl: rate.NewLimiter(rate.Limit(bytesPerSec), burst)}
}

// Reader wraps r with throttling.
func (l *Limiter) Reader(r io.Reader) io.Reader {
	if l == nil {
		return r
	}
	return &limitedReader{r: r, rl: l.rl}
}

// Writer wraps w with throttling.
func (l *Limiter) Writer(w io.Writer) io.Writer {
	if l == nil {
		return w
	}
	return &limitedWriter{w: w, rl: l.rl}
}

const maxChunk = 64 * 1024

type limitedReader struct {
	r  io.Reader
	rl *rate.Limiter
}

func (lr *limitedReader) Read(p []byte) (int, error) {
	n, err := lr.r.Read(p)
	if n > 0 {
		for read := 0; read < n; {
			chunk := n - read
			if chunk > maxChunk {
				chunk = maxChunk
			}
			if werr := lr.rl.WaitN(context.Background(), chunk); werr != nil {
				return read, werr
			}
			read += chunk
		}
	}
	return n, err
}

type limitedWriter struct {
	w  io.Writer
	rl *rate.Limiter
}

func (lw *limitedWriter) Write(p []byte) (int, error) {
	for written := 0; written < len(p); {
		chunk := len(p) - written
		if chunk > maxChunk {
			chunk = maxChunk
		}
		if err := lw.rl.WaitN(context.Background(), chunk); err != nil {
			return written, err
		}
		n, err := lw.w.Write(p[written : written+chunk])
		written += n
		if err != nil {
			return written, err
		}
	}
	return len(p), nil
}

var _ = time.Second
