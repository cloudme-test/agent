package resultbuf

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func payload(n int) []byte { return []byte(strings.Repeat("x", n)) }

// fakeClock is a manually advanced clock.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func TestCapDropsOldest(t *testing.T) {
	b := New(100, nil)
	if b.TaskIDs(0) != nil {
		t.Fatal("empty buffer must report nil task IDs")
	}
	b.Add("k1", payload(40), time.Time{})
	b.Add("k2", payload(40), time.Time{})
	if stored, d := b.Add("k3", payload(40), time.Time{}); !stored || d != 1 {
		t.Fatalf("stored=%v dropped=%d, want true 1 (oldest)", stored, d)
	}
	if !slices.Equal(b.TaskIDs(0), []string{"k2", "k3"}) || b.Bytes() != 80 || b.Len() != 2 {
		t.Fatalf("ids=%v bytes=%d", b.TaskIDs(0), b.Bytes())
	}
	if stored, d := b.Add("huge", payload(101), time.Time{}); stored || d != 0 || b.Len() != 2 {
		t.Fatalf("oversized entry: stored=%v dropped=%d len=%d", stored, d, b.Len())
	}
	if stored, d := b.Add("k2", payload(10), time.Time{}); !stored || d != 0 || b.Bytes() != 80 {
		t.Fatalf("duplicate add changed the buffer: stored=%v dropped=%d bytes=%d", stored, d, b.Bytes())
	}
	if !slices.Equal(b.TaskIDs(1), []string{"k2"}) {
		t.Fatalf("TaskIDs(1) = %v", b.TaskIDs(1))
	}
}

func TestClaimOncePerGeneration(t *testing.T) {
	b := New(1<<10, nil)
	b.Add("k1", payload(10), time.Time{})
	b.Add("k2", payload(10), time.Time{})
	if p, ok := b.Claim("k1", 1); !ok || len(p) != 10 {
		t.Fatalf("first claim: %v %v", p, ok)
	}
	if _, ok := b.Claim("k1", 1); ok {
		t.Fatal("a result was claimed twice in the same session")
	}
	if got := b.Pending(1); !slices.Equal(got, []string{"k2"}) {
		t.Fatalf("Pending(1) = %v", got)
	}
	// A new session must resend every unconfirmed result, k1 included.
	if got := b.Pending(2); !slices.Equal(got, []string{"k1", "k2"}) {
		t.Fatalf("Pending(2) = %v", got)
	}
	if _, ok := b.Claim("k1", 2); !ok {
		t.Fatal("unconfirmed result not resendable in a new session")
	}
	if !b.Ack("k1") || b.Ack("k1") || b.Len() != 1 || b.Bytes() != 10 {
		t.Fatalf("ack: len=%d bytes=%d", b.Len(), b.Bytes())
	}
	if _, ok := b.Claim("k1", 3); ok {
		t.Fatal("acknowledged result claimed again")
	}
	if _, ok := b.Claim("nope", 1); ok {
		t.Fatal("unknown task claimed")
	}
}

// A result claimed in a newer session must not be claimable again by a sender
// that still holds an older generation (a deliver() racing with the new
// session's flush would otherwise put two result frames into one session).
func TestGenerationsOnlyMoveForward(t *testing.T) {
	b := New(1<<10, nil)
	b.Add("k", payload(10), time.Time{})
	if _, ok := b.Claim("k", 2); !ok {
		t.Fatal("claim in generation 2 failed")
	}
	if _, ok := b.Claim("k", 1); ok {
		t.Fatal("an older generation claimed a result already sent in a newer one")
	}
	if _, ok := b.Claim("k", 2); ok {
		t.Fatal("generation 2 claimed twice")
	}
	if got := b.Pending(2); len(got) != 0 {
		t.Fatalf("Pending(2) = %v, want none: the result went out in generation 2", got)
	}
	if got := b.Pending(1); len(got) != 0 {
		t.Fatalf("Pending(1) = %v, want none: an older generation never resends", got)
	}
	if got := b.Pending(3); !slices.Equal(got, []string{"k"}) {
		t.Fatalf("Pending(3) = %v, want [k]", got)
	}
	if _, ok := b.Claim("k", 3); !ok {
		t.Fatal("generation 3 could not claim")
	}
	// Generation 0 is not a valid session generation.
	b.Add("z", payload(1), time.Time{})
	if _, ok := b.Claim("z", 0); ok {
		t.Fatal("generation 0 claimed a result")
	}
}

