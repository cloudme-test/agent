package backoff

import (
	"context"
	"testing"
	"time"
)

func TestSequence(t *testing.T) {
	b := Backoff{Min: time.Second, Max: 8 * time.Second, Rand: func() float64 { return 0 }}
	want := []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 4 * time.Second, 4 * time.Second}
	for i, w := range want {
		if got := b.Next(); got != w {
			t.Fatalf("step %d: %v, want %v", i, got, w)
		}
	}
	b.Reset()
	if got := b.Next(); got != 500*time.Millisecond {
		t.Fatalf("after Reset: %v", got)
	}
	hi := Backoff{Min: time.Second, Max: time.Second, Rand: func() float64 { return 0.999999 }}
	if got := hi.Next(); got < 999*time.Millisecond || got > time.Second {
		t.Fatalf("max jitter: %v", got)
	}
	def := Backoff{Min: time.Second, Max: time.Minute}
	for i := 0; i < 100; i++ {
		if d := def.Next(); d <= 0 || d > time.Minute {
			t.Fatalf("default rand gave %v", d)
		}
	}
}

// A misconfigured Backoff must never produce a zero or negative wait, which
// would turn a reconnect loop into a hot loop.
func TestDegenerateSettings(t *testing.T) {
	t.Run("zero value", func(t *testing.T) {
		var b Backoff
		for i := 0; i < 100; i++ {
			if d := b.Next(); d < 500*time.Millisecond || d > time.Second {
				t.Fatalf("step %d: %v, want within [500ms, 1s]", i, d)
			}
		}
		z := Backoff{Rand: func() float64 { return 0 }}
		for i := 0; i < 5; i++ {
			if d := z.Next(); d != 500*time.Millisecond {
				t.Fatalf("zero value, no jitter, step %d: %v, want 500ms", i, d)
			}
		}
	})
	t.Run("negative min", func(t *testing.T) {
		b := Backoff{Min: -time.Second, Max: 4 * time.Second}
		for i := 0; i < 20; i++ {
			if d := b.Next(); d < 500*time.Millisecond || d > 4*time.Second {
				t.Fatalf("step %d: %v", i, d)
			}
		}
	})
	t.Run("max below min", func(t *testing.T) {
		b := Backoff{Min: 2 * time.Second, Max: time.Second}
		for i := 0; i < 100; i++ {
			if d := b.Next(); d < time.Second || d > 2*time.Second {
				t.Fatalf("step %d: %v, want within [1s, 2s]", i, d)
			}
		}
		lo := Backoff{Min: 2 * time.Second, Max: time.Second, Rand: func() float64 { return 0 }}
		for i := 0; i < 3; i++ {
			if d := lo.Next(); d != time.Second {
				t.Fatalf("no jitter, step %d: %v, want 1s", i, d)
			}
		}
	})
}

func TestSleep(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Sleep(ctx, time.Hour); err == nil {
		t.Fatal("Sleep ignored a cancelled context")
	}
	if err := Sleep(context.Background(), time.Millisecond); err != nil {
		t.Fatal(err)
	}
}
