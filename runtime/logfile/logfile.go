// Package logfile is a size-capped log file with one rotation. Routers point it
// at /tmp so logs never wear out the flash.
package logfile

import (
	"os"
	"path/filepath"
	"sync"

	"go.cloud.me/test-agent/runtime/fsutil"
)

// Writer appends to path and rotates to path+".1" when max would be exceeded.
type Writer struct {
	mu   sync.Mutex
	path string
	max  int64
	f    *os.File
	size int64
}

// Open opens (creating directories as needed) path for appending.
func Open(path string, max int64) (*Writer, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	w := &Writer{path: path, max: max}
	return w, w.open()
}

// open opens the log path for appending. On routers it is in the shared /tmp: a
// symlink there is not followed, a FIFO does not block, and only a regular file
// of the agent's own with one link is used (fsutil.OpenAppend). A rotation
// reopens the path the same way.
func (w *Writer) open() error {
	f, err := fsutil.OpenAppend(w.path, 0o644)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	w.f, w.size = f, st.Size()
	return nil
}

func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f != nil && w.size+int64(len(p)) > w.max && w.size > 0 {
		_ = w.f.Close()
		w.f, w.size = nil, 0
		_ = os.Rename(w.path, w.path+".1")
	}
	// Opened at the start, after a rotation, and again with every line while it
	// can not be (a full /tmp, no file left to open): the log goes on as soon as
	// it can, and the rotation is not repeated.
	if w.f == nil {
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

// Close closes the file.
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	return w.f.Close()
}
