package awake

import (
	"context"
	"errors"
	"runtime"
	"time"
)

// A computer that sleeps (a Mac) is no phone: it stays asleep for hours, nothing
// of the agent wakes it, and its connections are dead when it wakes up. What was
// under way is spoiled: the times measured leave the sleep out, and answers were
// lost that would have come. So the agent looks every second whether the computer
// has slept, ends what a sleep has cut off, and connects again at once.
//
// Only the builds that have a use for it carry the code (watches): the one for
// macOS, and those for servers and phones, where only tests give a Computer.

// Computer is a Keeper whose sleep cuts off what was under way. On macOS having
// no Keeper means the same.
type Computer interface {
	Keeper
	// SleepCutsOff does nothing; it tells a Computer from a phone.
	SleepCutsOff()
}

// ErrSlept is the cause (context.Cause) of a context of UntilSlept that ended
// because the computer had slept.
var ErrSlept = errors.New("the computer was asleep")

const (
	// lookEvery is how often a sleep is looked for.
	lookEvery = time.Second
	// leastSleep is what counts as one. The clocks agree to a millisecond
	// (slept); a shorter pause spoils nothing.
	leastSleep = 100 * time.Millisecond
)

// cutsOff reports whether a sleep of k cuts off what is under way.
func cutsOff(k Keeper) bool {
	if !watches {
		return false
	}
	if k == nil {
		return runtime.GOOS == "darwin"
	}
	_, ok := k.(Computer)
	return ok
}

// Mark is a moment, to be asked later whether a sleep has cut off what was under
// way then.
type Mark struct {
	k      Keeper
	on     bool
	before time.Duration
}

// MarkNow is this moment.
func MarkNow(k Keeper) Mark {
	if !watches || !cutsOff(k) {
		return Mark{}
	}
	return Mark{k, true, Asleep(k)}
}

// CutOff reports whether the computer has slept since. Never on a phone, nor on a
// platform whose computers are not meant to sleep.
func (m Mark) CutOff() bool { return watches && m.on && Asleep(m.k)-m.before >= leastSleep }

// UntilSlept returns a context that ends with ctx and also, with the cause
// ErrSlept, within about a second of waking up after a sleep. Where a sleep cuts
// nothing off it is ctx itself. stop frees what it holds.
func UntilSlept(ctx context.Context, k Keeper) (awake context.Context, stop func()) {
	if !watches || !cutsOff(k) {
		return ctx, func() {}
	}
	since := MarkNow(k)
	awake, end := context.WithCancelCause(ctx)
	go func() {
		t := time.NewTicker(lookEvery)
		defer t.Stop()
		for {
			select {
			case <-awake.Done():
				return
			case <-t.C:
			}
			if since.CutOff() {
				end(ErrSlept)
				return
			}
		}
	}()
	return awake, func() { end(nil) }
}

// Slept reports whether ctx, of UntilSlept, ended because the computer had slept.
func Slept(ctx context.Context) bool { return watches && context.Cause(ctx) == ErrSlept }

// sleepThrough waits until d has passed, the time asleep included: a timer
// stands still meanwhile.
func sleepThrough(ctx context.Context, k Keeper, d time.Duration) error {
	start, before := time.Now(), Asleep(k)
	t := time.NewTimer(min(d, lookEvery))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
		left := d - time.Since(start) - max(Asleep(k)-before, 0)
		if left <= 0 {
			return nil
		}
		t.Reset(min(left, lookEvery))
	}
}
