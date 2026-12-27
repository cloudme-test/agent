//go:build unix

// Package single sees to it that one agent at a time runs with a run directory,
// and tells others whether one does. The agent holds a lock on a file in that
// directory for as long as its process lives: the system lets go of it however
// the process ends, a crash, a kill or a power cut, which status.json, written by
// the agent itself, cannot tell.
package single

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"go.cloud.me/test-agent/runtime/fsutil"
)

// FileName is the file every account may ask whether an agent runs (Look). It stays in
// the run directory, unlocked, when the agent has ended, and is empty. It decides nothing:
// whoever may read a file can hold a lock for reading on it.
const FileName = "agent.lock"

// ownName is the file whose lock decides. Only the agent's own account can open it, so
// only an agent can keep another from starting.
const ownName = "agent.own.lock"

// ErrHeld: another process holds the lock.
var ErrHeld = errors.New("another cloudme-test-agent runs with the same run directory")

// Lock is held until the process ends. It is a record lock (fcntl), not one of
// flock: it belongs to the process, so it stays over an exec (PassOn) and no child
// inherits it. Closing any descriptor of the file would give it up, so the files are
// never closed.
type Lock struct{ files []*os.File }

// held keeps the garbage collector from closing the files of a Lock nobody looks at
// any more.
var held []*Lock

// Hold takes the lock of the run directory dir. While another process holds it,
// Hold calls waiting once with that process's number (0: not known) and tries
// again until wait is over or ctx ends: ErrHeld. Any other error says nothing
// about other agents: the file system may have no locks, or a rule of the system
// (SELinux, AppArmor) forbids this one. It is called at the start of the program, not
// by several goroutines.
func Hold(ctx context.Context, dir string, wait time.Duration, waiting func(pid int)) (*Lock, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, ownName)
	end := time.Now().Add(wait)
	told, tries := false, 0
	for {
		l, pid, err := take(dir, path)
		if err == nil {
			held = append(held, l)
			return l, nil
		}
		if !errors.Is(err, ErrHeld) {
			// A moment later it may be another matter: the holder has just ended, or the
			// file of another account has made way.
			if tries++; tries < 5 && errors.Is(err, errAgain) {
				time.Sleep(20 * time.Millisecond)
				continue
			}
			// The lock that decides cannot be had. The other file may know of an agent;
			// else it would go on saying that nothing runs.
			if running, _ := Look(dir); !running {
				_ = os.Remove(filepath.Join(dir, FileName))
				return nil, err
			}
			pid = 0
		}
		if !told && waiting != nil {
			waiting(pid)
		}
		told = true
		if !sleep(ctx, end) {
			return nil, ErrHeld
		}
	}
}

// errAgain: worth another try at once.
var errAgain = errors.New("the lock file has changed")

// take tries once. ErrHeld: an agent runs, pid when it is known.
func take(dir, path string) (l *Lock, pid int, err error) {
	f, err := openOwn(path)
	if err != nil {
		// The file of another account, left by a start as root, is asked about by the
		// other one. It makes way unless an agent runs.
		if !foreign(path) {
			return nil, 0, err
		}
		switch running, known := Look(dir); {
		case !known:
			return nil, 0, err
		case running:
			return nil, 0, ErrHeld
		}
		if foreign(path) { // asked again: another start may have replaced it
			if err := os.Remove(path); err != nil {
				return nil, 0, err
			}
		}
		return nil, 0, errAgain
	}
	err = setLock(f)
	if err == nil && named(f, path) {
		l = &Lock{files: []*os.File{f}}
		if s := show(dir); s != nil {
			l.files = append(l.files, s)
		}
		return l, 0, nil
	}
	if err == nil {
		f.Close() // the lock is on a file that has just been removed
		return nil, 0, errAgain
	}
	agent, pid, asked := ask(f)
	f.Close()
	switch {
	case asked == nil && agent, asked != nil && err == syscall.EAGAIN:
		return nil, pid, ErrHeld
	case err == syscall.EAGAIN:
		return nil, 0, fmt.Errorf("lock %s: %w (%w)", path, err, errAgain)
	}
	return nil, 0, fmt.Errorf("lock %s: %w", path, err) // the system refuses it
}

// openOwn opens the file that decides: a plain file of this account, which nobody else
// can open. Another name for it, which others may be able to give it, does no harm.
func openOwn(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err == nil {
		if sys, ok := st.Sys().(*syscall.Stat_t); !st.Mode().IsRegular() || !ok || int(sys.Uid) != os.Geteuid() {
			err = fmt.Errorf("%s: %w", path, fsutil.ErrNotRegular)
		} else if st.Mode().Perm() != 0o600 {
			err = f.Chmod(0o600)
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// foreign reports whether what is at path belongs to another account.
func foreign(path string) bool {
	st, err := os.Lstat(path)
	if err != nil {
		return false
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && int(sys.Uid) != os.Geteuid()
}

// named reports whether path is still the name of f.
func named(f *os.File, path string) bool {
	mine, err := f.Stat()
	if err != nil {
		return false
	}
	now, err := os.Lstat(path)
	return err == nil && os.SameFile(mine, now)
}

// show locks the file for Look. The caller holds the lock that decides, so nobody else
// does this now, and a file that is in the way is replaced: one that somebody holds a lock
// for reading on, or another account's. The new one is locked before others can open it.
// nil: no lock could be had, and there is no file, which says nothing.
func show(dir string) *os.File {
	path := filepath.Join(dir, FileName)
	for range 2 {
		f, err := fsutil.OpenAppend(path, 0o600)
		if err == nil {
			if setLock(f) == nil {
				_ = f.Chmod(0o644)
				return f
			}
			f.Close()
		}
		_ = os.Remove(path)
	}
	return nil
}

// setLock takes the lock on f. EAGAIN: another process has one. Tests replace it.
var setLock = func(f *os.File) error {
	lk := syscall.Flock_t{Type: syscall.F_WRLCK}
	return syscall.FcntlFlock(f.Fd(), syscall.F_SETLK, &lk)
}

// sleep waits a moment; false: end has come, or ctx has ended.
func sleep(ctx context.Context, end time.Time) bool {
	left := time.Until(end)
	if left <= 0 {
		return false
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(min(left, 200*time.Millisecond)):
		return true
	}
}

// PassOn says whether the program that this process may become by an exec goes on
// holding the lock: also one that knows nothing of it. A nil Lock does nothing.
func (l *Lock) PassOn(on bool) {
	if l == nil {
		return
	}
	flags := unix.FD_CLOEXEC
	if on {
		flags = 0
	}
	for _, f := range l.files {
		_, _ = unix.FcntlInt(f.Fd(), unix.F_SETFD, flags)
	}
}

// Look reports whether an agent runs with the run directory dir. known is false
// when that cannot be told: there is no lock file, because the agent that runs or
// ran is older than the lock, or it cannot be read. Look changes nothing and needs
// only the right to read the file.
func Look(dir string) (running, known bool) {
	f, err := os.OpenFile(filepath.Join(dir, FileName), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false, false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || st.Mode()&fs.ModeType != 0 {
		return false, false
	}
	running, _, err = ask(f)
	return running, err == nil
}

// ask asks who holds the lock on f. A process is not told of its own.
func ask(f *os.File) (held bool, pid int, err error) {
	lk := syscall.Flock_t{Type: syscall.F_RDLCK}
	if err := syscall.FcntlFlock(f.Fd(), syscall.F_GETLK, &lk); err != nil {
		return false, 0, err
	}
	return lk.Type != syscall.F_UNLCK, int(max(lk.Pid, 0)), nil
}
