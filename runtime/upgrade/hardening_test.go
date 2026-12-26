//go:build unix

package upgrade

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

// dropStateKey removes key from bin/state.json, as a state written by an
// agent that did not know the key looks.
func dropStateKey(t *testing.T, bin, key string) {
	t.Helper()
	p := filepath.Join(bin, StateFile)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	delete(m, key)
	if b, err = json.Marshal(m); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// A rollback frame is not signed, so a gateway must not be able to send a node
// back to an older version at will. It is accepted only within seven days of
// the upgrade it undoes (the window in which a release is pulled from the
// console), only to the kept previous binary (as before), and a version that
// was rolled back on request once is never rolled back on request again. A
// state written before the window existed has none: no rollback.
func TestRollbackFrameIsLimited(t *testing.T) {
	ctx := context.Background()
	rb := proto.Upgrade{Version: "v1.0.0", Rollback: true}
	stateBytes := func(f *fixture) []byte { b, _ := os.ReadFile(filepath.Join(f.bin, StateFile)); return b }
	t.Run("within the window", func(t *testing.T) {
		f, v2 := confirmedV2(t)
		f.now = f.now.Add(7*24*time.Hour - time.Minute)
		if restart, err := f.upgrader(v2).Apply(ctx, rb); err != nil || !restart {
			t.Fatalf("rollback within the window: %v %v", restart, err)
		}
	})
	t.Run("after the window", func(t *testing.T) {
		f, v2 := confirmedV2(t)
		f.now = f.now.Add(7*24*time.Hour + time.Minute)
		before := stateBytes(f)
		if restart, err := f.upgrader(v2).Apply(ctx, rb); restart || err != nil {
			t.Fatalf("rollback eight days after the upgrade: %v %v", restart, err)
		}
		if !bytes.Equal(before, stateBytes(f)) {
			t.Fatal("an ignored rollback changed the state")
		}
	})
	t.Run("once per version", func(t *testing.T) {
		f, v2 := confirmedV2(t)
		if restart, err := f.upgrader(v2).Apply(ctx, rb); err != nil || !restart {
			t.Fatalf("first rollback: %v %v", restart, err)
		}
		f.now = f.now.Add(25 * time.Hour) // the rolled-back version is no longer blocked
		st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a2"))
		again := *st.Current
		if err := f.upgrader(again).Confirm(); err != nil {
			t.Fatal(err)
		}
		if restart, err := f.upgrader(again).Apply(ctx, rb); restart || err != nil {
			t.Fatalf("the same version rolled back on request twice: %v %v", restart, err)
		}
		// A later version can still be rolled back once.
		st = f.installed(t, again, f.offer(t, "v3.0.0", []byte("v3.0.0"), "b"))
		v3 := *st.Current
		if err := f.upgrader(v3).Confirm(); err != nil {
			t.Fatal(err)
		}
		if restart, err := f.upgrader(v3).Apply(ctx, proto.Upgrade{Version: "v2.0.0", Rollback: true}); err != nil || !restart {
			t.Fatalf("rollback of another version: %v %v", restart, err)
		}
	})
	t.Run("state without a window", func(t *testing.T) {
		f, v2 := confirmedV2(t)
		dropStateKey(t, f.bin, "rollback_until_unix_ms")
		before := stateBytes(f)
		if restart, err := f.upgrader(v2).Apply(ctx, rb); restart || err != nil {
			t.Fatalf("rollback without a recorded window: %v %v", restart, err)
		}
		if !bytes.Equal(before, stateBytes(f)) {
			t.Fatal("an ignored rollback changed the state")
		}
	})
}

// An offer refused before any download (it does not verify, is for another
// channel, points elsewhere, or the build cannot upgrade) costs no disk write:
// a gateway sending one with a new version every time must neither grow the
// state's block list nor rewrite (and fsync) state.json, which on Merlin is on
// flash. The refusal is still reported, from memory, in the next hello.
func TestRefusalsBeforeTheDownloadDoNotWriteTheState(t *testing.T) {
	_, otherKey, _ := ed25519.GenerateKey(rand.Reader)
	cases := map[string]struct {
		reason string
		mk     func(f *fixture, t *testing.T, ver string) (proto.Upgrade, Options)
	}{
		"bad signature": {"bad_signature", func(f *fixture, t *testing.T, ver string) (proto.Upgrade, Options) {
			up := f.offer(t, ver, []byte(ver), "a")
			sig, _ := proto.SignUpgrade(otherKey, up, proto.PlatformLinux, proto.ArchAMD64)
			up.Signature = sig
			return up, f.options(f.self, proto.ChannelStable)
		}},
		"bad origin": {"bad_origin", func(f *fixture, t *testing.T, ver string) (proto.Upgrade, Options) {
			up := f.offer(t, ver, []byte(ver), "a")
			up.URL = "https://evil.example/dl/a" // the URL is not part of the signed message
			return up, f.options(f.self, proto.ChannelStable)
		}},
		"channel mismatch": {"channel_mismatch", func(f *fixture, t *testing.T, ver string) (proto.Upgrade, Options) {
			return f.offerOn(t, proto.ChannelBeta, ver, []byte(ver), "a"), f.options(f.self, proto.ChannelStable)
		}},
		"signed for another arch": {"bad_signature", func(f *fixture, t *testing.T, ver string) (proto.Upgrade, Options) {
			up := f.offer(t, ver, []byte(ver), "a")
			sig, _ := proto.SignUpgrade(f.priv, up, proto.PlatformLinux, proto.ArchARM64)
			up.Signature = sig
			return up, f.options(f.self, proto.ChannelStable)
		}},
		"bad origin path": {"bad_origin", func(f *fixture, t *testing.T, ver string) (proto.Upgrade, Options) {
			up := f.offer(t, ver, []byte(ver), "a")
			up.URL = f.dl.URL + "/dl/../a"
			return up, f.options(f.self, proto.ChannelStable)
		}},
		"no arch": {"no_arch", func(f *fixture, t *testing.T, ver string) (proto.Upgrade, Options) {
			o := f.options(f.self, proto.ChannelStable)
			o.Arch = ""
			return f.offer(t, ver, []byte(ver), "a"), o
		}},
		"no release key": {"no_release_key", func(f *fixture, t *testing.T, ver string) (proto.Upgrade, Options) {
			o := f.options(f.self, proto.ChannelStable)
			o.Key = nil
			return f.offer(t, ver, []byte(ver), "a"), o
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			var u *Upgrader
			var last proto.Upgrade
			for i := 0; i < 50; i++ {
				up, o := c.mk(f, t, fmt.Sprintf("v2.0.%d", i))
				if u == nil {
					u = New(o)
				}
				if restart, err := u.Apply(context.Background(), up); restart || err == nil {
					t.Fatalf("offer %d: %v %v", i, restart, err)
				}
				last = up
			}
			if _, err := os.Stat(filepath.Join(f.bin, StateFile)); err == nil {
				st, _ := LoadState(f.bin)
				t.Fatalf("state.json was written (%d blocked versions)", len(st.Blocked))
			}
			r := u.Report()
			if r == nil || r.Outcome != proto.UpgradeFailed || r.Reason != c.reason || r.ToVersion != last.Version {
				t.Fatalf("report = %+v, want the last refusal", r)
			}
			if err := u.ClearReport(r); err != nil || u.Report() != nil {
				t.Fatalf("ClearReport: %v, left %+v", err, u.Report())
			}
			if f.dl.count("/dl/a") != 0 {
				t.Fatal("a refused offer was downloaded")
			}
		})
	}
}

// The block list has a fixed size; the oldest entries go first.
func TestBlockedIsCapped(t *testing.T) {
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	var st State
	for i := 0; i < 200; i++ {
		st.Block(fmt.Sprintf("v1.0.%d", i), now, RolledBackBlock)
	}
	if len(st.Blocked) > 32 {
		t.Fatalf("%d blocked versions kept", len(st.Blocked))
	}
	if !st.IsBlocked("v1.0.199", now) {
		t.Fatal("the newest block was dropped")
	}
}

// When the launcher cannot exec the current binary (here it is not executable),
// the process goes on as the package binary; the state must not keep naming the
// broken binary, or the upgrader would skip every later offer (another binary
// is current) and the node would never upgrade again. The version is rolled
// back at once, confirmed or not, blocked like a crash loop and pruned.
func TestLaunchExecFailureRollsBackAtOnce(t *testing.T) {
	for name, pending := range map[string]bool{"unconfirmed": true, "confirmed": false} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			bad := filepath.Join(dir, BinaryPrefix+"v2.0.0")
			if err := os.WriteFile(bad, []byte("#!/bin/sh\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			self := Binary{Version: "v1.0.0", Path: "/usr/bin/cloudme-test-agent"}
			prev := self
			st := State{Format: 1, Current: &Binary{Version: "v2.0.0", Path: bad}, Previous: &prev}
			if pending {
				st.Pending = &Pending{Version: "v2.0.0", FromVersion: "v1.0.0", DeadlineUnixMs: now.Add(time.Minute).UnixMilli()}
			}
			if err := SaveState(dir, st); err != nil {
				t.Fatal(err)
			}
			if err := Launch(dir, "", proto.PlatformLinux, self, []string{"agent", "run"}, now, discard); err == nil {
				t.Fatal("exec of a non-executable file succeeded")
			}
			got, err := LoadState(dir)
			if err != nil || got.Pending != nil || got.Report == nil || got.Report.Reason != "crash_loop" ||
				got.Report.Outcome != proto.UpgradeRolledBack || got.Report.ToVersion != "v2.0.0" {
				t.Fatalf("not rolled back: %+v %v", got, err)
			}
			if got.Current != nil && got.Current.Path != self.Path {
				t.Fatalf("the state still names another binary: %+v", got.Current)
			}
			if !got.IsBlocked("v2.0.0", now.Add(23*time.Hour)) {
				t.Fatalf("the broken version is not blocked: %+v", got.Blocked)
			}
			if exists(bad) {
				t.Fatal("the broken binary was not pruned")
			}
		})
	}
}

