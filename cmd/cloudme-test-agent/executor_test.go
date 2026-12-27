package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"io"
	"log/slog"
	"net/netip"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/nameservers"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe"
	"go.cloud.me/test-agent/probe/caps"
	"go.cloud.me/test-agent/probe/traceprobe"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/settings"
	"go.cloud.me/test-agent/runtime/upgrade"
)

// The real executor behind the runtime: Check runs before the ack, a
// refusal is ack{accepted:false} plus one rejected result, an accepted task
// never ends as rejected, and every frame passes the fakegw contract checks
// (fakegw.Start fails the test on any violation).
func TestRealRunnerThroughTheRuntime(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := newMeasurement(context.Background(), platform.Profile{}, settings.Settings{}, log, nil, testServers())
	if _, ok := m.runner.(runnerAdapter); !ok || m.traffic == nil {
		t.Fatalf("newMeasurement still returns the placeholder: %#v", m)
	}
	if !slices.Contains(m.caps, proto.CapIPv4) || !slices.Contains(m.caps, proto.CapICMP4) {
		t.Fatalf("CI containers have IPv4 and NET_RAW; caps.Detect = %v", m.caps)
	}

	c := fakegw.Start(t, fakegw.Options{ListFallback: true, Tokens: map[string]string{"tok": "nReal1"},
		Config: proto.NodeConfig{HeartbeatSec: 1}})
	root := t.TempDir()
	prof, _ := platform.For(proto.PlatformLinux)
	prof.ConfigDir, prof.StateDir = filepath.Join(root, "etc"), filepath.Join(root, "var")
	prof.RunDir, prof.BinDir = filepath.Join(root, "run"), filepath.Join(root, "bin")
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- agent.Run(ctx, agent.Config{Profile: prof,
			Settings: settings.Settings{Token: "tok", CenterURL: c.URL, FallbackURL: c.Gateway("fallback").URL,
				Channel: "stable", UpgradeHealth: time.Minute, ClockWait: time.Second},
			Runner: m.runner, Traffic: m.traffic, Caps: m.caps,
			Self: upgrade.Binary{Version: "v1.0.0", Path: filepath.Join(root, "self")}, Arch: proto.ArchAMD64,
			ReleaseKey: pub, TLS: &tls.Config{RootCAs: c.RootCAs}, Log: log,
			UpgradeChecker: netguardtest.Loopback(t, netip.MustParseAddr("127.0.0.1")),
			BackoffMin:     10 * time.Millisecond, BackoffMax: 100 * time.Millisecond})
	}()
	wctx, wcancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer wcancel()
	s, err := c.NextSession(wctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Hello.Capabilities, m.caps) {
		t.Fatalf("hello capabilities %v, want caps.Detect's %v", s.Hello.Capabilities, m.caps)
	}

	deadline := time.Now().Add(time.Minute).UnixMilli()
	// A literal loopback target is refused by Check before the ack.
	_ = s.SendTask(proto.Task{TaskID: "kLoop", TestID: "tReal", Kind: proto.KindPing, Ref: "r",
		Params: []byte(`{"host":"127.0.0.1","count":1}`), DeadlineUnixMs: deadline})
	f, err := s.WaitFor(wctx, proto.TypeAck, "kLoop")
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := proto.Payload[proto.Ack](f); a.Accepted || a.Code != proto.CodeBlockedByPolicy {
		t.Fatalf("ack = %+v, want a blocked_by_policy refusal", a)
	}
	f, err = s.WaitFor(wctx, proto.TypeResult, "kLoop")
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := proto.Payload[proto.Result](f); r.Status != proto.StatusRejected || r.Code != proto.CodeBlockedByPolicy || len(r.Data) != 0 {
		t.Fatalf("result = %+v", r)
	}

	// An accepted task ends with exactly one non-rejected result, whatever the
	// network of the CI host allows (ok, failed or timeout).
	_ = s.SendTask(proto.Task{TaskID: "kDNS", TestID: "tReal", Kind: proto.KindDNS,
		Params: []byte(`{"name":"example.com"}`), DeadlineUnixMs: deadline})
	f, err = s.WaitFor(wctx, proto.TypeAck, "kDNS")
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := proto.Payload[proto.Ack](f); !a.Accepted {
		t.Fatalf("dns task refused: %+v", a)
	}
	f, err = s.WaitFor(wctx, proto.TypeResult, "kDNS")
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := proto.Payload[proto.Result](f); r.Status == proto.StatusRejected {
		t.Fatalf("accepted task ended as rejected: %+v", r)
	}
	for _, id := range []string{"kLoop", "kDNS"} {
		if c.ResultCount(id) != 1 || c.ResultAcks(id) != 1 {
			t.Fatalf("%s: %d results, %d acks", id, c.ResultCount(id), c.ResultAcks(id))
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run = %v", err)
	}
}

