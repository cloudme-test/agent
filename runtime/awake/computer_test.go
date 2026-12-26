//go:build darwin || cmt_android

package awake_test

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/awaketest"
	"go.cloud.me/test-agent/runtime/awake"
)

// A sleep of a computer ends what is under way, within about a second; one of a
// phone, which sleeps between two heartbeats, does not, nor does a hiccup.
func TestUntilSlept(t *testing.T) {
	pc, phone := awaketest.NewComputer(), awaketest.New()
	pc.Sleep(time.Hour) // long ago
	ctx, stop := awake.UntilSlept(context.Background(), pc)
	defer stop()
	onPhone, stopPhone := awake.UntilSlept(context.Background(), phone)
	defer stopPhone()
	since, sincePhone := awake.MarkNow(pc), awake.MarkNow(phone)
	pc.Sleep(20 * time.Millisecond)
	time.Sleep(1500 * time.Millisecond)
	if ctx.Err() != nil || since.CutOff() {
		t.Fatalf("20 ms were a sleep: %v", context.Cause(ctx))
	}
	pc.Sleep(3 * time.Second)
	phone.Sleep(3 * time.Hour)
	if !since.CutOff() {
		t.Error("the mark does not see the sleep")
	}
	select {
	case <-ctx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("the sleep did not end the context")
	}
	if !errors.Is(context.Cause(ctx), awake.ErrSlept) || !awake.Slept(ctx) {
		t.Errorf("cause %v", context.Cause(ctx))
	}
	if onPhone.Err() != nil || sincePhone.CutOff() {
		t.Error("a phone's sleep cut something off")
	}
	// Ended by its parent or by stop, it did not end by a sleep.
	parent, cancel := context.WithCancel(context.Background())
	ctx, stop = awake.UntilSlept(parent, pc)
	cancel()
	if <-ctx.Done(); awake.Slept(ctx) {
		t.Error("a cancelled parent is no sleep")
	}
	stop()
	if ctx, stop = awake.UntilSlept(context.Background(), pc); ctx.Err() != nil {
		t.Error("the sleep before counts again")
	}
	stop()
	if awake.Slept(ctx) {
		t.Error("stop is no sleep")
	}
}

// Without a Keeper only a Mac is looked at.
func TestUntilSleptWithoutAKeeper(t *testing.T) {
	ctx, stop := awake.UntilSlept(context.Background(), nil)
	if stop(); (ctx.Err() != nil) != (runtime.GOOS == "darwin") {
		t.Errorf("on %s: %v after stop", runtime.GOOS, ctx.Err())
	}
}

// The time a computer sleeps counts as waited.
func TestSleepCountsTheSleep(t *testing.T) {
	pc := awaketest.NewComputer()
	start := time.Now()
	time.AfterFunc(200*time.Millisecond, func() { pc.Sleep(2 * time.Hour) })
	if err := awake.Sleep(context.Background(), pc, time.Hour); err != nil || time.Since(start) > 5*time.Second {
		t.Errorf("%v after %v", err, time.Since(start))
	}
	start = time.Now()
	if err := awake.Sleep(context.Background(), pc, 1300*time.Millisecond); err != nil || time.Since(start) < 1300*time.Millisecond {
		t.Errorf("without a sleep: %v after %v", err, time.Since(start))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := awake.Sleep(ctx, pc, time.Hour); err == nil {
		t.Error("Sleep did not end with its context")
	}
}
