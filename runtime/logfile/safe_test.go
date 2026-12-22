//go:build unix

package logfile

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// openWithin runs Open in the background: opening a FIFO for writing blocks
// until a reader appears, and the test must not hang on that.
func openWithin(t *testing.T, path string) (*Writer, error) {
	t.Helper()
	type res struct {
		w   *Writer
		err error
	}
	ch := make(chan res, 1)
	go func() { w, err := Open(path, 1<<10); ch <- res{w, err} }()
	select {
	case r := <-ch:
		return r.w, r.err
	case <-time.After(5 * time.Second):
		t.Fatal("Open hangs")
		return nil, nil
	}
}

// On OpenWrt and Merlin the log lives in /tmp/cloudme-test, and on Merlin the
// agent is root. Another local user who gets to put something at the log's path
// must not make the agent write elsewhere: a symlink is not followed, a FIFO or
// device is refused without blocking, and a file with a second hard link is
// refused. A rotation reopens the path with the same rules (the same open
// function).
func TestOpenRefusesWhatIsNotItsOwnRegularFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "precious")
	if err := os.WriteFile(target, []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Run("symlink", func(t *testing.T) {
		p := filepath.Join(dir, "link.log")
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
		if w, err := openWithin(t, p); err == nil {
			_, _ = w.Write([]byte("x\n"))
			_ = w.Close()
			t.Fatal("a symlinked log path was opened")
		}
	})
	t.Run("fifo", func(t *testing.T) {
		p := filepath.Join(dir, "fifo.log")
		if err := syscall.Mkfifo(p, 0o666); err != nil {
			t.Fatal(err)
		}
		if w, err := openWithin(t, p); err == nil {
			_ = w.Close()
			t.Fatal("a FIFO was opened as the log")
		}
	})
	t.Run("hard link", func(t *testing.T) {
		p := filepath.Join(dir, "hard.log")
		if err := os.Link(target, p); err != nil {
			t.Fatal(err)
		}
		if w, err := openWithin(t, p); err == nil {
			_, _ = w.Write([]byte("x\n"))
			_ = w.Close()
			t.Fatal("a log path with a second hard link was opened")
		}
	})
	if b, _ := os.ReadFile(target); string(b) != "keep\n" {
		t.Fatalf("the file behind a link was written: %q", b)
	}
}

// A regular log file of the agent's own is reopened and appended to as before.
func TestOpenAppendsToItsOwnFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "agent.log")
	if err := os.WriteFile(p, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w, err := openWithin(t, p)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("new\n"))
	_ = w.Close()
	if b, _ := os.ReadFile(p); string(b) != "old\nnew\n" {
		t.Fatalf("log = %q", b)
	}
}
