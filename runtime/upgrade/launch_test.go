//go:build unix

package upgrade

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

// helperEnv makes TestLaunchHelper act as `cloudme-test-agent run` in a
// subprocess: Launch execs, so it must not run inside the test process itself.
const helperEnv = "CMT_TEST_LAUNCH_DIR"

func TestLaunchHelper(t *testing.T) {
	dir := os.Getenv(helperEnv)
	if dir == "" {
		t.Skip("subprocess helper of TestLaunchExecsTheCurrentBinary")
	}
	err := Launch(dir, "", proto.PlatformLinux, Binary{Version: "v1.0.0", Path: "/usr/bin/cloudme-test-agent"}, []string{"agent", "run", "--x=1"}, now, discard)
	fmt.Fprintln(os.Stderr, "Launch returned:", err)
	os.Exit(3)
}

func TestLaunchExecsTheCurrentBinary(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, BinaryPrefix+"v2.0.0")
	body := "#!/bin/sh\n" +
		"printf 'argv0=%s\\n' \"$0\"\n" +
		"printf 'args=%s\\n' \"$*\"\n" +
		"printf 'launched=%s\\n' \"$CMT_LAUNCHED\"\n" +
		"printf 'count=%s\\n' \"$(env | grep -c '^CMT_LAUNCHED=')\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	st := State{Format: 1,
		Current: &Binary{Version: "v2.0.0", Path: script},
		Pending: &Pending{Version: "v2.0.0", FromVersion: "v1.0.0", DeadlineUnixMs: now.Add(time.Minute).UnixMilli()}}
	if err := SaveState(dir, st); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestLaunchHelper$")
	// A stale CMT_LAUNCHED of the parent must be replaced, not duplicated.
	cmd.Env = append(os.Environ(), helperEnv+"="+dir, EnvLaunched+"=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helper: %v\nstdout: %s\nstderr: %s", err, stdout.String(), stderr.String())
	}
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		k, v, _ := strings.Cut(line, "=")
		got[k] = v
	}
	if got["argv0"] != script || got["args"] != "run --x=1" || got["launched"] != "1" || got["count"] != "1" {
		t.Fatalf("exec result %v\nstdout: %s\nstderr: %s", got, stdout.String(), stderr.String())
	}
	saved, err := LoadState(dir)
	if err != nil || saved.Pending == nil || saved.Pending.Starts != 1 {
		t.Fatalf("starts must be recorded before the exec: %+v %v", saved, err)
	}
}

func TestLaunchEnv(t *testing.T) {
	got := launchEnv([]string{"A=1", "CMT_LAUNCHED=0", "B=2", "CMT_LAUNCHED=", "CMT_LAUNCHEDX=keep"})
	want := []string{"A=1", "B=2", "CMT_LAUNCHEDX=keep", "CMT_LAUNCHED=1"}
	if !slices.Equal(got, want) {
		t.Fatalf("launchEnv = %q, want %q", got, want)
	}
}

// With no arguments there is nothing to pass on; the exec must not panic.
func TestLaunchWithoutArgsDoesNotPanic(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, BinaryPrefix+"v2.0.0")
	if err := os.WriteFile(bad, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SaveState(dir, State{Format: 1, Current: &Binary{Version: "v2.0.0", Path: bad}}); err != nil {
		t.Fatal(err)
	}
	if err := Launch(dir, "", proto.PlatformLinux, Binary{Version: "v1.0.0", Path: "/x"}, nil, now, discard); err == nil {
		t.Fatal("exec of a non-executable file succeeded")
	}
}

func TestLaunchLogsOnlyNewRollbacks(t *testing.T) {
	self := Binary{Version: "v1.0.0", Path: "/usr/bin/cloudme-test-agent"}
	const marker = "rolled back by the launcher"
	old := &proto.UpgradeReport{FromVersion: "v1.0.0", ToVersion: "v1.1.0", Outcome: proto.UpgradeRolledBack, Reason: "no_welcome", AtUnixMs: 1}

	run := func(st State) string {
		dir := t.TempDir()
		if err := SaveState(dir, st); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		log := slog.New(slog.NewTextHandler(&buf, nil))
		// The current binary does not exist, so nothing is exec'd.
		if err := Launch(dir, "", proto.PlatformLinux, self, []string{"agent", "run"}, now, log); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}

	// A report left from an earlier rollback, not yet delivered to the center:
	// the state is changed (the missing binary is cleared) but nothing rolled back now.
	stale := run(State{Format: 1, Report: old, Current: &Binary{Version: "v2.0.0", Path: "/nonexistent/cloudme-test-agent-v2.0.0"}})
	if strings.Contains(stale, marker) {
		t.Fatalf("logged an old report as a new rollback: %s", stale)
	}

	// A rollback decided by this launch is logged. The binary exists so the
	// crash-loop rule applies, and the previous version is the package program.
	dir := t.TempDir()
	cur := filepath.Join(dir, BinaryPrefix+"v2.0.0")
	if err := os.WriteFile(cur, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	prev := self
	if err := SaveState(dir, State{Format: 1, Report: old, Previous: &prev,
		Current: &Binary{Version: "v2.0.0", Path: cur},
		Pending: &Pending{Version: "v2.0.0", FromVersion: "v1.0.0", DeadlineUnixMs: now.Add(time.Minute).UnixMilli(), Starts: MaxStarts}}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := Launch(dir, "", proto.PlatformLinux, self, []string{"agent", "run"}, now, slog.New(slog.NewTextHandler(&buf, nil))); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), marker) || !strings.Contains(buf.String(), "crash_loop") {
		t.Fatalf("rollback not logged: %s", buf.String())
	}
}

