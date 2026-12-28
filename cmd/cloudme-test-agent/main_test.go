package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/upgrade"
	"go.cloud.me/test-agent/version"
)

var (
	binV1, binV11 string
	relPub        ed25519.PublicKey
	relPriv       ed25519.PrivateKey
	archName      string
)

func build(dir, ver string) (string, error) {
	out := filepath.Join(dir, "cloudme-test-agent-build-"+ver)
	ld := "-s -w -X go.cloud.me/test-agent/version.Version=" + ver +
		" -X go.cloud.me/test-agent/version.Arch=" + archName +
		" -X go.cloud.me/test-agent/keys.TestKey=" + base64.StdEncoding.EncodeToString(relPub)
	// A test build trusts relPub through the cmt_testkey tag; release builds never use it.
	cmd := exec.Command("go", "build", "-trimpath", "-tags", "cmt_testkey", "-ldflags", ld, "-o", out, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		return "", &buildError{string(b), err}
	}
	return out, nil
}

type buildError struct {
	out string
	err error
}

func (e *buildError) Error() string { return e.err.Error() + ": " + e.out }

func TestMain(m *testing.M) {
	switch runtime.GOARCH {
	case "amd64", "arm64":
		archName = runtime.GOARCH
	default:
		os.Exit(m.Run()) // e2e tests skip themselves below
	}
	var err error
	if relPub, relPriv, err = ed25519.GenerateKey(rand.Reader); err != nil {
		os.Stderr.WriteString("key generation failed: " + err.Error() + "\n")
		os.Exit(1)
	}
	dir, err := os.MkdirTemp("", "cmt-agent-build")
	if err != nil {
		os.Stderr.WriteString("temp dir failed: " + err.Error() + "\n")
		os.Exit(1)
	}
	if binV1, err = build(dir, "v1.0.0"); err == nil {
		binV11, err = build(dir, "v1.1.0")
	}
	if err != nil {
		os.Stderr.WriteString("build failed: " + err.Error() + "\n")
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func needBuild(t *testing.T) {
	t.Helper()
	if binV1 == "" {
		t.Fatal("no test build for " + runtime.GOARCH + ": the end-to-end tests run on amd64 or arm64 (TestMain)")
	}
}

// exitCodeOf runs cmd to the end and returns its exit code; a process that
// could not be started at all fails the test.
func exitCodeOf(t *testing.T, cmd *exec.Cmd) int {
	t.Helper()
	_ = cmd.Run()
	if cmd.ProcessState == nil {
		t.Fatalf("%v did not start", cmd.Args)
	}
	return cmd.ProcessState.ExitCode()
}

func TestVersion(t *testing.T) {
	needBuild(t)
	for _, arg := range []string{"version", "--version"} {
		cmd := exec.Command(binV1, arg)
		cmd.Env = []string{} // no configuration, no network, no root needed
		out, err := cmd.Output()
		if err != nil || string(out) != "v1.0.0\n" {
			t.Fatalf("%s = %q, %v", arg, out, err)
		}
	}
}

// Test-only packages never reach the binary; router builds (no tags) never
// link quic-go; server builds use -tags http3,cmt_android. The Android
// support (runtime/androidnet) is linked by the server builds, which phones
// run, and never by a router build (its size).
func TestBinaryDoesNotLinkTestOnlyPackages(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatal("go tool not on PATH: the link check cannot run")
	}
	cases := []struct {
		name string
		tags string
		env  []string
		// router builds (no tags) must not link quic-go nor the Android support at all
		noQUIC bool
	}{
		{"server (host, http3,cmt_android)", "http3,cmt_android", nil, false},
		{"server (linux/arm64, http3,cmt_android)", "http3,cmt_android", []string{"GOOS=linux", "GOARCH=arm64"}, false},
		{"host without tags", "", nil, true},
		{"router (linux/mipsle softfloat, no tags)", "", []string{"GOOS=linux", "GOARCH=mipsle", "GOMIPS=softfloat"}, true},
		{"router (linux/mips softfloat, no tags)", "", []string{"GOOS=linux", "GOARCH=mips", "GOMIPS=softfloat"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"list", "-deps"}
			if tc.tags != "" {
				args = append(args, "-tags", tc.tags)
			}
			cmd := exec.Command("go", append(args, ".")...)
			cmd.Env = append(append(os.Environ(), "CGO_ENABLED=0"), tc.env...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("go list: %v\n%s", err, out)
			}
			deps := strings.Split(string(out), "\n")
			if len(deps) < 20 {
				t.Fatalf("go list -deps printed %d lines, expected the whole dependency tree:\n%s", len(deps), out)
			}
			android := slices.ContainsFunc(deps, func(d string) bool { return strings.HasSuffix(d, "/runtime/androidnet") })
			if android == tc.noQUIC {
				t.Errorf("links runtime/androidnet: %v, want %v (server builds only)", android, !tc.noQUIC)
			}
			for _, dep := range deps {
				for _, bad := range []string{"proto/schemacheck", "proto/schemagen", "invopop", "internal/fakegw",
					"runtime/tasks/taskstest", "netguardtest", "internal/netlab", "internal/testcert"} {
					if strings.Contains(dep, bad) {
						t.Errorf("agent binary links %s (matches %q)", dep, bad)
					}
				}
				if tc.noQUIC && strings.Contains(dep, "quic-go") {
					t.Errorf("build without the http3 tag links %s", dep)
				}
			}
		})
	}
}

