//go:build darwin

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/upgrade"
)

// macService runs the installed program as launchd does: no stdout or stderr, the
// log file as its only voice, and started again whenever it ends.
type macService struct {
	t      *testing.T
	root   string
	env    []string
	exits  chan int
	cancel context.CancelFunc
	done   chan struct{}
	pid    chan int
}

func (s *macService) log() string {
	b, _ := os.ReadFile(filepath.Join(s.root, "log", "agent.log"))
	return string(b)
}

func (s *macService) dir(name string) string { return filepath.Join(s.root, name) }

func startMacService(t *testing.T, env ...string) *macService {
	t.Helper()
	needBuild(t)
	ctx, cancel := context.WithCancel(context.Background())
	s := &macService{t: t, root: t.TempDir(), env: env, exits: make(chan int, 100), pid: make(chan int, 100), cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		for ctx.Err() == nil {
			cmd := exec.Command(binV1, "run", "--platform", "macos", "--config-dir", s.dir("db"), "--state-dir", s.dir("db"),
				"--run-dir", s.dir("run"), "--bin-dir", s.dir("db/bin"), "--log-file", s.dir("log/agent.log"))
			// launchd hands a service nothing of anybody's session.
			cmd.Env = append([]string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"}, s.env...)
			if err := cmd.Start(); err != nil {
				t.Error(err)
				return
			}
			s.pid <- cmd.Process.Pid
			ended := make(chan struct{})
			stop := context.AfterFunc(ctx, func() {
				_ = cmd.Process.Signal(syscall.SIGTERM)
				select {
				case <-ended:
				case <-time.After(20 * time.Second): // this test fails, and the others go on
					t.Error("told to stop 20 s ago, the program runs on")
					_ = cmd.Process.Kill()
				}
			})
			_ = cmd.Wait()
			close(ended)
			stop()
			s.exits <- cmd.ProcessState.ExitCode()
			time.Sleep(100 * time.Millisecond)
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-s.done
		if t.Failed() {
			t.Logf("log:\n%s", s.log())
		}
	})
	return s
}

func (s *macService) exit(want int) {
	s.t.Helper()
	select {
	case got := <-s.exits:
		if got != want {
			s.t.Fatalf("exit %d, want %d", got, want)
		}
	case <-time.After(time.Minute):
		s.t.Fatalf("no exit; want %d", want)
	}
}

func (s *macService) waitLog(what string) {
	s.t.Helper()
	for end := time.Now().Add(20 * time.Second); !strings.Contains(s.log(), what); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			s.t.Fatalf("the log never said %q", what)
		}
	}
}