// A rollback decided by the launcher (crash loop or health deadline) undoes an
// UNCONFIRMED upgrade, so an existing pin file names the good version that runs
// again and stays; it is removed only when it names the version being rolled
// back. A launch that rolls nothing back leaves it alone, and a missing or
// unparsable pin file is no error.
func TestLauncherRollbackTouchesThePinFileOnlyWhenItNamesTheRolledBackVersion(t *testing.T) {
	self := Binary{Version: "v1.0.0", Path: "/usr/bin/cloudme-test-agent"}
	// setup stores an unconfirmed v2.0.0 (Pending p), a pin file with pinContent
	// and a file beside it.
	setup := func(t *testing.T, p Pending, pinContent string) (dir, pin, keep string) {
		dir = t.TempDir()
		cur := filepath.Join(dir, BinaryPrefix+"v2.0.0")
		if err := os.WriteFile(cur, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
		prev := self
		if err := SaveState(dir, State{Format: 1, Previous: &prev, Current: &Binary{Version: "v2.0.0", Path: cur}, Pending: &p}); err != nil {
			t.Fatal(err)
		}
		etc := t.TempDir()
		pin, keep = filepath.Join(etc, "pin"), filepath.Join(etc, "other")
		if err := os.WriteFile(pin, []byte(pinContent), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(keep, []byte("VERSION=v2.0.0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir, pin, keep
	}
	pending := map[string]Pending{
		"crash_loop":     {Version: "v2.0.0", FromVersion: "v1.0.0", DeadlineUnixMs: now.Add(time.Minute).UnixMilli(), Starts: MaxStarts},
		"health_timeout": {Version: "v2.0.0", FromVersion: "v1.0.0", DeadlineUnixMs: now.Add(-time.Hour).UnixMilli()},
	}
	const goodPin = "VERSION=v1.0.0\nSHA256=aa\nURL=https://x/dl/v1\n"
	for reason, p := range pending {
		for _, c := range []struct {
			name, pin string
			removed   bool
		}{
			{"the pin names the rolled-back version", "VERSION=v2.0.0\nSHA256=bb\nURL=https://x/dl/v2\n", true},
			{"the pin spells the rolled-back version differently", "VERSION=2.0.0\n", true},
			{"the pin names the good version", goodPin, false},
			{"the pin has no VERSION line", "SHA256=bb\n", false},
			{"the pin is empty", "", false},
		} {
			t.Run(reason+"/"+c.name, func(t *testing.T) {
				dir, pin, keep := setup(t, p, c.pin)
				if err := Launch(dir, pin, proto.PlatformLinux, self, []string{"agent", "run"}, now, discard); err != nil {
					t.Fatal(err)
				}
				if st, _ := LoadState(dir); st.Report == nil || st.Report.Reason != reason {
					t.Fatalf("not rolled back for %s: %+v", reason, st)
				}
				got, err := os.ReadFile(pin)
				switch {
				case c.removed && err == nil:
					t.Fatalf("the pin file survived the launcher's rollback: %q", got)
				case !c.removed && (err != nil || string(got) != c.pin):
					t.Fatalf("the pin file was changed: %q, %v", got, err)
				}
				if !exists(keep) {
					t.Fatal("a file beside the pin file was removed")
				}
				// Nothing to roll back the next time; a missing pin file is no error.
				if err := Launch(dir, pin, proto.PlatformLinux, self, []string{"agent", "run"}, now, discard); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
	t.Run("no rollback", func(t *testing.T) {
		dir := t.TempDir() // empty state: an OpenWrt /tmp bin directory after a reboot
		pin := filepath.Join(t.TempDir(), "pin")
		if err := os.WriteFile(pin, []byte("VERSION=v2.0.0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := Launch(dir, pin, proto.PlatformLinux, self, []string{"agent", "run"}, now, discard); err != nil {
			t.Fatal(err)
		}
		if !exists(pin) {
			t.Fatal("a launch without a rollback removed the pin file")
		}
	})
	t.Run("no pin file", func(t *testing.T) {
		dir, pin, _ := setup(t, pending["crash_loop"], "")
		if err := os.Remove(pin); err != nil {
			t.Fatal(err)
		}
		if err := Launch(dir, pin, proto.PlatformLinux, self, []string{"agent", "run"}, now, discard); err != nil {
			t.Fatal(err)
		}
		if st, _ := LoadState(dir); st.Report == nil {
			t.Fatalf("not rolled back: %+v", st)
		}
	})
}