func TestStatusExitCodes(t *testing.T) {
	needBuild(t)
	dir := t.TempDir()
	run := func() int {
		return exitCodeOf(t, exec.Command(binV1, "status", "--platform", "linux", "--run-dir", dir))
	}
	if code := run(); code != 4 {
		t.Fatalf("missing status: exit %d, want 4", code)
	}
	if err := agent.WriteStatus(filepath.Join(dir, agent.StatusFile), agent.Status{Phase: "waiting"}); err != nil {
		t.Fatal(err)
	}
	if code := run(); code != 3 {
		t.Fatalf("not connected: exit %d, want 3", code)
	}
	if err := agent.WriteStatus(filepath.Join(dir, agent.StatusFile), agent.Status{Phase: "connected", Connected: true}); err != nil {
		t.Fatal(err)
	}
	if code := run(); code != 0 {
		t.Fatalf("connected: exit %d, want 0", code)
	}
}

// Usage errors are configuration errors: exit 78, never anything outside the
// documented 0/1/75/78 (run) and 0/3/4 (status); --help and -h exit 0.
func TestUsageExitCodes(t *testing.T) {
	noenv := func(string) string { return "" }
	cases := []struct {
		args []string
		want int
	}{
		{nil, 78},
		{[]string{"frobnicate"}, 78},
		{[]string{"run", "--no-such-flag"}, 78},
		{[]string{"run", "--platform", "windows"}, 78},
		{[]string{"run", "stray-argument"}, 78},
		{[]string{"status", "--no-such-flag"}, 78},
		{[]string{"status", "--platform", "windows"}, 78},
		{[]string{"status", "stray-argument"}, 78},
		{[]string{"--help"}, 0},
		{[]string{"-h"}, 0},
		{[]string{"help"}, 0},
		{[]string{"run", "-h"}, 0},
		{[]string{"status", "--help"}, 0},
	}
	for _, tc := range cases {
		var out, errb bytes.Buffer
		got := realMain(append([]string{"cloudme-test-agent"}, tc.args...), noenv, &out, &errb)
		if got != tc.want {
			t.Errorf("%v: exit %d, want %d\nstdout: %s\nstderr: %s", tc.args, got, tc.want, out.String(), errb.String())
		}
		if tc.want == 0 && !strings.Contains(out.String()+errb.String(), "usage") && !strings.Contains(out.String()+errb.String(), "Usage") {
			t.Errorf("%v: no usage text printed", tc.args)
		}
	}
	var out bytes.Buffer
	realMain([]string{"cloudme-test-agent", "--help"}, noenv, &out, &out)
	for _, want := range []string{"75", "78", "exit codes", "cloudme-test-agent licenses", "licenses 0"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("usage text does not document %q:\n%s", want, out.String())
		}
	}
}

