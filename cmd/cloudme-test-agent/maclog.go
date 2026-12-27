package main

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"runtime"
	"time"

	"go.cloud.me/test-agent/runtime/logfile"
)

// onMac: a build for macOS. A constant, so the other builds do not carry what
// only it uses.
const onMac = runtime.GOOS == "darwin"

// maxLogBytes caps the log file; one rotation comes on top.
const maxLogBytes = 512 << 10

// crashLogName is the file for the trace of a crash, beside the log file.
const crashLogName = "crash.log"

// openMacLog opens the log file before anything is logged, and has the Go runtime
// write the trace of a crash into crash.log beside it. launchd gives a service no
// place for its stderr, so without the two what the launcher decides, a bad
// setting and the reason of a crash would be seen nowhere. The writer is nil when
// the file cannot be opened; out is what to log to in any case.
func openMacLog(path string, stderr io.Writer) (w *logfile.Writer, out io.Writer) {
	w, err := logfile.Open(path, maxLogBytes)
	if err != nil {
		slog.New(slog.NewTextHandler(stderr, nil)).Warn("cannot open log file", "err", err)
		return nil, stderr
	}
	out = logOutput(stderr, w)
	log := slog.New(slog.NewTextHandler(out, nil))
	crash := filepath.Join(filepath.Dir(path), crashLogName)
	switch before, err := logfile.CatchCrash(crash); {
	case err != nil:
		log.Warn("a crash will leave no trace", "err", err)
	case before:
		log.Warn("the program crashed before; the trace is kept", "file", crash+".1")
	}
	return w, out
}

// clockWait is how long after its start the agent asks once more whether the system
// keeps the clock right.
const clockWait = 15 * time.Minute

// logClock says once whether the system keeps this Mac's clock right. The agent
// measures with a clock of its own; the time of day decides whether a certificate
// is valid. The center is not told: hello has no field for it.
//
// After the Mac has started, its time service first needs a network, while the agent
// is there already. So a clock nobody has corrected yet is no news before wait is
// over. It returns early when ctx ends.
func logClock(ctx context.Context, log *slog.Logger, kept func() (bool, error), wait time.Duration) {
	ok, err := kept()
	if err == nil && !ok {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		ok, err = kept()
	}
	switch {
	case err != nil:
		log.Warn("it is not known whether the system keeps the clock right", "err", err)
	case !ok:
		log.Warn("the system does not keep the clock right; TLS fails when it is far off " +
			"(System Settings, General, Date & Time: set the time automatically)")
	default:
		log.Info("the system keeps the clock right")
	}
}