// The life of a Mac's program under an account without rights: it registers as
// macos, takes a new version only with a release signature for macos, runs it by
// re-exec, and goes back by itself from one that does not start. What the launcher
// decides is in the log file, the only place launchd leaves for it.
func TestMacUpgradeAndTheWayBack(t *testing.T) {
	c := fakegw.Start(t, fakegw.Options{ListFallback: true, Tokens: map[string]string{"tok": "nMac1"},
		Config: proto.NodeConfig{HeartbeatSec: 1}})
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, c.CAPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	s := startMacService(t, "CMT_TOKEN=tok", "CMT_CENTER="+c.URL, "CMT_FALLBACK_URL="+c.Gateway("fallback").URL,
		"CMT_EXTRA_CA="+ca, "CMT_UPGRADE_HEALTH_SEC=60", "CMT_TEST_ALLOW_LOOPBACK_DOWNLOADS=1")
	session := func(version string) *fakegw.Session {
		t.Helper()
		x, err := c.NextSession(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if h := x.Hello; h.AgentVersion != version || h.Platform != proto.PlatformMacOS || h.OS != "darwin" || h.Arch != proto.Arch(archName) {
			t.Fatalf("hello of %s %s/%s/%s, want %s macos/darwin/%s", h.AgentVersion, h.Platform, h.OS, h.Arch, version, archName)
		}
		return x
	}
	offer := func(version string, content []byte, signedFor proto.Platform) proto.Upgrade {
		t.Helper()
		name := "macos/" + archName + "/cloudme-test-agent-" + version
		c.PutFile(name, content)
		sum := sha256.Sum256(content)
		up := proto.Upgrade{Version: version, Channel: "stable", URL: c.URL + "/dl/" + name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
		var err error
		if up.Signature, err = proto.SignUpgrade(relPriv, up, signedFor, proto.Arch(archName)); err != nil {
			t.Fatal(err)
		}
		return up
	}
	send := func(x *fakegw.Session, up proto.Upgrade) {
		t.Helper()
		if err := x.Send(proto.TypeUpgrade, up); err != nil {
			t.Fatal(err)
		}
	}
	v11, err := os.ReadFile(binV11)
	if err != nil {
		t.Fatal(err)
	}

	x := session("v1.0.0")
	pid := <-s.pid
	// A genuine release signature, for the wrong platform.
	send(x, offer("v1.1.0", v11, proto.PlatformLinux))
	s.waitLog("reason=bad_signature")
	send(x, offer("v1.1.0", v11, proto.PlatformMacOS))
	s.exit(exitRestart)

	x = session("v1.1.0")
	if next := <-s.pid; next == pid {
		t.Fatal("the same process")
	} else if out, err := exec.Command("/bin/ps", "-o", "comm=", "-p", strconv.Itoa(next)).Output(); err != nil ||
		!strings.HasSuffix(strings.TrimSpace(string(out)), "/db/bin/cloudme-test-agent-v1.1.0") {
		// The process launchd started is itself the new program: a re-exec, no child.
		t.Fatalf("process %d is %q, %v", next, out, err)
	}
	s.waitLog("starting upgraded binary")
	s.waitLog("upgrade confirmed")

	// It says its version and then does not run.
	send(x, offer("v1.2.0", []byte("#!/bin/sh\n[ \"$1\" = version ] && echo v1.2.0 && exit 0\nexit 9\n"), proto.PlatformMacOS))
	s.exit(exitRestart)
	for range upgrade.MaxStarts {
		s.exit(9)
	}
	x = session("v1.1.0")
	if r := x.Hello.LastUpgrade; r == nil || r.Outcome != proto.UpgradeRolledBack || r.Reason != "crash_loop" || r.ToVersion != "v1.2.0" || r.FromVersion != "v1.1.0" {
		t.Fatalf("report %+v", r)
	}
	s.waitLog("upgrade rolled back by the launcher")
	if st, err := agent.ReadStatus(filepath.Join(s.dir("run"), agent.StatusFile)); err != nil || st.Platform != "macos" || st.Version != "v1.1.0" {
		t.Errorf("status %+v, %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(s.dir("db/bin"), upgrade.BinaryPrefix+"v1.2.0")); !os.IsNotExist(err) {
		t.Errorf("the version that did not start is still there: %v", err)
	}
}

// The trace of a crash is in a file of its own, and stays there over the next
// start, which says that there is one.
func TestMacCrashLeavesATrace(t *testing.T) {
	s := startMacService(t)                 // no token: it waits for its owner
	s.waitLog("waiting for the node owner") // it runs
	if err := syscall.Kill(<-s.pid, syscall.SIGQUIT); err != nil {
		t.Fatal(err)
	}
	s.exit(2)
	s.waitLog("the program crashed before")
	crash := s.dir("log/crash.log")
	b, err := os.ReadFile(crash + ".1")
	if err != nil || !strings.Contains(string(b), "SIGQUIT") || !strings.Contains(string(b), "goroutine ") {
		t.Errorf("the trace: %q, %v", b, err)
	}
	if fi, err := os.Stat(crash + ".1"); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("others may read the trace: %v, %v", fi, err)
	}
	if fi, err := os.Stat(crash); err != nil || fi.Size() != 0 {
		t.Errorf("the file for the next one: %v, %v", fi, err)
	}
}

// What is wrong before the program is up is in the log file and in the status. The
// program does not end and start again every ten seconds, which would fill the log,
// but waits for the owner to change the settings.
func TestMacWrongSetting(t *testing.T) {
	s := startMacService(t)
	s.waitLog("waiting for the node owner")
	conf := s.dir("db/agent.conf")
	if err := os.WriteFile(conf, []byte("CMT_MAX_CONCURRENCY=many\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(<-s.pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	s.exit(exitOK)
	s.waitLog("waiting for the settings to be changed")
	out, code := status(t, "macos", s.dir("run"))
	if code != exitNotConn || !strings.Contains(out, `"phase": "config_error"`) || !strings.Contains(out, "CMT_MAX_CONCURRENCY") {
		t.Errorf("status exits %d: %s", code, out)
	}
	select {
	case code := <-s.exits:
		t.Fatalf("exit %d although nothing changed", code)
	case <-time.After(time.Second):
	}
	if n := strings.Count(s.log(), "invalid settings"); n != 1 {
		t.Errorf("%d times in the log", n)
	}
	if err := os.WriteFile(conf, []byte("CMT_MAX_CONCURRENCY=2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.exit(exitConfig)
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if out, _ = status(t, "macos", s.dir("run")); strings.Contains(out, `"phase": "need_token"`) && !strings.Contains(out, "CMT_MAX_CONCURRENCY") {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("with the settings put right: %s", out)
		}
	}
}
