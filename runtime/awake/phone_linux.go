//go:build cmt_android

package awake

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// The kernel's wake locks: a line "name nanoseconds" written to the first keeps
// the phone awake for that long, a name written to the second ends it. A lock
// taken again while it is held only ever ends later.
const (
	lockFile   = "/sys/power/wake_lock"
	unlockFile = "/sys/power/wake_unlock"
	// lockName must not hold the module's own lock name (cloudme-test) as a word:
	// the module looks for that one in the list.
	lockName = "cmt_node"
	// alarmGrace is how long the phone stays awake after an alarm, for whoever
	// waits for it to take its own hold.
	alarmGrace = 3 * time.Second
)

// Phone is the Keeper of a rooted phone.
type Phone struct {
	lock, unlock string
	clock        int // of the alarms: CLOCK_BOOTTIME_ALARM
	log          *slog.Logger

	mu    sync.Mutex
	holds int
	quiet bool // a failed write was logged
}

// NewPhone returns the phone's Keeper, or an error when this process may not
// keep it awake (not root, or a kernel without wake locks): the node then goes
// offline whenever the phone sleeps.
func NewPhone(log *slog.Logger) (*Phone, error) {
	p := &Phone{lock: lockFile, unlock: unlockFile, clock: unix.CLOCK_BOOTTIME_ALARM, log: log}
	if err := p.write(p.lock, lockName+" 1000000"); err != nil {
		return nil, err
	}
	a, err := p.NewAlarm()
	if err != nil {
		return nil, err
	}
	a.Stop()
	return p, nil
}

func (p *Phone) write(file, s string) error {
	f, err := os.OpenFile(file, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(s)
	return err
}

// Hold implements Keeper.
func (p *Phone) Hold(limit time.Duration) func() {
	p.mu.Lock()
	p.holds++
	p.takeLocked(limit)
	p.mu.Unlock()
	return sync.OnceFunc(func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.holds--; p.holds == 0 {
			p.logLocked(p.write(p.unlock, lockName))
		}
	})
}

// Touch implements Keeper. A Hold that ends in the meantime ends it too: what
// it was for has been done then.
func (p *Phone) Touch(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.takeLocked(d)
}

func (p *Phone) takeLocked(d time.Duration) {
	p.logLocked(p.write(p.lock, lockName+" "+strconv.FormatInt(int64(max(d, time.Millisecond)), 10)))
}

func (p *Phone) logLocked(err error) {
	if err != nil && !p.quiet {
		p.quiet = true
		p.log.Warn("cannot keep the phone awake; the node goes offline while the phone sleeps", "err", err)
	}
}

// Asleep implements Keeper.
func (p *Phone) Asleep() time.Duration {
	var boot, mono unix.Timespec
	if unix.ClockGettime(unix.CLOCK_MONOTONIC, &mono) != nil || unix.ClockGettime(unix.CLOCK_BOOTTIME, &boot) != nil {
		return 0
	}
	return max(time.Duration(boot.Nano()-mono.Nano()), 0)
}

type alarm struct {
	p *Phone
	f *os.File
	c chan struct{}
}

// NewAlarm implements Keeper with a timerfd on CLOCK_BOOTTIME_ALARM, which
// wakes the phone (CAP_WAKE_ALARM, that is root).
func (p *Phone) NewAlarm() (Alarm, error) {
	fd, err := unix.TimerfdCreate(p.clock, unix.TFD_NONBLOCK|unix.TFD_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("awake: an alarm that wakes the phone: %w", err)
	}
	a := &alarm{p: p, f: os.NewFile(uintptr(fd), "alarm"), c: make(chan struct{}, 1)}
	go a.wait()
	return a, nil
}

func (a *alarm) wait() {
	var b [8]byte
	for {
		if _, err := a.f.Read(b[:]); err != nil {
			return // stopped
		}
		a.p.Touch(alarmGrace)
		select {
		case a.c <- struct{}{}:
		default:
		}
	}
}

func (a *alarm) C() <-chan struct{} { return a.c }

func (a *alarm) Reset(d time.Duration) {
	select {
	case <-a.c: // fired since the last wait: that one is over
	default:
	}
	c, err := a.f.SyscallConn()
	if err != nil {
		return
	}
	_ = c.Control(func(fd uintptr) {
		_ = unix.TimerfdSettime(int(fd), 0, &unix.ItimerSpec{Value: unix.NsecToTimespec(int64(max(d, time.Millisecond)))}, nil)
	})
}

func (a *alarm) Stop() { _ = a.f.Close() }
