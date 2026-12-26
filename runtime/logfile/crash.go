package logfile

import (
	"os"
	"path/filepath"
	"runtime/debug"

	"go.cloud.me/test-agent/runtime/fsutil"
)

// CatchCrash has the Go runtime write what it says when the program crashes (an
// unrecovered panic, a fatal error) into the file at path too. A trace that an
// earlier run left there is moved to path+".1" first, and before says so. The
// file is opened like a log file: nobody else's, no symlink, no FIFO. Only its
// owner can read it: a trace may carry the text of a panic.
func CatchCrash(path string) (before bool, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
		if err := os.Rename(path, path+".1"); err != nil {
			return false, err
		}
		before = true
	}
	f, err := fsutil.OpenAppend(path, 0o600)
	if err != nil {
		return before, err
	}
	defer f.Close() // the runtime keeps a descriptor of its own
	return before, debug.SetCrashOutput(f, debug.CrashOptions{})
}