func TestExpiry(t *testing.T) {
	clk := newFakeClock()
	t0 := clk.Now()
	b := New(1<<10, clk.Now)
	if stored, d := b.Add("k1", payload(10), t0.Add(time.Minute)); !stored || d != 0 {
		t.Fatalf("k1: stored=%v dropped=%d", stored, d)
	}
	if stored, d := b.Add("k2", payload(20), time.Time{}); !stored || d != 0 {
		t.Fatalf("k2 (never expires): stored=%v dropped=%d", stored, d)
	}
	// Already expired, or expiring exactly now: not stored.
	if stored, d := b.Add("k3", payload(5), t0.Add(-time.Second)); stored || d != 0 {
		t.Fatalf("expired k3: stored=%v dropped=%d, want false 0", stored, d)
	}
	if stored, d := b.Add("k4", payload(5), t0); stored || d != 0 {
		t.Fatalf("k4 expiring now: stored=%v dropped=%d, want false 0", stored, d)
	}
	if !slices.Equal(b.TaskIDs(0), []string{"k1", "k2"}) || b.Bytes() != 30 || b.Len() != 2 {
		t.Fatalf("before expiry: ids=%v bytes=%d len=%d", b.TaskIDs(0), b.Bytes(), b.Len())
	}

	clk.Advance(61 * time.Second)
	// TestEveryMethodPurges checks that each method purges on its own.
	if ids := b.TaskIDs(0); !slices.Equal(ids, []string{"k2"}) {
		t.Fatalf("TaskIDs = %v, want [k2]", ids)
	}
	if b.Bytes() != 20 || b.Len() != 1 {
		t.Fatalf("bytes=%d len=%d, want 20 1", b.Bytes(), b.Len())
	}
	if got := b.Pending(1); !slices.Equal(got, []string{"k2"}) {
		t.Fatalf("Pending(1) = %v, want [k2]", got)
	}
	if _, ok := b.Claim("k1", 1); ok {
		t.Fatal("expired result claimed")
	}
	if b.Ack("k1") {
		t.Fatal("expired result acknowledged as if buffered")
	}
}

// Each method must purge by itself: none may depend on another having run.
func TestEveryMethodPurges(t *testing.T) {
	setup := func() (*Buffer, *fakeClock) {
		clk := newFakeClock()
		b := New(1<<10, clk.Now)
		b.Add("k1", payload(10), clk.Now().Add(time.Minute))
		b.Add("k2", payload(20), time.Time{})
		clk.Advance(time.Minute) // expiry is inclusive: now == expires is expired
		return b, clk
	}
	t.Run("Add", func(t *testing.T) {
		// A cap that k1 (expired), k2 and k3 together exceed: only Add's own purge
		// of k1 makes room without dropping anything. The internal state is read
		// right after Add, before any other method could purge.
		clk := newFakeClock()
		b := New(30, clk.Now)
		b.Add("k1", payload(10), clk.Now().Add(time.Minute))
		b.Add("k2", payload(20), time.Time{})
		clk.Advance(time.Minute)
		stored, dropped := b.Add("k3", payload(10), time.Time{})
		b.mu.Lock()
		n, size, hasK1 := len(b.entries), b.size, b.byID["k1"] != nil
		b.mu.Unlock()
		if !stored || dropped != 0 || n != 2 || size != 30 || hasK1 {
			t.Fatalf("Add: stored=%v dropped=%d entries=%d size=%d k1=%v, want true 0 2 30 false", stored, dropped, n, size, hasK1)
		}
	})
	t.Run("Claim", func(t *testing.T) {
		b, _ := setup()
		if _, ok := b.Claim("k1", 1); ok {
			t.Fatal("expired result claimed")
		}
		if b.Len() != 1 {
			t.Fatalf("len=%d, want 1", b.Len())
		}
	})
	t.Run("Pending", func(t *testing.T) {
		b, _ := setup()
		if got := b.Pending(1); !slices.Equal(got, []string{"k2"}) {
			t.Fatalf("Pending = %v", got)
		}
	})
	t.Run("Ack", func(t *testing.T) {
		b, _ := setup()
		if b.Ack("k1") {
			t.Fatal("expired result acknowledged")
		}
		if b.Len() != 1 || b.Bytes() != 20 {
			t.Fatalf("len=%d bytes=%d", b.Len(), b.Bytes())
		}
	})
	t.Run("TaskIDs", func(t *testing.T) {
		b, _ := setup()
		if got := b.TaskIDs(0); !slices.Equal(got, []string{"k2"}) {
			t.Fatalf("TaskIDs = %v", got)
		}
	})
	t.Run("Bytes", func(t *testing.T) {
		b, _ := setup()
		if b.Bytes() != 20 {
			t.Fatalf("Bytes = %d, want 20", b.Bytes())
		}
	})
	t.Run("Len", func(t *testing.T) {
		b, _ := setup()
		if b.Len() != 1 {
			t.Fatalf("Len = %d, want 1", b.Len())
		}
	})
}

