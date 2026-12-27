// Package awaketest is a phone for the tests of what package awake does.
package awaketest

import (
	"math"
	"sync"
	"time"

	"go.cloud.me/test-agent/runtime/awake"
)

// Phone counts what keeps it awake. Its alarms fire when Ring is called.
type Phone struct {
	mu      sync.Mutex
	held    int
	holds   int
	touches int
	asleep  time.Duration
	alarms  map[*alarm]bool // set (Reset since it last fired) or not
}

// New returns a phone that nothing keeps awake.
func New() *Phone { return &Phone{alarms: map[*alarm]bool{}} }

// Computer is a computer whose sleep cuts off what is under way (awake.Computer).
type Computer struct{ *Phone }

// NewComputer returns a computer that has not slept yet.
func NewComputer() Computer { return Computer{New()} }

// SleepCutsOff implements awake.Computer.
func (Computer) SleepCutsOff() {}

// Hold implements awake.Keeper.
func (p *Phone) Hold(time.Duration) func() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.held++
	p.holds++
	return sync.OnceFunc(func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.held--
	})
}

// Touch implements awake.Keeper.
func (p *Phone) Touch(time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.touches++
}

// Asleep implements awake.Keeper: the sum of what Sleep was told.
func (p *Phone) Asleep() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asleep
}

// Sleep lets the phone have slept for d more.
func (p *Phone) Sleep(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asleep += d
}

// Held is how many holds are open, Holds how many there were, Touches how
// often it was touched.
func (p *Phone) Held() int    { p.mu.Lock(); defer p.mu.Unlock(); return p.held }
func (p *Phone) Holds() int   { p.mu.Lock(); defer p.mu.Unlock(); return p.holds }
func (p *Phone) Touches() int { p.mu.Lock(); defer p.mu.Unlock(); return p.touches }

// Ring fires every alarm that is set and says how many those were.
func (p *Phone) Ring() int { return p.RingBetween(0, math.MaxInt64) }

// RingBetween is Ring for the alarms that were set for least to most.
func (p *Phone) RingBetween(least, most time.Duration) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for a, set := range p.alarms {
		if set && a.d >= least && a.d <= most {
			p.alarms[a] = false
			a.c <- struct{}{}
			n++
		}
	}
	return n
}

// Alarms is how many alarms exist (not stopped).
func (p *Phone) Alarms() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.alarms) }

type alarm struct {
	p *Phone
	c chan struct{}
	d time.Duration // of the last Reset; under p.mu
}

// NewAlarm implements awake.Keeper.
func (p *Phone) NewAlarm() (awake.Alarm, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a := &alarm{p: p, c: make(chan struct{}, 1)}
	p.alarms[a] = false
	return a, nil
}

func (a *alarm) C() <-chan struct{} { return a.c }

func (a *alarm) Reset(d time.Duration) {
	a.p.mu.Lock()
	defer a.p.mu.Unlock()
	a.d = d
	select {
	case <-a.c:
	default:
	}
	if _, ok := a.p.alarms[a]; ok {
		a.p.alarms[a] = true
	}
}

func (a *alarm) Stop() {
	a.p.mu.Lock()
	defer a.p.mu.Unlock()
	delete(a.p.alarms, a)
}