// The executor is built with the very list that goes into hello: a host
// without ICMP refuses ping, and still takes tcping.
func TestExecutorUsesTheListReportedInHello(t *testing.T) {
	list := []proto.Capability{proto.CapIPv4}
	m := measurementFor(list, probe.Options{})
	if !slices.Equal(m.caps, list) {
		t.Fatalf("caps = %v, want the list given", m.caps)
	}
	task := func(kind proto.Kind, params string) proto.Task {
		return proto.Task{TaskID: "k1", TestID: "t1", Kind: kind, IPVersion: 4, Params: []byte(params),
			DeadlineUnixMs: time.Now().Add(time.Minute).UnixMilli()}
	}
	if code, msg := m.runner.Check(task(proto.KindPing, `{"host":"example.com","count":1}`), proto.NodeConfig{}); code != proto.CodeUnsupported {
		t.Fatalf("ping on a host without icmp4: %q %q, want unsupported", code, msg)
	}
	if code, msg := m.runner.Check(task(proto.KindTCPing, `{"host":"example.com","port":80,"count":1}`), proto.NodeConfig{}); code != "" {
		t.Fatalf("tcping on an IPv4 host: %q %q, want accepted", code, msg)
	}
}

// stubRunner is a probe.Runner that refuses with node_busy/"stub" and runs run.
type stubRunner struct {
	run func(ctx context.Context, tk proto.Task, cfg proto.NodeConfig, emit func(int, any)) proto.Result
}

func (stubRunner) Check(proto.Task, proto.NodeConfig) (proto.ErrorCode, string) {
	return proto.CodeNodeBusy, "stub"
}

func (s stubRunner) Run(ctx context.Context, tk proto.Task, cfg proto.NodeConfig, emit probe.Emit) proto.Result {
	return s.run(ctx, tk, cfg, emit)
}

// The adapter changes only the Emit type: progress and the result pass through.
func TestRunnerAdapterPassesEmitAndResult(t *testing.T) {
	var gotCtx context.Context
	var steps []int
	a := runnerAdapter{stubRunner{run: func(ctx context.Context, tk proto.Task, _ proto.NodeConfig, emit func(int, any)) proto.Result {
		gotCtx = ctx
		emit(1, "a")
		emit(2, "b")
		return proto.Result{TaskID: tk.TaskID, Status: proto.StatusOK}
	}}}
	type key struct{}
	ctx := context.WithValue(context.Background(), key{}, 1)
	r := a.Run(ctx, proto.Task{TaskID: "k9"}, proto.NodeConfig{}, func(step int, _ any) { steps = append(steps, step) })
	if r.TaskID != "k9" || r.Status != proto.StatusOK || !slices.Equal(steps, []int{1, 2}) || gotCtx.Value(key{}) != 1 {
		t.Fatalf("result %+v, steps %v", r, steps)
	}
	if code, msg := a.Check(proto.Task{}, proto.NodeConfig{}); code != proto.CodeNodeBusy || msg != "stub" {
		t.Fatalf("Check = %q %q", code, msg)
	}
}