func TestExpiryOutOfOrderAndEmptyAgain(t *testing.T) {
	clk := newFakeClock()
	t0 := clk.Now()
	b := New(1<<10, clk.Now)
	b.Add("k1", payload(1), t0.Add(10*time.Minute))
	b.Add("k2", payload(2), t0.Add(time.Minute))
	b.Add("k3", payload(4), t0.Add(5*time.Minute))
	b.Add("k4", payload(8), time.Time{})

	clk.Advance(2 * time.Minute)
	if got := b.TaskIDs(0); !slices.Equal(got, []string{"k1", "k3", "k4"}) || b.Bytes() != 13 {
		t.Fatalf("after 2m: ids=%v bytes=%d", got, b.Bytes())
	}
	// Acknowledge the entry that now expires first; the next expiry must still fire.
	if !b.Ack("k3") {
		t.Fatal("ack k3")
	}
	clk.Advance(4 * time.Minute) // t0+6m: k3 would have expired, k1 has not
	if got := b.TaskIDs(0); !slices.Equal(got, []string{"k1", "k4"}) || b.Bytes() != 9 {
		t.Fatalf("after 6m: ids=%v bytes=%d", got, b.Bytes())
	}
	clk.Advance(5 * time.Minute) // t0+11m
	if got := b.TaskIDs(0); !slices.Equal(got, []string{"k4"}) || b.Bytes() != 8 {
		t.Fatalf("after 11m: ids=%v bytes=%d", got, b.Bytes())
	}
	clk.Advance(24 * time.Hour) // k4 never expires
	if got := b.TaskIDs(0); !slices.Equal(got, []string{"k4"}) || b.Len() != 1 {
		t.Fatalf("a result without expiry vanished: ids=%v", got)
	}
	b.Ack("k4")
	if b.TaskIDs(0) != nil || b.Len() != 0 || b.Bytes() != 0 {
		t.Fatal("buffer not empty after the last ack")
	}
}

// Expired results must not push live ones out when a new result is added.
func TestExpiredResultsDoNotEvictLiveOnes(t *testing.T) {
	clk := newFakeClock()
	b := New(100, clk.Now)
	b.Add("live", payload(40), time.Time{})
	b.Add("soon", payload(40), clk.Now().Add(time.Minute))
	clk.Advance(2 * time.Minute)
	if stored, d := b.Add("new", payload(40), time.Time{}); !stored || d != 0 {
		t.Fatalf("stored=%v dropped=%d, want true 0 (the expired entry makes room)", stored, d)
	}
	if got := b.TaskIDs(0); !slices.Equal(got, []string{"live", "new"}) || b.Bytes() != 80 {
		t.Fatalf("ids=%v bytes=%d", got, b.Bytes())
	}
}

