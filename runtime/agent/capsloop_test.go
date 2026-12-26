package agent_test

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/tasks"
	"go.cloud.me/test-agent/runtime/tasks/taskstest"
)

// A route comes up after the start, or the phone is on another network: the center hears of it in a new hello, after the
// tests that run have ended, and at most once in CapsHello.
func TestWhatTheNodeCanDoIsToldAgain(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	var now atomic.Pointer[[]proto.Capability]
	set := func(l ...proto.Capability) { now.Store(&l) }
	set(h.cfg.Caps...)
	h.cfg.Recheck = func(context.Context) []proto.Capability { return *now.Load() }
	h.cfg.CapsEvery, h.cfg.CapsHello = 20*time.Millisecond, time.Hour
	h.cfg.DrainTimeout = 10 * time.Second
	h.fake.Fn = func(_ context.Context, t proto.Task, emit tasks.Emit) proto.Result { // a test that runs when the change comes
		time.Sleep(500 * time.Millisecond)
		return taskstest.OK(t, emit)
	}
	h.start()
	s := h.session()
	if !slices.Equal(s.Hello.Capabilities, h.cfg.Caps) {
		t.Fatalf("hello says %v", s.Hello.Capabilities)
	}
	time.Sleep(200 * time.Millisecond)
	if h.logged("has changed") {
		t.Fatal("the same list was taken for another one")
	}

	if err := s.SendTask(newTask("k1", proto.KindDNS, `{"name":"example.com"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WaitFor(ctx10(t), proto.TypeAck, "k1"); err != nil {
		t.Fatal(err)
	}
	more := []proto.Capability{proto.CapDNSTCP, proto.CapICMP4, proto.CapICMP6, proto.CapIPv4, proto.CapIPv6}
	set(more...)
	if _, err := s.WaitFor(ctx10(t), proto.TypeResult, "k1"); err != nil {
		t.Fatalf("the running test's result did not come over its session: %v", err)
	}
	s2 := h.session()
	if !slices.Equal(s2.Hello.Capabilities, more) {
		t.Fatalf("the new hello says %v, want %v", s2.Hello.Capabilities, more)
	}
	eventually(t, "connected again", func() bool { return h.status().Connected })

	set(h.cfg.Caps...) // back again at once
	time.Sleep(400 * time.Millisecond)
	if n := h.logCount("migrating to another gateway"); n != 1 {
		t.Fatalf("%d new sessions within CapsHello, want one", n)
	}
	s2.Close() // a session that starts anyway says how it is now
	if s3 := h.session(); !slices.Equal(s3.Hello.Capabilities, h.cfg.Caps) {
		t.Fatalf("the next hello says %v, want %v", s3.Hello.Capabilities, h.cfg.Caps)
	}
}
