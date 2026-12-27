package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/single"
)

// status runs `status` and returns all it prints and its exit code.
func status(t *testing.T, platform, runDir string) (string, int) {
	t.Helper()
	cmd := exec.Command(binV1, "status", "--platform", platform, "--run-dir", runDir)
	out, _ := cmd.CombinedOutput()
	if cmd.ProcessState == nil {
		t.Fatalf("%v did not start", cmd.Args)
	}
	return string(out), cmd.ProcessState.ExitCode()
}

// A start as root of a node that runs under an account of its own: refused on a
// Mac, and on Linux from a terminal. A unit that runs it as root only gets a
// warning, and nothing is said where root is right.
func TestRootByHand(t *testing.T) {
	const service, root = 499, 0
	for _, c := range []struct {
		name     string
		platform proto.Platform
		euid     int
		owner    int // -1: no state yet
		terminal bool
		says     string
		refuse   bool
	}{
		{"a Mac", proto.PlatformMacOS, 0, service, true, "launchctl kickstart", true},
		{"a Mac, not from a terminal", proto.PlatformMacOS, 0, service, false, "launchctl kickstart", true},
		{"a Mac's service", proto.PlatformMacOS, service, service, false, "", false},
		{"a Mac, root's own state", proto.PlatformMacOS, 0, root, true, "", false},
		{"a Mac, no state yet", proto.PlatformMacOS, 0, -1, true, "", false},
		{"Linux", proto.PlatformLinux, 0, service, true, "systemctl restart", true},
		{"Linux, a unit that says root", proto.PlatformLinux, 0, service, false, "will not be able to read", false},
		{"Linux, the service", proto.PlatformLinux, service, service, false, "", false},
		{"Linux, all of it root's", proto.PlatformLinux, 0, root, true, "", false},
		{"a container with a directory of somebody's", proto.PlatformDocker, 0, 1000, true, "", false},
		{"a router", proto.PlatformOpenWrt, 0, service, true, "", false},
		{"a phone", proto.PlatformAndroid, 0, service, true, "", false},
	} {
		prof, err := platform.For(c.platform)
		if err != nil {
			t.Fatal(err)
		}
		owner := func(path string) (int, string, bool) {
			if path != prof.StateDir {
				t.Errorf("%s: asked for the owner of %s", c.name, path)
			}
			return c.owner, "_node", c.owner >= 0
		}
		text, refuse := rootByHand(prof, c.euid, owner, func() bool { return c.terminal })
		if refuse != c.refuse || (text != "") != (c.says != "") || !strings.Contains(text, c.says) || text != "" && !strings.Contains(text, "_node") {
			t.Errorf("%s: %q, refused %v", c.name, text, refuse)
		}
	}
	if uid, name, ok := ownerOf(t.TempDir()); !ok || uid != os.Geteuid() || name == "" {
		t.Errorf("the owner of a directory of ours: %d, %q, %v", uid, name, ok)
	}
	if _, _, ok := ownerOf("/no/such/directory"); ok {
		t.Error("a directory that is not there has an owner")
	}
}

// Refused means that nothing was written. It takes root to try.
func TestRootLeavesNothing(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	needBuild(t)
	root := t.TempDir()
	d := newDirs(t)
	d.state = filepath.Join(root, "state")
	if err := os.Mkdir(d.state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(d.state, 499, 499); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binV1, "run", "--platform", "macos", "--config-dir", d.state, "--state-dir", d.state, "--run-dir", filepath.Join(root, "run"),
		"--bin-dir", filepath.Join(d.state, "bin"), "--log-file", filepath.Join(root, "agent.log"))
	out, _ := cmd.CombinedOutput()
	if code := cmd.ProcessState.ExitCode(); code != exitConfig || !strings.Contains(string(out), "sudo launchctl kickstart") {
		t.Fatalf("exit %d: %s", code, out)
	}
	var left []string
	_ = filepath.WalkDir(root, func(path string, _ os.DirEntry, _ error) error {
		if path != root && path != d.state {
			left = append(left, path)
		}
		return nil
	})
	if len(left) > 0 {
		t.Errorf("left %v", left)
	}
}

// Of an agent that was killed the file still says what it was doing. status does
// not repeat that.
func TestStatusOfAKilledAgent(t *testing.T) {
	needBuild(t)
	d := newDirs(t)
	p := startAgent(t, d, nil)
	waitStatus(t, d, "need_token", func(st agent.Status) bool { return st.Phase == "need_token" })
	// As if it had been connected; it writes the file anew only when something changes.
	file := filepath.Join(d.run, agent.StatusFile)
	st, err := agent.ReadStatus(file)
	if err != nil {
		t.Fatal(err)
	}
	st.Phase, st.Connected, st.GatewayID, st.NodeID = "connected", true, "gw1", "nOne"
	if err := agent.WriteStatus(file, st); err != nil {
		t.Fatal(err)
	}
	if out, code := status(t, "linux", d.run); code != exitOK || !strings.Contains(out, `"connected": true`) {
		t.Fatalf("while it runs: exit %d, %s", code, out)
	}
	if err := p.cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	p.exitCode(10 * time.Second)
	out, code := status(t, "linux", d.run)
	if code != exitNotConn || !strings.Contains(out, "not running") || !strings.Contains(out, `"phase": "not_running"`) ||
		!strings.Contains(out, `"connected": false`) || strings.Contains(out, "gw1") || !strings.Contains(out, "nOne") {
		t.Fatalf("after its end: exit %d, %s", code, out)
	}
	// An agent older than the lock leaves no such file: what the status says counts.
	if err := os.Remove(filepath.Join(d.run, single.FileName)); err != nil {
		t.Fatal(err)
	}
	if out, code := status(t, "linux", d.run); code != exitOK {
		t.Fatalf("without a lock file: exit %d, %s", code, out)
	}
}

