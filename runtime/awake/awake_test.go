package awake_test

import (
	"context"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/awaketest"
	"go.cloud.me/test-agent/runtime/awake"
)

// Without a phone nothing is held and a wait is a timer's.
func TestWithoutAPhone(t *testing.T) {
	awake.Hold(nil, time.Hour)()
	awake.Touch(nil, time.Hour)
	// Whatever this machine has slept, it did not sleep just now.
	before := awake.Asleep(nil)
	if d := awake.Asleep(nil) - before; before < 0 || d > 50*time.Millisecond || d < -50*time.Millisecond {
		t.Errorf("asleep %v, then %v more", before, d)
	}
	t0 := time.Now()
	if err := awake.Sleep(context.Background(), nil, 30*time.Millisecond); err != nil || time.Since(t0) < 30*time.Millisecond {
		t.Errorf("Sleep: %v after %v", err, time.Since(t0))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := awake.Sleep(ctx, nil, time.Hour); err == nil {
		t.Error("Sleep did not end with its context")
	}
}

// A wait on a phone ends with the alarm: its timer stands still while the phone sleeps.
func TestSleepEndsWithTheAlarm(t *testing.T) {
	p := awaketest.New()
	done := make(chan error, 1)
	go func() { done <- awake.Sleep(context.Background(), p, time.Hour) }()
	for end := time.Now().Add(5 * time.Second); p.Ring() == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no alarm was set")
		}
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the alarm did not end the wait")
	}
	if n := p.Alarms(); n != 0 {
		t.Errorf("%d alarms left", n)
	}
}