// The launcher compares paths with ==, and the upgrader records resolved
// bin-dir paths, so the running binary's path must be fully resolved.
func TestSelfBinaryResolvesSymlinks(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	realDir := filepath.Join(root, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(realDir, "agent")
	if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(root, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	fileLink := filepath.Join(root, "agent-link")
	if err := os.Symlink(exe, fileLink); err != nil {
		t.Fatal(err)
	}
	for _, via := range []string{filepath.Join(linkDir, "agent"), fileLink} {
		b, err := selfBinaryFrom(func() (string, error) { return via, nil })
		if err != nil {
			t.Fatal(err)
		}
		if b.Path != exe {
			t.Errorf("via %s: Path = %s, want the resolved %s", via, b.Path, exe)
		}
		if b.Version != version.String() {
			t.Errorf("Version = %q, want %q", b.Version, version.String())
		}
	}
	// A path that cannot be resolved is used as it is.
	missing := filepath.Join(root, "gone", "agent")
	if b, err := selfBinaryFrom(func() (string, error) { return missing, nil }); err != nil || b.Path != missing {
		t.Errorf("unresolvable path: %+v, %v", b, err)
	}
	// os.Executable failing is an error.
	boom := errors.New("boom")
	if _, err := selfBinaryFrom(func() (string, error) { return "", boom }); !errors.Is(err, boom) {
		t.Errorf("error = %v, want %v", err, boom)
	}
	// The real thing resolves to something absolute.
	if b, err := selfBinary(); err != nil || !filepath.IsAbs(b.Path) {
		t.Errorf("selfBinary() = %+v, %v", b, err)
	}
}

// On linux the identity (written by the agent) and agent.conf (the owner's, read only)
// live in different directories; --config-dir puts both in the one it names.
func TestConfigDirFlagSetsIdentityAndSettingsDir(t *testing.T) {
	noenv := func(string) string { return "" }
	d := dirFlags{platform: "linux"}
	prof, err := d.profile(noenv)
	if err != nil {
		t.Fatal(err)
	}
	if prof.ConfigDir != "/var/lib/cloudme-test" || prof.SettingsDir != "/etc/cloudme-test" {
		t.Errorf("linux defaults: identity in %s, settings in %s", prof.ConfigDir, prof.SettingsDir)
	}
	dir := t.TempDir()
	d.configDir = dir
	if prof, err = d.profile(noenv); err != nil {
		t.Fatal(err)
	}
	if prof.ConfigDir != dir || prof.SettingsDir != dir {
		t.Errorf("--config-dir %s: identity in %s, settings in %s", dir, prof.ConfigDir, prof.SettingsDir)
	}
}

type dirs struct{ cfg, state, run, bin string }

func newDirs(t *testing.T) dirs {
	r := t.TempDir()
	return dirs{filepath.Join(r, "etc"), filepath.Join(r, "var"), filepath.Join(r, "run"), filepath.Join(r, "bin")}
}

func (d dirs) args() []string {
	return []string{"run", "--platform", "linux", "--config-dir", d.cfg, "--state-dir", d.state,
		"--run-dir", d.run, "--bin-dir", d.bin}
}

func TestLauncherExecsNewerBinary(t *testing.T) {
	needBuild(t)
	d := newDirs(t)
	marker := filepath.Join(t.TempDir(), "marker")
	script := filepath.Join(d.bin, upgrade.BinaryPrefix+"v9.9.9")
	if err := os.MkdirAll(d.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$CMT_LAUNCHED $*\" > "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := upgrade.SaveState(d.bin, upgrade.State{Format: 1, Current: &upgrade.Binary{Version: "v9.9.9", Path: script}}); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binV1, d.args()...)
	cmd.Env = append(os.Environ(), "CMT_LAUNCHED=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	got, _ := os.ReadFile(marker)
	if want := "1 " + strings.Join(d.args(), " ") + "\n"; string(got) != want {
		t.Fatalf("launched with %q, want %q", got, want)
	}
}

// Final review I3, micro-fix M1: main hands --pin-file to the launcher, whose
// crash-loop rollback removes it only when it names the version rolled back
// (OpenWrt /tmp mode has no package binary: a pin that names the good version
// must stay, or the next boot would download whatever stable.txt names). The
// launcher runs before the settings are read: an invalid setting makes the
// process exit 78 right after it.
func TestLauncherRollbackTouchesThePinFileOnlyWhenItNamesTheRolledBackVersion(t *testing.T) {
	needBuild(t)
	for _, c := range []struct {
		name, pin string
		removed   bool
	}{
		{"the pin names the rolled-back version", "VERSION=v9.9.9\n", true},
		{"the pin names the good version", "VERSION=v1.0.0\nSHA256=aa\nURL=https://x/dl/v1\n", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDirs(t)
			cur := filepath.Join(d.bin, upgrade.BinaryPrefix+"v9.9.9")
			if err := os.MkdirAll(d.bin, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cur, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := upgrade.SaveState(d.bin, upgrade.State{Format: 1, Current: &upgrade.Binary{Version: "v9.9.9", Path: cur},
				Pending: &upgrade.Pending{Version: "v9.9.9", FromVersion: "v1.0.0", Starts: upgrade.MaxStarts,
					DeadlineUnixMs: time.Now().Add(time.Hour).UnixMilli()}}); err != nil {
				t.Fatal(err)
			}
			pin := filepath.Join(t.TempDir(), "pin")
			if err := os.WriteFile(pin, []byte(c.pin), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(binV1, append(d.args(), "--pin-file", pin)...)
			cmd.Env = append(os.Environ(), "CMT_LAUNCHED=", "CMT_CHANNEL=nightly")
			if code := exitCodeOf(t, cmd); code != exitConfig {
				t.Fatalf("exit code %d, want %d (invalid CMT_CHANNEL after the launcher)", code, exitConfig)
			}
			st, err := upgrade.LoadState(d.bin)
			if err != nil || st.Report == nil || st.Report.Reason != "crash_loop" {
				t.Fatalf("the launcher did not roll back: %+v %v", st, err)
			}
			got, err := os.ReadFile(pin)
			switch {
			case c.removed && !errors.Is(err, os.ErrNotExist):
				t.Fatalf("pin file after the rollback: %q, %v, want it removed", got, err)
			case !c.removed && (err != nil || string(got) != c.pin):
				t.Fatalf("pin file after the rollback: %q, %v, want it untouched", got, err)
			}
		})
	}
}

type failingWriter struct{ calls int }

func (w *failingWriter) Write([]byte) (int, error) { w.calls++; return 0, errors.New("broken pipe") }

// The log goes to the log file first and to stderr, and a writer that fails
// starves neither the other one nor the logger.
func TestLogOutputToleratesAFailingWriter(t *testing.T) {
	var file bytes.Buffer
	stderr := &failingWriter{}
	log := slog.New(slog.NewTextHandler(logOutput(stderr, &file), nil))
	log.Info("one")
	log.Info("two")
	if got := file.String(); !strings.Contains(got, "msg=one") || !strings.Contains(got, "msg=two") {
		t.Fatalf("log file = %q, want both records although stderr fails", got)
	}
	if stderr.calls != 2 {
		t.Fatalf("stderr written %d times, want 2", stderr.calls)
	}
	var errOut bytes.Buffer
	log = slog.New(slog.NewTextHandler(logOutput(&errOut, &failingWriter{}), nil))
	log.Info("three")
	if !strings.Contains(errOut.String(), "msg=three") {
		t.Fatalf("stderr = %q, want the record although the log file fails", errOut.String())
	}
	if w := logOutput(&errOut, nil); w != io.Writer(&errOut) {
		t.Fatal("without a log file the output is not stderr itself")
	}
}

// A router without a CA bundle has no system roots (Go returns an empty
// pool, or an error); the agent warns instead of failing later with an
// opaque "unknown authority".
func TestTLSConfigWarnsWithoutSystemRoots(t *testing.T) {
	someRoots := x509.NewCertPool()
	someRoots.AddCert(&x509.Certificate{Raw: []byte("x"), RawSubject: []byte("y")})
	for name, tc := range map[string]struct {
		pool func() (*x509.CertPool, error)
		warn bool
	}{
		"error":      {func() (*x509.CertPool, error) { return nil, errors.New("no roots") }, true},
		"nil pool":   {func() (*x509.CertPool, error) { return nil, nil }, true},
		"empty pool": {func() (*x509.CertPool, error) { return x509.NewCertPool(), nil }, true},
		"roots":      {func() (*x509.CertPool, error) { return someRoots, nil }, false},
	} {
		var buf bytes.Buffer
		cfg, err := tlsConfigWith(tc.pool, "", slog.New(slog.NewTextHandler(&buf, nil)))
		if err != nil || cfg == nil || cfg.RootCAs == nil {
			t.Fatalf("%s: %+v %v", name, cfg, err)
		}
		if got := strings.Contains(buf.String(), "level=WARN"); got != tc.warn {
			t.Errorf("%s: warned=%v, want %v (log %q)", name, got, tc.warn, buf.String())
		}
	}
}

type agentProc struct {
	t   *testing.T
	cmd *exec.Cmd
}

func startAgent(t *testing.T, d dirs, env []string) *agentProc {
	t.Helper()
	cmd := exec.Command(binV1, d.args()...) // always the "package" binary, like a process manager
	cmd.Env = append(append(os.Environ(), "CMT_LAUNCHED="), env...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &agentProc{t: t, cmd: cmd}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return p
}

func (p *agentProc) exitCode(timeout time.Duration) int {
	p.t.Helper()
	done := make(chan struct{})
	go func() { _ = p.cmd.Wait(); close(done) }()
	select {
	case <-done:
		return p.cmd.ProcessState.ExitCode()
	case <-time.After(timeout):
		p.t.Fatal("agent did not exit")
		return -1
	}
}

// waitStatus polls status.json until ok accepts it.
func waitStatus(t *testing.T, d dirs, what string, ok func(agent.Status) bool) agent.Status {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	var last agent.Status
	for {
		if st, err := agent.ReadStatus(filepath.Join(d.run, agent.StatusFile)); err == nil {
			last = st
			if ok(st) {
				return st
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("status.json never showed %s; last: %+v", what, last)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestEndToEndUpgradeAndRollback(t *testing.T) {
	needBuild(t)
	c := fakegw.Start(t, fakegw.Options{ListFallback: true, Tokens: map[string]string{"tok": "nE2E1"},
		Config: proto.NodeConfig{HeartbeatSec: 1}})
	d := newDirs(t)
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, c.CAPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	// The fake center is on 127.0.0.1, which the upgrade download guard refuses;
	// only a cmt_testkey build, asked with this variable, lets it through.
	env := []string{"CMT_TOKEN=tok", "CMT_CENTER=" + c.URL, "CMT_FALLBACK_URL=" + c.Gateway("fallback").URL,
		"CMT_EXTRA_CA=" + caFile, "CMT_UPGRADE_HEALTH_SEC=60", "CMT_TEST_ALLOW_LOOPBACK_DOWNLOADS=1"}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	p1 := startAgent(t, d, env)
	s1, err := c.NextSession(ctx)
	if err != nil || s1.Hello.AgentVersion != "v1.0.0" || s1.Hello.Arch != proto.Arch(archName) {
		t.Fatalf("first session: %+v %v", s1, err)
	}

	content, err := os.ReadFile(binV11)
	if err != nil {
		t.Fatal(err)
	}
	c.PutFile("linux/"+archName+"/cloudme-test-agent-v1.1.0", content)
	sum := sha256.Sum256(content)
	up := proto.Upgrade{Version: "v1.1.0", Channel: "stable",
		URL: c.URL + "/dl/linux/" + archName + "/cloudme-test-agent-v1.1.0", SHA256: hex.EncodeToString(sum[:]),
		Size: int64(len(content))}
	if up.Signature, err = proto.SignUpgrade(relPriv, up, proto.PlatformLinux, proto.Arch(archName)); err != nil {
		t.Fatal(err)
	}
	if err := s1.Send(proto.TypeUpgrade, up); err != nil {
		t.Fatal(err)
	}
	if code := p1.exitCode(time.Minute); code != 75 {
		t.Fatalf("after upgrade frame: exit %d, want 75", code)
	}

	p2 := startAgent(t, d, env) // the launcher execs bin/cloudme-test-agent-v1.1.0
	s2, err := c.NextSession(ctx)
	if err != nil || s2.Hello.AgentVersion != "v1.1.0" {
		t.Fatalf("second session: %+v %v", s2, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		st, _ := upgrade.LoadState(d.bin)
		if st.Pending == nil && st.Current != nil && st.Current.Version == "v1.1.0" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("upgrade not confirmed: %+v", st)
		}
		time.Sleep(50 * time.Millisecond)
	}

	if err := s2.Send(proto.TypeUpgrade, proto.Upgrade{Version: "v1.0.0", Rollback: true}); err != nil {
		t.Fatal(err)
	}
	if code := p2.exitCode(time.Minute); code != 75 {
		t.Fatalf("after rollback frame: exit %d, want 75", code)
	}

	// status.json still holds what the earlier processes wrote ("stopped", v1.1.0).
	// Remove it so that what is read below can only have been written by p3.
	if err := os.Remove(filepath.Join(d.run, agent.StatusFile)); err != nil {
		t.Fatal(err)
	}
	p3 := startAgent(t, d, env)
	s3, err := c.NextSession(ctx)
	if err != nil || s3.Hello.AgentVersion != "v1.0.0" || s3.Hello.LastUpgrade == nil ||
		s3.Hello.LastUpgrade.Reason != "requested" {
		t.Fatalf("third session: %+v %v", s3, err)
	}
	st := waitStatus(t, d, `connected, version v1.0.0, node nE2E1`, func(st agent.Status) bool {
		return st.Connected && st.Version == "v1.0.0" && st.NodeID == "nE2E1"
	})
	if st.Platform != "linux" {
		t.Fatalf("status = %+v", st)
	}
	if err := p3.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := p3.exitCode(30 * time.Second); code != 0 {
		t.Fatalf("SIGTERM: exit %d, want 0", code)
	}
}

// A stop that comes in the first milliseconds is not lost: a service that is stopped right after
// its start would run on, and its process manager would have to kill it.
func TestAStopRightAfterTheStart(t *testing.T) {
	needBuild(t)
	for try := range 60 {
		cmd := exec.Command(binV1, newDirs(t).args()...)
		cmd.Env = append(os.Environ(), "CMT_LAUNCHED=", "CMT_CENTER=https://127.0.0.1:1", "CMT_FALLBACK_URL=wss://127.0.0.1:1/v1/ws")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		after := time.Duration(try) * 250 * time.Microsecond // the lock is taken 1 to 15 ms after the start
		time.Sleep(after)
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			_ = cmd.Process.Kill()
			<-done
			t.Fatalf("try %d: told to stop %v after its start, it runs on", try, after)
		}
	}
}

// signedUpgradeFor publishes the v1.1.0 test binary on c and returns the signed
// stable upgrade that offers it.
func signedUpgradeFor(t *testing.T, c *fakegw.Center) proto.Upgrade {
	t.Helper()
	content, err := os.ReadFile(binV11)
	if err != nil {
		t.Fatal(err)
	}
	c.PutFile("linux/"+archName+"/cloudme-test-agent-v1.1.0", content)
	sum := sha256.Sum256(content)
	up := proto.Upgrade{Version: "v1.1.0", Channel: "stable",
		URL: c.URL + "/dl/linux/" + archName + "/cloudme-test-agent-v1.1.0", SHA256: hex.EncodeToString(sum[:]),
		Size: int64(len(content))}
	if up.Signature, err = proto.SignUpgrade(relPriv, up, proto.PlatformLinux, proto.Arch(archName)); err != nil {
		t.Fatal(err)
	}
	return up
}

// Without CMT_TEST_ALLOW_LOOPBACK_DOWNLOADS the process uses the production
// download guard: an upgrade offered by a center on 127.0.0.1 is refused as
// download_failed, nothing is requested, and the agent keeps running.
func TestEndToEndUpgradeDownloadGuard(t *testing.T) {
	needBuild(t)
	c := fakegw.Start(t, fakegw.Options{ListFallback: true, Tokens: map[string]string{"tok": "nE2E2"},
		Config: proto.NodeConfig{HeartbeatSec: 1}})
	d := newDirs(t)
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, c.CAPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	env := []string{"CMT_TOKEN=tok", "CMT_CENTER=" + c.URL, "CMT_FALLBACK_URL=" + c.Gateway("fallback").URL,
		"CMT_EXTRA_CA=" + caFile, "CMT_UPGRADE_HEALTH_SEC=60"}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p := startAgent(t, d, env)
	s, err := c.NextSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(proto.TypeUpgrade, signedUpgradeFor(t, c)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		st, _ := upgrade.LoadState(d.bin)
		if st.Report != nil {
			if st.Report.Outcome != proto.UpgradeFailed || st.Report.Reason != "download_failed" || st.Current != nil {
				t.Fatalf("state = %+v", st)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the refused download was never reported: %+v", st)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if n := c.Downloads("linux/" + archName + "/cloudme-test-agent-v1.1.0"); n != 0 {
		t.Fatalf("the guard let %d download requests through to 127.0.0.1", n)
	}
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := p.exitCode(30 * time.Second); code != 0 {
		t.Fatalf("SIGTERM: exit %d, want 0 (a refused download must not stop the agent)", code)
	}
}

// The download allow file of the config directory (cmt_testkey builds): listing
// the fake center's address there lets the download through without the
// environment variable, and the file is looked up in the --config-dir the agent
// runs with.
func TestEndToEndUpgradeAllowFile(t *testing.T) {
	needBuild(t)
	c := fakegw.Start(t, fakegw.Options{ListFallback: true, Tokens: map[string]string{"tok": "nE2E3"},
		Config: proto.NodeConfig{HeartbeatSec: 1}})
	d := newDirs(t)
	if err := os.MkdirAll(d.cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.cfg, "test-allow-downloads"), []byte("# the fake center\n127.0.0.1/32\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, c.CAPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	env := []string{"CMT_TOKEN=tok", "CMT_CENTER=" + c.URL, "CMT_FALLBACK_URL=" + c.Gateway("fallback").URL,
		"CMT_EXTRA_CA=" + caFile, "CMT_UPGRADE_HEALTH_SEC=60"} // no CMT_TEST_ALLOW_LOOPBACK_DOWNLOADS
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p := startAgent(t, d, env)
	s, err := c.NextSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(proto.TypeUpgrade, signedUpgradeFor(t, c)); err != nil {
		t.Fatal(err)
	}
	if code := p.exitCode(time.Minute); code != 75 {
		t.Fatalf("after the upgrade frame: exit %d, want 75 (the allow file did not let the download through)", code)
	}
	if n := c.Downloads("linux/" + archName + "/cloudme-test-agent-v1.1.0"); n != 1 {
		t.Fatalf("%d download requests, want 1", n)
	}
}

// The loopback hook and the allow file exist in cmt_testkey builds only: a normal
// build (every release build) carries neither the files nor the names.
func TestLoopbackDownloadHookIsTestBuildOnly(t *testing.T) {
	const hook = "CMT_TEST_ALLOW_LOOPBACK_DOWNLOADS"
	const allowFile = "test-allow-downloads"
	goFiles := func(tags string) string {
		args := []string{"list", "-f", "{{.GoFiles}}"}
		if tags != "" {
			args = append(args, "-tags", tags)
		}
		cmd := exec.Command("go", append(args, ".")...)
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go list: %v\n%s", err, out)
		}
		return string(out)
	}
	if got := goFiles(""); strings.Contains(got, "testkey") {
		t.Errorf("a build without tags compiles %s", got)
	}
	if got := goFiles("cmt_testkey"); !strings.Contains(got, "upgradeguard_testkey.go") {
		t.Errorf("the cmt_testkey build does not compile the hook: %s", got)
	}

	out := filepath.Join(t.TempDir(), "plain")
	cmd := exec.Command("go", "build", "-trimpath", "-o", out, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, b)
	}
	plain, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{hook, allowFile} {
		if bytes.Contains(plain, []byte(name)) {
			t.Errorf("a build without cmt_testkey contains %s", name)
		}
	}
	if binV1 != "" { // the architectures the end-to-end tests build for
		tagged, err := os.ReadFile(binV1)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{hook, allowFile} {
			if !bytes.Contains(tagged, []byte(name)) {
				t.Errorf("the test build lost the hook %s: the end-to-end tests would fail", name)
			}
		}
	}
}
