// Package resultbuf keeps every result until the gateway is finished with it
// (1 MiB of results on routers, 8 MiB on servers).
//
// A result stays in the buffer until the gateway confirms it with result_ack
// (it stored the result, or refused it permanently), until the caller's expiry
// passes (the task deadline plus 10 minutes: the center no longer accepts the
// result then), or until it is the oldest entry when the buffer is full. A
// single result larger than the whole buffer is never stored; the caller sends
// it once, best effort.
//
// Each entry remembers the session generation it was last sent in, so a result
// goes out at most once per session and once more in every later session until
// it is confirmed. Generations only move forward: a sender that still holds an
// older generation can neither claim nor list a result that already went out in
// a newer session.
package resultbuf

import (
	"slices"
	"sync"
	"time"
)

type entry struct {
	taskID  string
	payload []byte
	expires time.Time // zero = never expires
	sentGen uint64    // 0 = never sent; session generations start at 1
	sentAt  time.Time // when it was sent last
}

// Buffer is a byte-capped FIFO of unconfirmed results. It is safe for
// concurrent use.
type Buffer struct {
	mu      sync.Mutex
	max     int
	now     func() time.Time
	size    int
	entries []*entry
	byID    map[string]*entry
	// nextExpiry is a lower bound of the earliest expiry among the entries (zero
	// when none expires). It lets purge skip the scan while nothing can have
	// expired; it may be stale after an ack or a drop, which only costs one scan.
	nextExpiry time.Time
}

// New returns a buffer holding at most maxBytes of payload. now is the clock
// used for expiry; nil means time.Now.
func New(maxBytes int, now func() time.Time) *Buffer {
	if now == nil {
		now = time.Now
	}
	return &Buffer{max: maxBytes, now: now, byID: map[string]*entry{}}
}

// Now is the buffer's clock, from which an expiry is to be derived.
func (b *Buffer) Now() time.Time { return b.now() }

// purge drops every expired entry. The caller holds b.mu. Every method calls it
// first, so no reader ever sees an expired result.
func (b *Buffer) purge() {
	if b.nextExpiry.IsZero() {
		return
	}
	now := b.now()
	if now.Before(b.nextExpiry) {
		return
	}
	kept := b.entries[:0]
	var next time.Time
	for _, e := range b.entries {
		if !e.expires.IsZero() && !now.Before(e.expires) {
			delete(b.byID, e.taskID)
			b.size -= len(e.payload)
			continue
		}
		if !e.expires.IsZero() && (next.IsZero() || e.expires.Before(next)) {
			next = e.expires
		}
		kept = append(kept, e)
	}
	clear(b.entries[len(kept):]) // do not keep dropped payloads reachable
	b.entries = kept
	b.nextExpiry = next
}

// Add stores a new result that expires at the local instant expires (zero:
// never). It reports whether the result is buffered and how many older results
// were dropped to make room. The result is not stored (false, 0) when it alone
// exceeds the cap or when expires is not after the current time; the caller then
// sends it once, best effort. A task that is already buffered is left
// unchanged, payload and expiry included, and reports true, 0.
//
// Derive expires from the buffer's clock (Now().Add(d), which keeps the monotonic
// reading), never from
// time.UnixMilli(...): an instant built from a wall-clock value carries no
// monotonic reading and would be compared on the wall clock instead.
//
// The buffer keeps payload itself and Claim returns that same slice: neither
// side may modify it afterwards.
func (b *Buffer) Add(taskID string, payload []byte, expires time.Time) (stored bool, dropped int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.purge()
	if _, ok := b.byID[taskID]; ok {
		return true, 0
	}
	if len(payload) > b.max {
		return false, 0
	}
	if !expires.IsZero() && !b.now().Before(expires) {
		return false, 0
	}
	e := &entry{taskID: taskID, payload: payload, expires: expires}
	b.entries = append(b.entries, e)
	b.byID[taskID] = e
	b.size += len(payload)
	if !expires.IsZero() && (b.nextExpiry.IsZero() || expires.Before(b.nextExpiry)) {
		b.nextExpiry = expires
	}
	for b.size > b.max && len(b.entries) > 0 {
		old := b.entries[0]
		b.entries[0] = nil
		b.entries = b.entries[1:]
		delete(b.byID, old.taskID)
		b.size -= len(old.payload)
		dropped++
	}
	return true, dropped
}

// Claim marks the result of taskID as sent in session generation gen (at least
// 1) and returns it. It fails when the result is unknown or expired, or was
// already sent in gen or in a newer generation.
func (b *Buffer) Claim(taskID string, gen uint64) ([]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.purge()
	e, ok := b.byID[taskID]
	if !ok || e.sentGen >= gen {
		return nil, false
	}
	e.sentGen, e.sentAt = gen, b.now()
	return e.payload, true
}

// Again returns the result of taskID to be sent once more in session generation gen,
// where it was sent at least quiet ago without an answer; nil when it is not its turn.
// waits reports whether the result is still unconfirmed at all.
func (b *Buffer) Again(taskID string, gen uint64, quiet time.Duration) (payload []byte, waits bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.purge()
	e, ok := b.byID[taskID]
	if !ok {
		return nil, false
	}
	now := b.now()
	if e.sentGen != gen || now.Sub(e.sentAt) < quiet {
		return nil, true
	}
	e.sentAt = now
	return e.payload, true
}

// Pending lists the task IDs that have not been sent in session generation gen
// or a newer one, oldest first.
func (b *Buffer) Pending(gen uint64) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.purge()
	var ids []string
	for _, e := range b.entries {
		if e.sentGen < gen {
			ids = append(ids, e.taskID)
		}
	}
	return ids
}

// Ack drops the result of taskID; it reports whether it was buffered (an
// expired result no longer is).
func (b *Buffer) Ack(taskID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.purge()
	e, ok := b.byID[taskID]
	if !ok {
		return false
	}
	delete(b.byID, taskID)
	b.size -= len(e.payload)
	if i := slices.Index(b.entries, e); i >= 0 {
		b.entries = slices.Delete(b.entries, i, i+1)
	}
	return true
}

// maxHelloIDLen is the longest task ID TaskIDs lists.
const maxHelloIDLen = 40

// helloSafe reports whether id may be listed in hello.buffered_tasks: 1 to 40
// bytes of [0-9A-Za-z_-]. That is a superset of the server's task IDs (letters
// and digits, 2 to 40) and never needs JSON escaping, so 256 of them keep the
// hello far below 16 KiB.
func helloSafe(id string) bool {
	if len(id) == 0 || len(id) > maxHelloIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

// TaskIDs lists up to max buffered task IDs suitable for hello.buffered_tasks
// (max <= 0: all of them), oldest first; nil when there are none. IDs that are
// not hello-safe (see helloSafe) are skipped and do not count towards max; they
// stay buffered and in Pending, so they are still resent after welcome.
func (b *Buffer) TaskIDs(max int) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.purge()
	var ids []string
	for _, e := range b.entries {
		if max > 0 && len(ids) >= max {
			break
		}
		if helloSafe(e.taskID) {
			ids = append(ids, e.taskID)
		}
	}
	return ids
}

// Bytes returns the size of the buffered payloads.
func (b *Buffer) Bytes() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.purge()
	return b.size
}

// Len returns the number of buffered results.
func (b *Buffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.purge()
	return len(b.entries)
}
