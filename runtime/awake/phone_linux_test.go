//go:build cmt_android

package awake

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// testPhone writes to files instead of the kernel's, and its alarms use the clock that needs no privilege.
func testPhone(t *testing.T) (*Phone, func() (lock, unlock string)) {
	d := t.TempDir()
	p := &Phone{lock: filepath.Join(d, "lock"), unlock: filepath.Join(d, "unlock"), clock: unix.CLOCK_BOOTTIME, log: slog.New(slog.DiscardHandler)}
	clear := func() {
		for _, f := range []string{p.lock, p.unlock} {
			if err := os.WriteFile(f, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	clear()
	return p, func() (string, string) {
		a, _ := os.ReadFile(p.lock)
		b, _ := os.ReadFile(p.unlock)
		clear()
		return string(a), string(b)
	}
}

// Every lock has a time limit; it ends with the last hold, once.
func TestHoldsEndTogether(t *testing.T) {
	p, wrote := testPhone(t)
	first := p.Hold(10 * time.Second)
	if a, b := wrote(); a != "cmt_node 10000000000" || b != "" {
		t.Fatalf("hold wrote %q, %q", a, b)
	}
	second := p.Hold(time.Second)
	if a, b := wrote(); a != "cmt_node 1000000000" || b != "" {
		t.Fatalf("the second hold wrote %q, %q", a, b)
	}
	first()
	first() // again: nothing
	if a, b := wrote(); a != "" || b != "" {
		t.Fatalf("a release beside another hold wrote %q, %q", a, b)
	}
	second()
	if a, b := wrote(); a != "" || b != "cmt_node" {
		t.Fatalf("the last release wrote %q, %q", a, b)
	}
	p.Touch(0)
	if a, _ := wrote(); a != "cmt_node 1000000" {
		t.Fatalf("a touch of 0 wrote %q: a lock without a limit would never end", a)
	}
}

// The module takes the first lock whose name has cloudme-test as a word for its own (grep -w).
func TestTheLockIsNotTheModules(t *testing.T) {
	for _, w := range strings.FieldsFunc(lockName, func(r rune) bool { return r == '-' || r == '.' || r == ' ' }) {
		if w != lockName {
			t.Fatalf("the name %q has the word %q", lockName, w)
		}
	}
}

func TestAlarm(t *testing.T) {
	p, wrote := testPhone(t)
	a, err := p.NewAlarm()
	if err != nil {
		t.Fatal(err)
	}
	fired := func(d time.Duration) bool {
		select {
		case <-a.C():
			return true
		case <-time.After(d):
			return false
		}
	}
	if fired(30 * time.Millisecond) {
		t.Fatal("a new alarm fired")
	}
	a.Reset(20 * time.Millisecond)
	if !fired(5 * time.Second) {
		t.Fatal("the alarm did not fire")
	}
	if l, _ := wrote(); l != "cmt_node 3000000000" {
		t.Errorf("the alarm wrote %q: the phone would sleep again before anybody acts", l)
	}
	a.Reset(time.Hour)
	a.Reset(20 * time.Millisecond) // moved
	if !fired(5 * time.Second) {
		t.Fatal("the moved alarm did not fire")
	}
	a.Reset(time.Millisecond)
	time.Sleep(50 * time.Millisecond) // fired, nobody took it
	a.Reset(time.Hour)
	if fired(30 * time.Millisecond) {
		t.Fatal("an alarm that was set anew fired for the time before")
	}
	a.Stop()
	a.Stop()
}

// A phone that refuses is said once, and the node goes on.
func TestAPhoneThatRefuses(t *testing.T) {
	var out strings.Builder
	p := &Phone{lock: filepath.Join(t.TempDir(), "none"), unlock: "/nonexistent/x", clock: unix.CLOCK_BOOTTIME, log: slog.New(slog.NewTextHandler(&out, nil))}
	p.Hold(time.Second)()
	p.Touch(time.Second)
	if n := strings.Count(out.String(), "cannot keep the phone awake"); n != 1 {
		t.Fatalf("said %d times: %s", n, out.String())
	}
	if p.Asleep() < 0 {
		t.Fatal("asleep for less than nothing")
	}
}