// unsafeHelperEnv makes TestLaunchUnsafeHelper run Launch in a subprocess: if
// Launch execs, it must not replace the test process itself.
const unsafeHelperEnv = "CMT_TEST_LAUNCH_UNSAFE_DIR"

func TestLaunchUnsafeHelper(t *testing.T) {
	dir := os.Getenv(unsafeHelperEnv)
	if dir == "" {
		t.Skip("subprocess helper of TestLaunchRefusesWhatOthersCouldHaveWritten")
	}
	err := Launch(dir, "", proto.PlatformLinux, Binary{Version: "v1.0.0", Path: "/usr/bin/cloudme-test-agent"}, []string{"agent", "run"}, now, discard)
	fmt.Fprintln(os.Stderr, "Launch returned:", err)
	os.Exit(3)
}

// On OpenWrt the bin directory is /tmp/cloudme-test/bin, in the shared /tmp.
// The launcher execs a binary only if neither it nor any directory above it
// could have been written by another user: owned by root or by the agent's
// user, not writable by group or others (a sticky directory owned by root, like
// /tmp, is fine above the bin directory), the binary a regular file (not a
// symlink) inside the bin directory. state.json is read under the same rules.
// Otherwise the process goes on as itself.
func TestLaunchRefusesWhatOthersCouldHaveWritten(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	type layout struct{ bin, script, marker string }
	mk := func(t *testing.T) layout {
		root := t.TempDir()
		bin := filepath.Join(root, "run", "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(root, "ran")
		script := filepath.Join(bin, BinaryPrefix+"v2.0.0")
		if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return layout{bin, script, marker}
	}
	save := func(t *testing.T, l layout, path string) {
		if err := SaveState(l.bin, State{Format: 1, Current: &Binary{Version: "v2.0.0", Path: path}}); err != nil {
			t.Fatal(err)
		}
	}
	run := func(t *testing.T, l layout) (ran bool, out string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestLaunchUnsafeHelper$")
		cmd.Env = append(os.Environ(), unsafeHelperEnv+"="+l.bin)
		var buf bytes.Buffer
		cmd.Stdout, cmd.Stderr = &buf, &buf
		_ = cmd.Run()
		return exists(l.marker), buf.String()
	}
	// Positive control: a safe layout is exec'd.
	l := mk(t)
	save(t, l, l.script)
	if ran, out := run(t, l); !ran {
		t.Fatalf("a safe layout was not exec'd:\n%s", out)
	}
	cases := map[string]func(t *testing.T, l layout){
		"bin directory writable by others": func(t *testing.T, l layout) {
			chmod(t, l.bin, 0o777)
		},
		"bin directory writable by the group": func(t *testing.T, l layout) {
			chmod(t, l.bin, 0o775)
		},
		"parent writable by others": func(t *testing.T, l layout) {
			chmod(t, filepath.Dir(l.bin), 0o777)
		},
		"binary writable by others": func(t *testing.T, l layout) {
			chmod(t, l.script, 0o777)
		},
		"binary is a symlink": func(t *testing.T, l layout) {
			real := filepath.Join(filepath.Dir(l.bin), "real-agent")
			if err := os.Rename(l.script, real); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, l.script); err != nil {
				t.Fatal(err)
			}
		},
		"binary outside the bin directory": func(t *testing.T, l layout) {
			out := filepath.Join(filepath.Dir(l.bin), BinaryPrefix+"v2.0.0")
			if err := os.Rename(l.script, out); err != nil {
				t.Fatal(err)
			}
			save(t, l, out)
		},
		"state.json writable by others": func(t *testing.T, l layout) {
			chmod(t, filepath.Join(l.bin, StateFile), 0o666)
		},
		"bin directory of another user": func(t *testing.T, l layout) {
			if os.Geteuid() != 0 && runtime.GOOS == "darwin" {
				t.Skip("needs root to give the directory away: on a Mac this case runs in a virtual machine only")
			}
			if os.Geteuid() != 0 {
				t.Fatal("needs root to give the directory away: the tests run as root (the CI containers)")
			}
			if err := os.Chown(l.bin, 65534, 65534); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			l := mk(t)
			save(t, l, l.script)
			spoil(t, l)
			if ran, out := run(t, l); ran {
				t.Fatalf("exec'd anyway:\n%s", out)
			} else if !strings.Contains(out, "Launch returned: <nil>") {
				t.Fatalf("Launch must go on as itself:\n%s", out)
			}
		})
	}
}

