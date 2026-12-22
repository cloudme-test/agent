//go:build unix

package dnsprobe

import (
	"net/netip"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestSystemResolverSkipsFIFO: a local user can mkfifo a resolver path under
// /tmp, and opening a FIFO for reading blocks until someone writes to it. The
// file is opened non-blocking, found not to be a regular file and skipped, so
// the next path is used at once and the agent does not hang.
func TestSystemResolverSkipsFIFO(t *testing.T) {
	dir := tmpResolvDir(t)
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	good := resolvFile(t, dir, "good", "nameserver 202.96.128.86\n", 0o644)
	ResolvConfPaths = []string{fifo, good}
	type result struct {
		ap  netip.AddrPort
		err error
	}
	done := make(chan result, 1)
	go func() {
		ap, err := SystemResolver()
		done <- result{ap, err}
	}()
	select {
	case r := <-done:
		if r.err != nil || r.ap != netip.MustParseAddrPort("202.96.128.86:53") {
			t.Fatalf("FIFO must be skipped: got %v, %v", r.ap, r.err)
		}
	case <-time.After(3 * time.Second):
		// Let the stuck open return (a writer end releases it) so the test
		// process does not keep a goroutine in the kernel.
		if w, err := os.OpenFile(fifo, os.O_RDWR, 0); err == nil {
			w.Close()
		}
		t.Fatal("SystemResolver hangs on a FIFO")
	}
	// A FIFO alone: no resolver, and no hang either.
	ResolvConfPaths = []string{fifo}
	go func() {
		ap, err := SystemResolver()
		done <- result{ap, err}
	}()
	select {
	case r := <-done:
		if r.err == nil {
			t.Fatalf("FIFO alone gave a resolver: %v", r.ap)
		}
	case <-time.After(3 * time.Second):
		if w, err := os.OpenFile(fifo, os.O_RDWR, 0); err == nil {
			w.Close()
		}
		t.Fatal("SystemResolver hangs on a FIFO")
	}
}
