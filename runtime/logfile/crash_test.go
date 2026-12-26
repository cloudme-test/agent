//go:build unix

package logfile

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// crashEnv names the file for the trace in the process TestCatchCrash lets crash.
const crashEnv = "CMT_TEST_CRASH_LOG"

// The trace of a crash is in the file, the one before in path.1, and neither is
// written through somebody's symlink.
func TestCatchCrash(t *testing.T) {
	if path := os.Getenv(crashEnv); path != "" { // the process that crashes, started below
		if _, err := CatchCrash(path); err != nil {
			t.Fatal(err)
		}
		go func() { panic("the reason of the crash") }()
		select {}
	}
	path := filepath.Join(t.TempDir(), "log", "crash.log")
	run := func() {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestCatchCrash$")
		cmd.Env = append(os.Environ(), crashEnv+"="+path)
		if err := cmd.Run(); err == nil {
			t.Fatal("the helper did not crash")
		}
	}
	run()
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), "the reason of the crash") || !strings.Contains(string(b), "crash_test.go") {
		t.Fatalf("trace %q, %v", b, err)
	}
	if before, err := CatchCrash(path); err != nil || !before {
		t.Fatalf("the trace of the run before: %v, %v", before, err)
	}
	if kept, err := os.ReadFile(path + ".1"); err != nil || string(kept) != string(b) {
		t.Errorf("kept %q, %v", kept, err)
	}
	if before, err := CatchCrash(path); err != nil || before {
		t.Errorf("a start after a good run: %v, %v", before, err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Errorf("a good run took the trace away: %v", err)
	}

	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "crash.log")
	if err := os.Symlink(victim, link); err != nil {
		t.Fatal(err)
	}
	if _, err := CatchCrash(link); err == nil {
		t.Error("a symlink was followed")
	}
	if b, err := os.ReadFile(victim); err != nil || string(b) != "mine\n" {
		t.Errorf("the file behind the link: %q, %v", b, err)
	}
}