func chmod(t *testing.T, p string, m os.FileMode) {
	t.Helper()
	if err := os.Chmod(p, m); err != nil {
		t.Fatal(err)
	}
}

// The upgrader does not install into a bin directory that others could write to
// (the launcher would refuse to start the binary, and the binary could be
// swapped between the check and the start). The offer fails before the download
// and nothing is written there.
func TestApplyRefusesAnUnsafeBinDir(t *testing.T) {
	f := newFixture(t)
	if err := os.MkdirAll(f.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	chmod(t, f.bin, 0o777)
	u := f.upgrader(f.self)
	if restart, err := u.Apply(context.Background(), f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")); restart || err == nil {
		t.Fatalf("Apply into a world-writable bin directory: %v %v", restart, err)
	}
	if n := f.dl.count("/dl/a"); n != 0 {
		t.Fatalf("downloaded %d times", n)
	}
	if entries, _ := os.ReadDir(f.bin); len(entries) != 0 {
		t.Fatalf("files written into the unsafe directory: %v", entries)
	}
	if r := u.Report(); r == nil || r.Reason != "unsafe_bin_dir" {
		t.Fatalf("report = %+v", r)
	}
}

// The download URL is not part of the signed message, so a download that fails
// blocks that version from that URL only: a compromised gateway sending a
// release with a wrong URL must not keep the release off the node. The block is
// in state.json (it survives a restart) and carries the URL.
func TestDownloadFailureBlocksTheURLNotTheVersion(t *testing.T) {
	f := newFixture(t)
	good := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
	bad := good
	bad.URL = f.dl.URL + "/dl/missing"
	u := f.upgrader(f.self)
	if restart, err := u.Apply(context.Background(), bad); restart || err == nil {
		t.Fatalf("download of a missing file: %v %v", restart, err)
	}
	st, _ := LoadState(f.bin)
	if len(st.Blocked) != 1 || st.Blocked[0].URL != bad.URL {
		t.Fatalf("blocked = %+v, want the version from the failing URL", st.Blocked)
	}
	if restart, err := f.upgrader(f.self).Apply(context.Background(), bad); restart || err != nil || f.dl.count("/dl/missing") != 1 {
		t.Fatalf("the failing URL was tried again within the hour (after a restart): %v %v", restart, err)
	}
	if restart, err := u.Apply(context.Background(), good); err != nil || !restart {
		t.Fatalf("the same version from the right URL: %v %v", restart, err)
	}
}

// With the resource limits of a router in mind: a gateway could send one signed
// release with a new wrong URL every time and make the node download (and write
// state.json) without end. Offers of the gateway get at most three failing URLs
// per version and hour; after that they are turned down without a download. The
// center's own offer (bootstrap, over HTTPS) is not limited: the release still
// reaches the node.
func TestGatewayOffersWithWrongURLsAreLimited(t *testing.T) {
	f := newFixture(t)
	good := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
	u := f.upgrader(f.self)
	for i := 0; i < 6; i++ {
		bad := good
		bad.URL = fmt.Sprintf("%s/dl/missing%d", f.dl.URL, i)
		_, _ = u.Apply(context.Background(), bad)
	}
	tried := 0
	for i := 0; i < 6; i++ {
		tried += f.dl.count(fmt.Sprintf("/dl/missing%d", i))
	}
	if tried != 3 {
		t.Fatalf("%d wrong URLs downloaded, want 3", tried)
	}
	if st, _ := LoadState(f.bin); len(st.Blocked) != 3 {
		t.Fatalf("%d blocks written, want 3", len(st.Blocked))
	}
	if restart, err := u.Apply(context.Background(), good); restart || err != nil || f.dl.count("/dl/a") != 0 {
		t.Fatalf("a gateway offer past the limit was downloaded: %v %v", restart, err)
	}
	if restart, err := u.ApplyFromCenter(context.Background(), good); err != nil || !restart {
		t.Fatalf("the center's offer: %v %v", restart, err)
	}
}

// The bin directory check comes before skipLocked and goes through refuse: when
// the directory became unsafe after an install, the launcher keeps running the
// old binary while the state names the new one, and every later offer would be
// skipped without a word. Now each is refused, reported in status.json and the
// next hello, without a download.
func TestUnsafeBinDirIsReportedEvenWhenAnotherBinaryIsCurrent(t *testing.T) {
	f := newFixture(t)
	st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")) // the launcher would start it
	if st.Current == nil || !exists(st.Current.Path) {
		t.Fatalf("state = %+v", st)
	}
	chmod(t, f.bin, 0o777)
	u := f.upgrader(f.self) // still the package binary: the launcher refused the directory
	if restart, err := u.Apply(context.Background(), f.offer(t, "v3.0.0", []byte("v3.0.0"), "b")); restart || err == nil {
		t.Fatalf("Apply with an unsafe bin directory: %v %v", restart, err)
	}
	if r := u.Report(); r == nil || r.Reason != "unsafe_bin_dir" || r.ToVersion != "v3.0.0" {
		t.Fatalf("report = %+v", r)
	}
	if n := f.dl.count("/dl/b"); n != 0 {
		t.Fatalf("downloaded %d times", n)
	}
}

// A rollback frame needs a clock the agent can trust (not before
// sysinfo.MinPlausible): a router that booted at 1970 and reaches a gateway
// over IP-direct (no certificate dates) would otherwise always be inside the
// window.
func TestRollbackFrameNeedsAPlausibleClock(t *testing.T) {
	f, v2 := confirmedV2(t)
	f.now = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	before, _ := os.ReadFile(filepath.Join(f.bin, StateFile))
	if restart, err := f.upgrader(v2).Apply(context.Background(), proto.Upgrade{Version: "v1.0.0", Rollback: true}); restart || err != nil {
		t.Fatalf("rollback with the clock at 2020: %v %v", restart, err)
	}
	if after, _ := os.ReadFile(filepath.Join(f.bin, StateFile)); !bytes.Equal(before, after) {
		t.Fatal("an ignored rollback changed the state")
	}
}

// Creating the bin directory comes before the signature is checked, so its
// failure goes through refuse like the other refusals before a download:
// reported from memory, nothing blocked.
func TestBinDirCreationFailureIsRefused(t *testing.T) {
	f := newFixture(t)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.bin = filepath.Join(file, "bin") // under a regular file: MkdirAll fails, also for root
	u := f.upgrader(f.self)
	if restart, err := u.Apply(context.Background(), f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")); restart || err == nil {
		t.Fatalf("Apply: %v %v", restart, err)
	}
	if r := u.Report(); r == nil || r.Reason != "unsafe_bin_dir" || r.ToVersion != "v2.0.0" {
		t.Fatalf("report = %+v, want the refusal in memory", r)
	}
}

// The running agent looks into the bin directory every few seconds. What others could have put there it neither reads nor
// follows nor waits for, and it changes nothing there: it goes by an empty state, as the launcher that did not start
// anything from it. Nor does a rollback frame, which nobody signs, act on such a state.
func TestUpgraderRefusesWhatOthersCouldHaveWritten(t *testing.T) {
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	for name, spoil := range map[string]func(t *testing.T, bin, state string){
		"bin directory writable by others":    func(t *testing.T, bin, _ string) { chmod(t, bin, 0o777) },
		"bin directory writable by the group": func(t *testing.T, bin, _ string) { chmod(t, bin, 0o775) },
		"parent writable by others":           func(t *testing.T, bin, _ string) { chmod(t, filepath.Dir(bin), 0o777) },
		"state.json writable by others":       func(t *testing.T, _, state string) { chmod(t, state, 0o666) },
		"state.json is a FIFO": func(t *testing.T, _, state string) {
			if err := errors.Join(os.Remove(state), syscall.Mkfifo(state, 0o600)); err != nil {
				t.Fatal(err)
			}
		},
		"state.json is a link": func(t *testing.T, bin, state string) {
			real := filepath.Join(filepath.Dir(bin), "elsewhere.json")
			if err := errors.Join(os.Rename(state, real), os.Symlink(real, state)); err != nil {
				t.Fatal(err)
			}
		},
		"state.json is huge": func(t *testing.T, _, state string) {
			f, err := os.OpenFile(state, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Write(bytes.Repeat([]byte(" "), maxStateBytes)); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), "run", "bin")
			if err := os.MkdirAll(bin, 0o755); err != nil {
				t.Fatal(err)
			}
			prev, cur := filepath.Join(bin, BinaryPrefix+"v1.0.0"), filepath.Join(bin, BinaryPrefix+"v2.0.0")
			for _, p := range []string{prev, cur} {
				if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := SaveState(bin, State{Format: 1, Current: &Binary{Version: "v2.0.0", Path: cur}, Previous: &Binary{Version: "v1.0.0", Path: prev},
				RollbackUntilUnixMs: now.Add(time.Hour).UnixMilli(), Report: &proto.UpgradeReport{ToVersion: "v9.9.9"}}); err != nil {
				t.Fatal(err)
			}
			mk := func() *Upgrader {
				return New(Options{BinDir: bin, Platform: proto.PlatformLinux, Self: Binary{Version: "v2.0.0", Path: cur}, Now: func() time.Time { return now }})
			}
			if r := mk().Report(); r == nil || r.ToVersion != "v9.9.9" {
				t.Fatalf("the control: report %+v", r)
			}
			state := filepath.Join(bin, StateFile)
			spoil(t, bin, state)
			done := make(chan struct{})
			go func() {
				defer close(done)
				u := mk()
				if r := u.Report(); r != nil {
					t.Errorf("read: %+v", r)
				}
				if restart, err := u.Apply(t.Context(), proto.Upgrade{Version: "v1.0.0", Rollback: true}); restart || err != nil {
					t.Errorf("a rollback acted on it: %v, %v", restart, err)
				}
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("it waits for what somebody put there")
			}
			if !exists(prev) || !exists(cur) {
				t.Fatal("binaries were removed")
			}
		})
	}
}