// A duplicate Add leaves the stored entry, expiry included, unchanged.
func TestDuplicateAddKeepsFirstExpiry(t *testing.T) {
	clk := newFakeClock()
	b := New(1<<10, clk.Now)
	b.Add("k", payload(10), clk.Now().Add(time.Minute))
	if stored, d := b.Add("k", payload(99), time.Time{}); !stored || d != 0 || b.Bytes() != 10 {
		t.Fatalf("duplicate: stored=%v dropped=%d bytes=%d", stored, d, b.Bytes())
	}
	clk.Advance(time.Minute)
	if b.Len() != 0 {
		t.Fatal("duplicate Add extended the expiry")
	}
}

func TestTaskIDsHelloSafe(t *testing.T) {
	b := New(1<<20, nil)
	long := strings.Repeat("a", 41)
	max40 := strings.Repeat("b", 40)
	bad := []string{long, `a"<>b`, "", "ü-id", "has space", "dot.dot"}
	good := []string{max40, "A_b-9", "0", "k1"}
	for _, id := range bad {
		b.Add(id, payload(1), time.Time{})
	}
	for _, id := range good {
		b.Add(id, payload(1), time.Time{})
	}
	if got := b.TaskIDs(0); !slices.Equal(got, good) {
		t.Fatalf("TaskIDs = %q, want %q", got, good)
	}
	// Skipped IDs stay buffered, pending and claimable: they are still resent
	// after welcome.
	pending := b.Pending(1)
	for _, id := range bad {
		if !slices.Contains(pending, id) {
			t.Fatalf("%q missing from Pending: %q", id, pending)
		}
		if _, ok := b.Claim(id, 1); !ok {
			t.Fatalf("%q not claimable", id)
		}
	}
	if b.Len() != len(bad)+len(good) {
		t.Fatalf("len=%d", b.Len())
	}
}

// max counts listed IDs: skipped ones do not eat the budget.
func TestTaskIDsMaxCountsListedIDs(t *testing.T) {
	b := New(1<<20, nil)
	var valid []string
	for i := 0; i < 302; i++ {
		var id string
		switch i {
		case 3:
			id = strings.Repeat("z", 41) // too long
		case 100:
			id = `x"<>` // needs escaping
		default:
			id = fmt.Sprintf("t%d", i)
			valid = append(valid, id)
		}
		b.Add(id, payload(10), time.Time{})
	}
	if len(valid) != 300 {
		t.Fatalf("setup: %d valid IDs", len(valid))
	}
	got := b.TaskIDs(256)
	if len(got) != 256 {
		t.Fatalf("TaskIDs(256) returned %d IDs", len(got))
	}
	if !slices.Equal(got, valid[:256]) {
		t.Fatalf("TaskIDs(256) is not the oldest 256 valid IDs in order")
	}
	if all := b.TaskIDs(0); len(all) != 300 || !slices.Equal(all, valid) {
		t.Fatalf("TaskIDs(0) returned %d IDs", len(all))
	}
	if b.Len() != 302 {
		t.Fatalf("len=%d, want 302", b.Len())
	}
}

func TestConcurrent(t *testing.T) {
	b := New(1<<20, nil)
	var wg sync.WaitGroup
	claims := make(chan string, 1600)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				id := fmt.Sprintf("k%d-%d", i, j)
				var expires time.Time
				if j%2 == 0 {
					expires = time.Now().Add(time.Hour) // exercise the expiry bookkeeping under -race
				}
				b.Add(id, payload(10), expires)
				for _, p := range b.Pending(7) {
					if _, ok := b.Claim(p, 7); ok {
						claims <- p
					}
				}
				_ = b.TaskIDs(256)
				_, _ = b.Bytes(), b.Len()
			}
		}(i)
	}
	wg.Wait()
	close(claims)
	seen := map[string]bool{}
	for id := range claims {
		if seen[id] {
			t.Fatalf("%s claimed twice in one generation", id)
		}
		seen[id] = true
	}
	if b.Len() != 800 || b.Bytes() != 8000 {
		t.Fatalf("len=%d bytes=%d", b.Len(), b.Bytes())
	}
}
