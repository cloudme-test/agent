package main

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// An unknown state of the clock is said to be unknown, never fine.
func TestLogClock(t *testing.T) {
	for _, c := range []struct {
		kept bool
		err  error
		want string
	}{
		{true, nil, "level=INFO msg=\"the system keeps the clock right\""},
		{false, nil, "level=WARN msg=\"the system does not keep the clock right"},
		{true, errors.New("refused"), "level=WARN msg=\"it is not known"},
	} {
		var b bytes.Buffer
		logClock(slog.New(slog.NewTextHandler(&b, nil)), func() (bool, error) { return c.kept, c.err })
		if !strings.Contains(b.String(), c.want) || strings.Count(b.String(), "\n") != 1 {
			t.Errorf("%v, %v: %q, want %q", c.kept, c.err, b.String(), c.want)
		}
	}
}
