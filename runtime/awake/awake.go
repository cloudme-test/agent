// Package awake keeps a phone in its pocket a working node.
//
// With the screen off and no charger a phone suspends: the processor stops, and
// with it every timer of the agent. Its heartbeats stayed away, the gateway
// closed the session after three of them, and the node was back only when
// something else woke the phone. Holding the phone awake all the time would
// cost much battery. Instead the agent wakes it for each heartbeat, for a
// second or less, holds it awake while a task runs or a connection is made, and
// lets it sleep in between; a frame of the gateway wakes it by itself, as any
// packet does.
//
// Everything here takes a nil Keeper and then does nothing special: every
// platform but a phone. Only the time asleep is known there too (Linux): a
// computer or a virtual machine can be suspended as well. A Mac is a case of its
// own (computer.go).
package awake

import (
	"context"
	"time"
)

// Keeper is a phone (Phone, in the builds for phones).
type Keeper interface {
	// Hold keeps the phone awake until release is called, or for limit at most:
	// a program that dies or forgets leaves no phone awake.
	Hold(limit time.Duration) (release func())
	// Touch keeps the phone awake for d.
	Touch(d time.Duration)
	// NewAlarm returns a stopped timer that fires while the phone sleeps too.
	NewAlarm() (Alarm, error)
	// Asleep is how long the phone has slept since it started. Go's monotonic
	// clock does not count that time.
	Asleep() time.Duration
}

// Alarm is a timer that wakes the phone. When it fires the phone stays awake
// for a moment, in which the receiver takes its own Hold.
type Alarm interface {
	C() <-chan struct{}
	Reset(d time.Duration)
	Stop()
}

// Hold is k.Hold, or nothing without a Keeper.
func Hold(k Keeper, limit time.Duration) (release func()) {
	if k == nil {
		return func() {}
	}
	return k.Hold(limit)
}

// Touch is k.Touch, or nothing without a Keeper.
func Touch(k Keeper, d time.Duration) {
	if k != nil {
		k.Touch(d)
	}
}

// Asleep is k.Asleep, or without a Keeper how long this machine has slept.
func Asleep(k Keeper) time.Duration {
	if k == nil {
		return slept()
	}
	return k.Asleep()
}

// NewAlarm returns k's alarm. Without a Keeper, or when the phone gives none,
// the alarm never fires: whoever waits for it waits for a Go timer too.
func NewAlarm(k Keeper) Alarm {
	if k != nil {
		if a, err := k.NewAlarm(); err == nil {
			return a
		}
	}
	return never{}
}

type never struct{}

func (never) C() <-chan struct{}  { return nil }
func (never) Reset(time.Duration) {}
func (never) Stop()               {}

// Sleep waits d, also while the phone sleeps, or until ctx is done.
func Sleep(ctx context.Context, k Keeper, d time.Duration) error {
	if watches && cutsOff(k) {
		return sleepThrough(ctx, k, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	a := NewAlarm(k)
	defer a.Stop()
	a.Reset(d)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
	case <-a.C():
	}
	return nil
}
