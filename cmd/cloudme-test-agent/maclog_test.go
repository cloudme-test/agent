package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// An unknown state of the clock is said to be unknown, never fine; and one that is
// not kept only when it still is not after a while.
func TestLogClock(t *testing.T) {
	refused := errors.New("refused")
	for _, c := range []struct {
		name  string
		first bool
		err   error
		later bool
		want  string
		asked int
	}{
		{"kept", true, nil, true, "level=INFO msg=\"the system keeps the clock right\"", 1},
		{"not kept", false, nil, false, "level=WARN msg=\"the system does not keep the clock right", 2},
		{"just started", false, nil, true, "level=INFO msg=\"the system keeps the clock right\"", 2},
		{"unknown", true, refused, true, "level=WARN msg=\"it is not known", 1},
	} {
		var b bytes.Buffer
		asked := 0
		start := time.Now()
		logClock(t.Context(), slog.New(slog.NewTextHandler(&b, nil)), func() (bool, error) {
			if asked++; asked > 1 {
				return c.later, c.err
			}
			return c.first, c.err
		}, 50*time.Millisecond)
		if !strings.Contains(b.String(), c.want) || strings.Count(b.String(), "\n") != 1 || asked != c.asked {
			t.Errorf("%s: asked %d times, %q, want %q", c.name, asked, b.String(), c.want)
		}
		if waited := time.Since(start) >= 50*time.Millisecond; waited != (c.asked > 1) {
			t.Errorf("%s: waited %v", c.name, waited)
		}
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	var b bytes.Buffer
	logClock(ctx, slog.New(slog.NewTextHandler(&b, nil)), func() (bool, error) { return false, nil }, time.Hour)
	if b.Len() > 0 {
		t.Errorf("told to stop: %q", b.String())
	}
}
