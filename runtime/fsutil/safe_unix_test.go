//go:build unix

package fsutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// A file renamed over between ReadRegular's open and its one-link check has no
// link left. It is the whole file the path named when it was opened: ReadRegular
// reads it instead of failing (`status.json` once read as all zero while the
// agent rewrote it every 50 ms).
func TestReadRegularReadsAFileReplacedAfterTheOpen(t *testing.T) {
	p := filepath.Join(t.TempDir(), "status.json")
	if err := WriteFileAtomic(p, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := readRegular(p, 1<<10, func() {
		if err := WriteFileAtomic(p, []byte("two"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	if err != nil || string(b) != "one" {
		t.Fatalf("read %q, %v; want the file that was opened", b, err)
	}
	if b, err := ReadRegular(p, 1<<10); err != nil || string(b) != "two" {
		t.Fatalf("next read %q, %v; want the file that replaced it", b, err)
	}

	// The one-link check itself is unchanged: a second hard link is refused.
	if err := os.Link(p, p+".2"); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRegular(p, 1<<10); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("a file with two links: %v, want ErrNotRegular", err)
	}
}

// OpenAppend still refuses a file without a link: what it appended would be
// lost.
func TestOpenAppendRefusesAFileWithoutALink(t *testing.T) {
	p := filepath.Join(t.TempDir(), "agent.log")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := checkOwnRegular(f, true); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("append to a removed file: %v, want ErrNotRegular", err)
	}
}

// The race itself, as `cloudme-test-agent status` and the agent's tests meet
// it: reads while the file is replaced over and over never fail.
func TestReadRegularWhileTheFileIsReplaced(t *testing.T) {
	p := filepath.Join(t.TempDir(), "status.json")
	if err := WriteFileAtomic(p, []byte(`{"n":0}`), 0o644); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	writes := 0
	go func() {
		defer wg.Done()
		for i := 1; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if err := WriteFileAtomic(p, fmt.Appendf(nil, `{"n":%d}`, i), 0o644); err != nil {
				t.Error(err)
				return
			}
			writes++
		}
	}()
	reads, failed := 0, 0
	var first error
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); reads++ {
		if _, err := ReadRegular(p, 1<<10); err != nil {
			if failed++; first == nil {
				first = err
			}
		}
	}
	close(stop)
	wg.Wait()
	t.Logf("%d reads during %d replacements", reads, writes)
	if failed > 0 {
		t.Fatalf("%d of %d reads failed while the file was replaced, the first with: %v", failed, reads, first)
	}
}
