// Package backoff computes exponential reconnect delays with jitter.
package backoff

import (
	"context"
	"math/rand/v2"
	"time"
)

// Backoff doubles from Min up to Max. Each wait is d/2 plus a random part of up
// to d/2 ("equal jitter"), so thousands of nodes do not reconnect in lockstep.
//
// Degenerate settings never produce a hot loop: a Min that is zero or negative
// is replaced by 1 second, and a Max below Min (after that substitution) is
// treated as Min. The zero value therefore waits between 0.5 and 1 second.
type Backoff struct {
	Min, Max time.Duration
	Rand     func() float64 // [0,1); nil uses math/rand/v2
	attempt  int
}

// Next returns the next wait and advances the sequence.
func (b *Backoff) Next() time.Duration {
	lo, hi := b.Min, b.Max
	if lo <= 0 {
		lo = time.Second
	}
	if hi < lo {
		hi = lo
	}
	d := lo
	for i := 0; i < b.attempt && d < hi; i++ {
		d *= 2
	}
	if d > hi {
		d = hi
	}
	if b.attempt < 62 {
		b.attempt++
	}
	r := b.Rand
	if r == nil {
		r = rand.Float64
	}
	half := d / 2
	return half + time.Duration(r()*float64(d-half))
}

// Reset starts again from Min.
func (b *Backoff) Reset() { b.attempt = 0 }

// Sleep waits d or until ctx is done.
func Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
