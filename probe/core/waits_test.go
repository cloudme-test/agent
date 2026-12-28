package core

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"go.cloud.me/test-agent/proto"
)

func TestWaitsWithin(t *testing.T) {
	usual := Waits{Connect: 5 * time.Second, Answer: 6 * time.Second, Handshake: 10 * time.Second, Body: 8 * time.Second}
	for whole, want := range map[time.Duration]Waits{
		time.Second:      usual, // the test ends before any of them
		10 * time.Second: usual,
		12 * time.Second: usual,
		13 * time.Second: {Connect: 6 * time.Second, Answer: 7 * time.Second, Handshake: 11 * time.Second, Body: 9 * time.Second},
		30 * time.Second: {Connect: 23 * time.Second, Answer: 24 * time.Second, Handshake: 28 * time.Second, Body: 26 * time.Second},
	} {
		if got := WaitsWithin(whole); got != want {
			t.Errorf("%v: %+v, want %+v", whole, got, want)
		}
	}
}

func TestWaitsOf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if got := WaitsOf(t.Context()); got != WaitsWithin(12*time.Second) {
			t.Errorf("without a limit: %+v", got)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		time.Sleep(3 * time.Millisecond) // a moment has passed since the test began
		if got := WaitsOf(ctx); got != WaitsWithin(30*time.Second) {
			t.Errorf("30 s: %+v", got)
		}
	})
}

// One step is waited for at a time, a step that is over ends nothing, and the first that
// takes too long ends the test with its own failure.
func TestPace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, end := context.WithCancelCause(t.Context())
		defer end(nil)
		p := NewPace(end)
		first, second := TimedOut(proto.ReasonConnectTimeout, "first", time.Second), TimedOut(proto.ReasonTLSTimeout, "second", time.Second)
		for range 20 {
			p.Wait(time.Second, first)
			time.Sleep(900 * time.Millisecond)
		}
		p.Done()
		time.Sleep(time.Hour)
		if ctx.Err() != nil || GaveUp(ctx) != nil {
			t.Fatalf("ended by %v", context.Cause(ctx))
		}
		p.Wait(time.Second, first)
		p.Wait(3*time.Second, second)
		time.Sleep(2999 * time.Millisecond)
		if ctx.Err() != nil {
			t.Fatal("too early")
		}
		time.Sleep(2 * time.Millisecond)
		if GaveUp(ctx) != second {
			t.Fatalf("ended by %v", context.Cause(ctx))
		}
		st, code, why := Explain(t.Context(), InPhase(PhaseTLS, GaveUp(ctx)), proto.CodeHTTPFailed)
		if st != proto.StatusTimeout || code != proto.CodeTimeout || why != proto.ReasonTLSTimeout {
			t.Errorf("%s %s %s", st, code, why)
		}
		if got := SafeMessage(GaveUp(ctx)); got != "second within 1s" {
			t.Errorf("%q", got)
		}
	})
}
