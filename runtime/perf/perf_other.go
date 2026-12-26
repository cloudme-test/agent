//go:build !linux && !darwin

package perf

import (
	"context"
	"time"
)

// The agent runs on Linux and macOS; other systems (development builds) measure
// the CPU parts in wall time at normal priority, and only the sleep overshoot of
// the wake-up part.

func threadCPU() time.Duration { return time.Duration(time.Now().UnixNano()) }

var onMainThread = func() bool { return false }

func lowerPriority() (restore func() bool) { return func() bool { return true } }

func measureWake(ctx context.Context, o Options) (wakeResult, error) {
	sleeps := make([]time.Duration, 0, o.WakeSamples)
	for range o.WakeSamples {
		if err := ctx.Err(); err != nil {
			return wakeResult{}, err
		}
		sleeps = append(sleeps, sleepOvershoot(o.Gap))
	}
	return wakeResult{sleepP90: percentile(sleeps, 0.9)}, nil
}

// hasWake reports whether measureWake measures the wake-up delay here.
func hasWake() bool { return false }
