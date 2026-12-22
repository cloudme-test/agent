//go:build unix

package agent_test

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/runtime/agent"
)

// `cloudme-test-agent status` reads /tmp/cloudme-test/status.json, which on
// OpenWrt and Merlin sits in the shared /tmp, as whoever runs it (often root).
// A symlink at that path is not followed, a FIFO does not make it hang, and an
// oversized file is not read into memory.
func TestReadStatusOnlyReadsASmallRegularFile(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "status.json")
	if err := agent.WriteStatus(good, agent.Status{Version: "v1.0.0", Phase: "connected", Connected: true}); err != nil {
		t.Fatal(err)
	}
	if st, err := agent.ReadStatus(good); err != nil || !st.Connected || st.Version != "v1.0.0" {
		t.Fatalf("ReadStatus = %+v, %v", st, err)
	}
	read := func(t *testing.T, p string) error {
		t.Helper()
		ch := make(chan error, 1)
		go func() { _, err := agent.ReadStatus(p); ch <- err }()
		select {
		case err := <-ch:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("ReadStatus hangs")
			return nil
		}
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	if err := read(t, link); err == nil {
		t.Error("a symlinked status file was read")
	}
	fifo := filepath.Join(dir, "fifo.json")
	if err := syscall.Mkfifo(fifo, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := read(t, fifo); err == nil {
		t.Error("a FIFO was read as the status file")
	}
	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, []byte(`{"version":"`+strings.Repeat("v", 4<<20)+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := read(t, big); err == nil {
		t.Error("a 4 MiB status file was read")
	}
}