// One that stopped as it was told has said so itself.
func TestStatusOfAStoppedAgent(t *testing.T) {
	needBuild(t)
	d := newDirs(t)
	p := startAgent(t, d, nil)
	waitStatus(t, d, "need_token", func(st agent.Status) bool { return st.Phase == "need_token" })
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := p.exitCode(20 * time.Second); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	if out, code := status(t, "linux", d.run); code != exitNotConn || !strings.Contains(out, `"phase": "stopped"`) {
		t.Fatalf("exit %d, %s", code, out)
	}
}

// A second copy leaves the first alone, its status included, and takes over when
// that one ends.
func TestASecondCopyWaits(t *testing.T) {
	needBuild(t)
	d := newDirs(t)
	first := startAgent(t, d, nil)
	before := waitStatus(t, d, "need_token", func(st agent.Status) bool { return st.Phase == "need_token" })
	second := startAgent(t, d, []string{"CMT_LOG_LEVEL=nonsense"}) // it would show in the status at once
	time.Sleep(time.Second)
	if st, err := agent.ReadStatus(filepath.Join(d.run, agent.StatusFile)); err != nil || !same(st, before) {
		t.Fatalf("status %+v (%v), was %+v", st, err, before)
	}
	if err := first.cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	if code := second.exitCode(20 * time.Second); code != exitConfig {
		t.Fatalf("the second one after the first: exit %d, want %d for its setting", code, exitConfig)
	}
	if out, code := status(t, "linux", d.run); code != exitNotConn || !strings.Contains(out, `"phase": "config_error"`) || !strings.Contains(out, "CMT_LOG_LEVEL") {
		t.Fatalf("a wrong setting: exit %d, %s", code, out)
	}
}

// same compares two statuses but for what the running agent itself goes on writing: the
// counts of its name servers.
func same(a, b agent.Status) bool {
	a.NameServers, b.NameServers, a.UpdatedUnixMs, b.UpdatedUnixMs = nil, nil, 0, 0
	return reflect.DeepEqual(a, b)
}

// It does not wait for good.
func TestASecondCopyGivesUp(t *testing.T) {
	needBuild(t)
	d := newDirs(t)
	startAgent(t, d, nil)
	before := waitStatus(t, d, "need_token", func(st agent.Status) bool { return st.Phase == "need_token" })
	wait := otherCopyWait
	otherCopyWait = 300 * time.Millisecond
	t.Cleanup(func() { otherCopyWait = wait })
	var out bytes.Buffer
	noenv := func(string) string { return "" }
	if code := realMain(append([]string{"cloudme-test-agent"}, d.args()...), noenv, &out, &out); code != exitError {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	if !strings.Contains(out.String(), "another copy runs already") || !strings.Contains(out.String(), "not starting") {
		t.Errorf("says %s", out.String())
	}
	if st, err := agent.ReadStatus(filepath.Join(d.run, agent.StatusFile)); err != nil || !same(st, before) {
		t.Errorf("status %+v (%v), was %+v", st, err, before)
	}
}

// Where no lock can be had the agent says so once and runs, and status says what the
// agent wrote.
func TestNoLockIsNoReasonToStayOff(t *testing.T) {
	needBuild(t)
	d := newDirs(t)
	if err := os.MkdirAll(filepath.Join(d.run, "agent.own.lock"), 0o755); err != nil { // no file: there can be no lock on it
		t.Fatal(err)
	}
	said, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer said.Close()
	cmd := exec.Command(binV1, d.args()...)
	cmd.Env, cmd.Stdout, cmd.Stderr = append(os.Environ(), "CMT_LAUNCHED="), said, said
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	waitStatus(t, d, "need_token", func(st agent.Status) bool { return st.Phase == "need_token" })
	if out, code := status(t, "linux", d.run); code != exitNotConn || !strings.Contains(out, `"phase": "need_token"`) {
		t.Errorf("exit %d, %s", code, out)
	}
	text, err := os.ReadFile(said.Name())
	if n := bytes.Count(text, []byte("cannot make sure that no other copy runs")); err != nil || n != 1 {
		t.Errorf("said %d times (%v): %s", n, err, text)
	}
}

// The lock files of an earlier start as root do not make status blind. It takes root
// to try.
func TestALockFileOfRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	needBuild(t)
	d := newDirs(t)
	if err := os.MkdirAll(d.run, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]os.FileMode{single.FileName: 0o644, "agent.own.lock": 0o600} {
		lock := filepath.Join(d.run, name)
		if err := os.WriteFile(lock, nil, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(lock, 499, 499); err != nil { // any other account than the agent's
			t.Fatal(err)
		}
	}
	startAgent(t, d, nil)
	waitStatus(t, d, "need_token", func(st agent.Status) bool { return st.Phase == "need_token" })
	if out, code := status(t, "linux", d.run); code != exitNotConn || !strings.Contains(out, `"phase": "need_token"`) {
		t.Errorf("exit %d, %s", code, out)
	}
}