// main hands the agent a Setup instead of a finished measurement, so that
// capabilities are detected after the router clock wait: the real executor,
// built inside Run, reports its list in hello and refuses a loopback target
// before the ack.
func TestSetupBuildsTheRealExecutorInsideRun(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := fakegw.Start(t, fakegw.Options{ListFallback: true, Tokens: map[string]string{"tok": "nSetup1"},
		Config: proto.NodeConfig{HeartbeatSec: 1}})
	root := t.TempDir()
	prof, _ := platform.For(proto.PlatformLinux)
	prof.ConfigDir, prof.StateDir = filepath.Join(root, "etc"), filepath.Join(root, "var")
	prof.RunDir, prof.BinDir = filepath.Join(root, "run"), filepath.Join(root, "bin")
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	set := settings.Settings{Token: "tok", CenterURL: c.URL, FallbackURL: c.Gateway("fallback").URL,
		Channel: "stable", UpgradeHealth: time.Minute, ClockWait: time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	setup, recheck := setupMeasurement(prof, set, log, nil, testServers())
	go func() {
		done <- agent.Run(ctx, agent.Config{Profile: prof, Settings: set, Setup: setup, Recheck: recheck, CapsEvery: 50 * time.Millisecond,
			Self: upgrade.Binary{Version: "v1.0.0", Path: filepath.Join(root, "self")}, Arch: proto.ArchAMD64,
			ReleaseKey: pub, TLS: &tls.Config{RootCAs: c.RootCAs}, Log: log,
			BackoffMin: 10 * time.Millisecond, BackoffMax: 100 * time.Millisecond})
	}()
	wctx, wcancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer wcancel()
	s, err := c.NextSession(wctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(s.Hello.Capabilities, proto.CapIPv4) || !slices.Contains(s.Hello.Capabilities, proto.CapICMP4) {
		t.Fatalf("CI containers have IPv4 and NET_RAW; hello capabilities = %v", s.Hello.Capabilities)
	}
	_ = s.SendTask(proto.Task{TaskID: "kLoop", TestID: "tSetup", Kind: proto.KindPing, Ref: "r",
		Params: []byte(`{"host":"127.0.0.1","count":1}`), DeadlineUnixMs: time.Now().Add(time.Minute).UnixMilli()})
	f, err := s.WaitFor(wctx, proto.TypeAck, "kLoop")
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := proto.Payload[proto.Ack](f); a.Accepted || a.Code != proto.CodeBlockedByPolicy {
		t.Fatalf("ack = %+v, want a blocked_by_policy refusal from the real executor", a)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run = %v", err)
	}
}

// The real program logs traceprobe's counts of refusals that may have been
// misjudged with every self-measurement (v1.5).
func TestProbeCounters(t *testing.T) {
	c := probeCounters()
	want := []any{"cmt_icmp_sync_capped_total", traceprobe.SyncCapped(),
		"cmt_icmp_refused_after_drops_total", traceprobe.RefusedAfterDrops()}
	if !slices.Equal(c, want) {
		t.Fatalf("probeCounters() = %v, want %v", c, want)
	}
}

// When the host can do more, the executor takes what it refused, and the list for the next hello says so: they never differ.
func TestRecheckTellsTheExecutor(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	m := newMeasurement(t.Context(), platform.Profile{}, settings.Settings{}, log, nil, testServers())
	full := m.caps
	less := slices.DeleteFunc(slices.Clone(full), func(c proto.Capability) bool { return c == proto.CapICMP4 })
	ping := proto.Task{TaskID: "k1", TestID: "t1", Kind: proto.KindPing, Params: []byte(`{"host":"example.com","count":1}`), IPVersion: 4,
		DeadlineUnixMs: time.Now().Add(time.Minute).UnixMilli()}
	cfg := proto.NodeConfig{HeartbeatSec: 25, AllowedKinds: proto.AllKinds()}
	m.caps = less
	m.runner.(runnerAdapter).r.(*probe.Executor).SetCaps(less)
	if code, _ := m.runner.Check(ping, cfg); code != proto.CodeUnsupported {
		t.Fatalf("Check = %q on a host without ICMP, want unsupported", code)
	}
	if list := m.recheck(t.Context()); !slices.Equal(list, full) || !slices.Equal(m.caps, full) {
		t.Fatalf("recheck = %v, want %v", list, full)
	}
	if code, msg := m.runner.Check(ping, cfg); code != "" {
		t.Fatalf("Check = %q %q after the recheck", code, msg)
	}
}

// What only people run at home refuses the API check, also when the center allows
// the kind and sends such a task; hello does not offer it. On servers it stays.
func TestTheAPICheckIsRefusedAtHome(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, stop := context.WithCancel(t.Context())
	stop() // no connects to name servers
	for p, runs := range map[proto.Platform]bool{proto.PlatformMacOS: false, proto.PlatformAndroid: false, proto.PlatformOpenWrt: false,
		proto.PlatformMerlin: false, proto.PlatformLinux: caps.HTTP3, proto.PlatformDocker: caps.HTTP3} {
		m := newMeasurement(ctx, platform.Profile{Platform: p}, settings.Settings{}, log, nil, testServers())
		if got := slices.Contains(m.caps, proto.CapAPI); got != runs {
			t.Errorf("%s: offered %v, want %v", p, got, runs)
		}
		code, msg := m.runner.Check(proto.Task{TaskID: "k", TestID: "t", Kind: proto.KindAPI, Ref: "r", DeadlineUnixMs: time.Now().Add(time.Minute).UnixMilli(),
			Params: []byte(`{"url":"https://api.example.com/"}`)}, proto.NodeConfig{AllowedKinds: proto.AllKinds()}.Normalized())
		if (code == proto.CodeUnsupported) == runs {
			t.Errorf("%s: %q, %s", p, code, msg)
		}
	}
}

// testServers are the name servers of the computer the tests run on.
func testServers() *nameservers.Keeper {
	return nameservers.New(nameservers.Options{Lookups: nameservers.FromFile(resolvConf)})
}

func TestCheckName(t *testing.T) {
	for in, want := range map[string]string{"https://www.cloud.me": "www.cloud.me", "https://center.example:8443/x": "center.example",
		"https://192.0.2.1": "", "https://[2001:db8::1]:8443": "", "": "", "::": ""} {
		if got := checkName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
