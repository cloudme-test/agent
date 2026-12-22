//go:build unix

package fsutil

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// ErrNotRegular is returned for a path that is not a plain file of the agent's
// own: a symlink, a FIFO, a device, a directory, a file with a second hard link
// or (for OpenAppend) a file owned by another user.
var ErrNotRegular = errors.New("fsutil: not a regular file")

// OpenAppend opens path for appending, creating it with perm, without
// following a symlink at path and without blocking on a FIFO. The result must
// be a regular file with one link, owned by the effective user. The agent puts
// files into /tmp/cloudme-test on routers, where another local user may have
// put something at the path first.
func OpenAppend(path string, perm os.FileMode) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, perm)
	if err != nil {
		return nil, err
	}
	if err := checkOwnRegular(f, true); err != nil {
		f.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

// ReadRegular reads path, at most max bytes, without following a symlink and
// without blocking on a FIFO. A path that is not a regular file, a file with
// a second hard link, or one that holds more than max bytes is an error; the
// owner is not checked.
//
// A file without any link is read. The files read here are replaced with
// WriteFileAtomic (status.json every few seconds), and the file a reader opened
// just as it was renamed over has no link left: the reader still holds the
// whole file the path named a moment ago. Refusing it made such readers fail
// at random, and opening the path again is no cure: in a CI container four
// opens in a row still found a file without a link. Zero links cannot make it
// someone else's file: that keeps a name, and so a link, of its own.
func ReadRegular(path string, max int64) ([]byte, error) {
	return readRegular(path, max, nil)
}

// readRegular is ReadRegular; afterOpen, when set, runs between the open and
// the check (a test replaces the file there).
func readRegular(path string, max int64, afterOpen func()) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if afterOpen != nil {
		afterOpen()
	}
	if err := checkOwnRegular(f, false); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s: larger than %d bytes", path, max)
	}
	return b, nil
}

// checkOwnRegular checks the file f: regular, and one link. own is OpenAppend's
// check: also owned by the effective user, and a file without a link (removed
// or renamed over since the open: what is appended to it is lost) is refused
// too. For a read, a file without a link is fine (see ReadRegular).
func checkOwnRegular(f *os.File, own bool) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return ErrNotRegular
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		if sys.Nlink > 1 || own && (sys.Nlink == 0 || int(sys.Uid) != os.Geteuid()) {
			return ErrNotRegular
		}
	}
	return nil
}
