package agent_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/centerapi"
	"go.cloud.me/test-agent/runtime/gwselect"
	"go.cloud.me/test-agent/runtime/identity"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/settings"
	"go.cloud.me/test-agent/runtime/tasks"
	"go.cloud.me/test-agent/runtime/tasks/taskstest"
	"go.cloud.me/test-agent/runtime/upgrade"
)

// logBuf collects the agent's log; it is dumped when a test fails and lets tests
// wait for "the agent has handled X" instead of sleeping.
type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type harness struct {
	t      *testing.T
	c      *fakegw.Center
	cfg    agent.Config
	fake   *taskstest.Fake
	priv   ed25519.PrivateKey
	root   string
	logs   *logBuf
	done   chan error
	cancel context.CancelFunc
}

func newHarness(t *testing.T, o fakegw.Options) *harness {
	if o.Tokens == nil {
		o.Tokens = map[string]string{"tok": "nAgent1"}
	}
	if o.Config.HeartbeatSec == 0 {
		o.Config.HeartbeatSec = 1
	}
	if len(o.Gateways) == 0 {
		// Without regional gateways the center's own endpoint is the one listed
		// gateway: an agent signs nothing on the fallback without a list.
		o.ListFallback = true
	}
	c := fakegw.Start(t, o)
	root := t.TempDir()
	prof, _ := platform.For(proto.PlatformLinux)
	prof.ConfigDir, prof.StateDir = filepath.Join(root, "etc"), filepath.Join(root, "var")
	prof.RunDir, prof.BinDir = filepath.Join(root, "run"), filepath.Join(root, "bin")
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	selfPath := filepath.Join(root, "pkg", "cloudme-test-agent")
	_ = os.MkdirAll(filepath.Dir(selfPath), 0o755)
	_ = os.WriteFile(selfPath, []byte("#!/bin/sh\necho v1.0.0\n"), 0o755)
	fake := &taskstest.Fake{}
	logs := &logBuf{}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("agent log:\n%s", logs)
		}
	})
	h := &harness{t: t, c: c, fake: fake, priv: priv, root: root, logs: logs}
	h.cfg = agent.Config{
		Profile: prof,
		Settings: settings.Settings{Token: "tok", CenterURL: c.URL, FallbackURL: c.Gateway("fallback").URL,
			Channel: "stable", UpgradeHealth: 2 * time.Minute, ClockWait: time.Second},
		Runner: fake, Traffic: func(proto.Task, proto.Result) int64 { return 1000 },
		Caps: []proto.Capability{proto.CapDNSTCP, proto.CapICMP4, proto.CapIPv4},
		Self: upgrade.Binary{Version: "v1.0.0", Path: selfPath}, Arch: proto.ArchAMD64,
		ReleaseKey: pub, TLS: &tls.Config{RootCAs: c.RootCAs},
		// The fake center listens on 127.0.0.1, which the production guard refuses.
		UpgradeChecker: netguardtest.Loopback(t, netip.MustParseAddr("127.0.0.1")),
		Log:            slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		BackoffMin:     10 * time.Millisecond, BackoffMax: 100 * time.Millisecond, LongWait: 200 * time.Millisecond,
		DisabledWait: 200 * time.Millisecond, DrainTimeout: 500 * time.Millisecond, StatusEvery: 50 * time.Millisecond,
		// A fixed self-measurement instead of the real one (perf_test.go tests it).
		MeasurePerf: func(context.Context) (proto.Perf, error) { return perfOf(1), nil },
	}
	return h
}

// start runs the agent in the background. The test cleanup stops it and waits
// until Run has returned, so no late write races with the removal of the
// temporary directory.
func (h *harness) start() {
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	cfg := h.cfg
	done, exited := make(chan error, 1), make(chan struct{})
	h.done = done
	go func() {
		done <- agent.Run(ctx, cfg)
		close(exited)
	}()
	h.t.Cleanup(func() {
		cancel()
		select {
		case <-exited:
		case <-time.After(15 * time.Second):
			h.t.Error("agent.Run did not return at cleanup")
		}
	})
}

func (h *harness) stop() error {
	h.cancel()
	return h.wait(10 * time.Second)
}

func (h *harness) wait(d time.Duration) error {
	select {
	case err := <-h.done:
		return err
	case <-time.After(d):
		// What it waits for: a lock, a flush of the disk (WriteStatus and Save do one each), a peer that says nothing.
		b := make([]byte, 1<<20)
		h.t.Fatalf("agent.Run did not return within %v; the goroutines:\n%s", d, b[:runtime.Stack(b, true)])
		return nil
	}
}

func (h *harness) session() *fakegw.Session {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := h.c.NextSession(ctx)
	if err != nil {
		h.t.Fatalf("no session: %v", err)
	}
	return s
}

func (h *harness) status() agent.Status {
	s, _ := agent.ReadStatus(filepath.Join(h.cfg.Profile.RunDir, agent.StatusFile))
	return s
}

func (h *harness) logged(substr string) bool { return strings.Contains(h.logs.String(), substr) }

func (h *harness) logCount(substr string) int { return strings.Count(h.logs.String(), substr) }

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func ctx10(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func newTask(id string, k proto.Kind, params string) proto.Task {
	return proto.Task{TaskID: id, TestID: "tTest1", Kind: k, Params: []byte(params),
		DeadlineUnixMs: time.Now().Add(time.Minute).UnixMilli()}
}

// offer serves a fake "binary" (a shell script printing ver) and returns a signed upgrade for it.
func (h *harness) offer(ver string) proto.Upgrade {
	h.t.Helper()
	content := []byte("#!/bin/sh\necho " + ver + "\n")
	h.c.PutFile("agent-"+ver, content)
	return h.signedOffer(ver, content)
}

// offerMissing is offer for a file the center does not serve: the offer is
// valid and signed, and its download is answered with HTTP 404.
func (h *harness) offerMissing(ver string) proto.Upgrade {
	h.t.Helper()
	return h.signedOffer(ver, []byte("#!/bin/sh\necho "+ver+"\n"))
}

func (h *harness) signedOffer(ver string, content []byte) proto.Upgrade {
	h.t.Helper()
	sum := sha256.Sum256(content)
	up := proto.Upgrade{Version: ver, Channel: "stable", URL: h.c.URL + "/dl/agent-" + ver,
		SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	sig, err := proto.SignUpgrade(h.priv, up, proto.PlatformLinux, proto.ArchAMD64)
	if err != nil {
		h.t.Fatalf("SignUpgrade: %v", err)
	}
	up.Signature = sig
	return up
}

func TestRegisterConnectAndRunTask(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.start()
	s := h.session()
	if s.Hello.NodeID != "nAgent1" || s.Hello.Platform != proto.PlatformLinux || s.Hello.Arch != proto.ArchAMD64 ||
		s.Hello.AgentVersion != "v1.0.0" || s.Hello.Channel != proto.ChannelStable ||
		!slices.Contains(s.Hello.Capabilities, proto.CapDNSTCP) {
		t.Fatalf("hello = %+v", s.Hello)
	}
	if regs := h.c.Registrations(); len(regs) != 1 || regs[0].Arch != proto.ArchAMD64 {
		t.Fatalf("registrations = %+v", regs)
	}
	if id, _ := identity.LoadOrCreate(h.cfg.Profile.ConfigDir); id.NodeID != "nAgent1" {
		t.Fatalf("identity not saved: %+v", id)
	}
	q := h.c.BootstrapQueries()[0]
	if q.Get("platform") != "linux" || q.Get("arch") != "amd64" || q.Get("version") != "v1.0.0" || q.Get("channel") != "stable" {
		t.Fatalf("bootstrap query = %v", q)
	}
	_ = s.SendTask(newTask("k1", proto.KindDNS, `{"name":"example.com"}`))
	f, err := s.WaitFor(ctx10(t), proto.TypeResult, "k1")
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := proto.Payload[proto.Result](f); r.Status != proto.StatusOK {
		t.Fatalf("result = %+v", r)
	}
	if _, err := s.WaitFor(ctx10(t), proto.TypeHeartbeat, ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "status connected, result confirmed", func() bool {
		st := h.status()
		return st.Connected && st.NodeID == "nAgent1" && st.BufferedResults == 0 && h.c.ResultAcks("k1") == 1
	})
	if err := h.stop(); err != nil {
		t.Fatalf("Run = %v, want nil after cancel", err)
	}
	if st := h.status(); st.Connected || st.Phase != "stopped" {
		t.Fatalf("status after stop = %+v", st)
	}
	if len(h.cfg.TLS.NextProtos) != 0 {
		t.Fatalf("the caller's TLS config was changed: NextProtos = %v (WebSockets need HTTP/1.1)", h.cfg.TLS.NextProtos)
	}
}

// Without result_ack (JetStream down) the result stays on the node and is
// resent after the next welcome.
func TestUnackedResultResentAfterReconnect(t *testing.T) {
	h := newHarness(t, fakegw.Options{NoResultAck: true})
	h.start()
	s1 := h.session()
	_ = s1.SendTask(newTask("k1", proto.KindDNS, `{"name":"example.com"}`))
	if _, err := s1.WaitFor(ctx10(t), proto.TypeResult, "k1"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "result kept", func() bool { return h.status().BufferedResults == 1 })
	h.c.SetResultAck(true) // JetStream is back
	s1.Close()
	s2 := h.session()
	if !slices.Equal(s2.Hello.BufferedTasks, []string{"k1"}) {
		t.Fatalf("hello.buffered_tasks = %v", s2.Hello.BufferedTasks)
	}
	if _, err := s2.WaitFor(ctx10(t), proto.TypeResult, "k1"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "confirmed after resend", func() bool {
		return h.c.ResultAcks("k1") == 1 && h.status().BufferedResults == 0
	})
	if n := h.c.ResultCount("k1"); n != 2 {
		t.Fatalf("result delivered %d times, want 2 (once per session)", n)
	}
	_ = h.stop()
}

// An unconfirmed result is dropped at the task deadline plus 10 minutes,
// measured on the center's clock. The agent's clock is shifted instead of
// waiting.
func TestUnackedResultExpires(t *testing.T) {
	h := newHarness(t, fakegw.Options{NoResultAck: true})
	var offset atomic.Int64
	h.cfg.Now = func() time.Time { return time.Now().Add(time.Duration(offset.Load())) }
	h.start()
	s1 := h.session()
	_ = s1.SendTask(newTask("k1", proto.KindDNS, `{"name":"example.com"}`)) // deadline: 1 minute from now
	if _, err := s1.WaitFor(ctx10(t), proto.TypeResult, "k1"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "result kept", func() bool { return h.status().BufferedResults == 1 })

	// Positive control: a reconnect inside the window resends the result.
	s1.Close()
	s2 := h.session()
	if !slices.Equal(s2.Hello.BufferedTasks, []string{"k1"}) {
		t.Fatalf("hello.buffered_tasks inside the window = %v", s2.Hello.BufferedTasks)
	}
	if _, err := s2.WaitFor(ctx10(t), proto.TypeResult, "k1"); err != nil {
		t.Fatal(err)
	}

	offset.Store(int64(12 * time.Minute)) // past deadline (1 min) + 10 min
	eventually(t, "result expired", func() bool { return h.status().BufferedResults == 0 })
	s2.Close()
	s3 := h.session()
	if len(s3.Hello.BufferedTasks) != 0 {
		t.Fatalf("hello.buffered_tasks after expiry = %v", s3.Hello.BufferedTasks)
	}
	// Give a (wrong) resend the chance to arrive before counting.
	if _, err := s3.WaitFor(ctx10(t), proto.TypeHeartbeat, ""); err != nil {
		t.Fatal(err)
	}
	if n := h.c.ResultCount("k1"); n != 2 {
		t.Fatalf("result delivered %d times, want 2 (the expired result is not resent)", n)
	}
	_ = h.stop()
}

func TestResultProducedWhileDisconnected(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	release := make(chan struct{})
	h.fake.Fn = taskstest.Blocking(release)
	h.start()
	s1 := h.session()
	_ = s1.SendTask(newTask("k1", proto.KindPing, `{"host":"example.com"}`))
	if _, err := s1.WaitFor(ctx10(t), proto.TypeAck, "k1"); err != nil {
		t.Fatal(err)
	}
	fb := h.c.Gateway("fallback")
	_ = fb.SetDown(true) // closes s1 and refuses reconnects
	close(release)
	eventually(t, "result buffered", func() bool { return h.status().BufferedResults == 1 })
	_ = fb.SetDown(false)
	s2 := h.session()
	if !slices.Equal(s2.Hello.BufferedTasks, []string{"k1"}) {
		t.Fatalf("hello.buffered_tasks = %v", s2.Hello.BufferedTasks)
	}
	if _, err := s2.WaitFor(ctx10(t), proto.TypeResult, "k1"); err != nil {
		t.Fatal(err)
	}
	if n := h.c.ResultCount("k1"); n != 1 {
		t.Fatalf("result delivered %d times", n)
	}
	eventually(t, "confirmed", func() bool { return h.status().BufferedResults == 0 })
	_ = h.stop()
}

// More buffered results than hello.buffered_tasks can list: the hello lists the
// oldest 256, and after welcome every one of them is resent (the flush runs off
// the read goroutine, which must keep reading the center's frames meanwhile).
func TestManyBufferedResultsAreResent(t *testing.T) {
	const total = 280
	h := newHarness(t, fakegw.Options{NoResultAck: true})
	h.start()
	s1 := h.session()
	for batch := 0; batch < total; batch += 10 {
		for i := batch; i < batch+10 && i < total; i++ {
			_ = s1.SendTask(newTask(fmt.Sprintf("t%04d", i), proto.KindDNS, `{"name":"example.com"}`))
		}
		// Results of one batch may arrive in any order: poll instead of WaitFor,
		// which drops the frames it skips.
		eventually(t, "batch results", func() bool {
			for i := batch; i < batch+10 && i < total; i++ {
				if h.c.ResultCount(fmt.Sprintf("t%04d", i)) != 1 {
					return false
				}
			}
			return true
		})
	}
	eventually(t, "all results buffered", func() bool { return h.status().BufferedResults == total })
	h.c.SetResultAck(true)
	s1.Close()
	s2 := h.session()
	// The ten tasks of a batch run at once and their results are buffered in the
	// order they finish, so "oldest first" holds batch by batch: the 256 oldest
	// are batches 0-24 complete and six results of batch 25, in batch order.
	got := s2.Hello.BufferedTasks
	if len(got) != proto.MaxBufferedTaskIDs {
		t.Fatalf("hello lists %d buffered tasks, want %d", len(got), proto.MaxBufferedTaskIDs)
	}
	seen, lastBatch := map[string]bool{}, 0
	for i, id := range got {
		var n int
		if _, err := fmt.Sscanf(id, "t%04d", &n); err != nil || seen[id] {
			t.Fatalf("hello buffered_tasks[%d] = %q: unexpected or repeated", i, id)
		}
		seen[id] = true
		if n/10 < lastBatch {
			t.Fatalf("hello buffered_tasks not oldest first: %q (batch %d) after batch %d", id, n/10, lastBatch)
		}
		lastBatch = n / 10
	}
	for i := 0; i < 250; i++ {
		if id := fmt.Sprintf("t%04d", i); !seen[id] {
			t.Fatalf("hello lacks %s, one of the 250 oldest results", id)
		}
	}
	if lastBatch != 25 {
		t.Fatalf("the newest listed result is of batch %d, want 25", lastBatch)
	}
	eventually(t, "every result resent and confirmed", func() bool {
		for i := 0; i < total; i++ {
			id := fmt.Sprintf("t%04d", i)
			if h.c.ResultCount(id) != 2 || h.c.ResultAcks(id) != 1 {
				return false
			}
		}
		return h.status().BufferedResults == 0
	})
	_ = h.stop()
}

func TestFailoverAcrossGatewaysThenFallback(t *testing.T) {
	h := newHarness(t, fakegw.Options{Gateways: []string{"hk", "eu", "us", "sg", "la"}})
	rank := map[string]time.Duration{h.c.Gateway("sg").URL: 10 * time.Millisecond, h.c.Gateway("hk").URL: 20 * time.Millisecond}
	h.cfg.Prober = func(ctx context.Context, c gwselect.Candidate) (time.Duration, error) {
		if d, ok := rank[c.URL]; ok {
			return d, nil
		}
		return 0, errors.New("unreachable")
	}
	for _, id := range []string{"sg", "eu", "us", "la"} {
		_ = h.c.Gateway(id).SetDown(true)
	}
	h.start()
	if s := h.session(); s.Gateway != "hk" {
		t.Fatalf("first session on %s, want hk", s.Gateway)
	}
	_ = h.c.Gateway("hk").SetDown(true)
	if s := h.session(); s.Gateway != "fallback" {
		t.Fatalf("second session on %s, want fallback", s.Gateway)
	}
	_ = h.stop()
}

// With every path in order the agent connects over a gateway's domain URL, not
// over its IP-direct address.
func TestDomainPathIsPreferred(t *testing.T) {
	h := newHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"}})
	h.start()
	s := h.session()
	if s.Direct || (s.Gateway != "hk" && s.Gateway != "eu") {
		t.Fatalf("session on %s direct=%v, want a regional gateway over its domain URL", s.Gateway, s.Direct)
	}
	_ = h.stop()
}

// The domain names are blocked and the fallback is down: the agent reaches a
// gateway by IP, with the certificate pinned by the bootstrap.
func TestIPDirectWhenDomainsAreBlocked(t *testing.T) {
	h := newHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"}})
	for _, id := range []string{"hk", "eu"} {
		_ = h.c.Gateway(id).SetDomainDown(true)
	}
	_ = h.c.Gateway("fallback").SetDown(true)
	h.start()
	s := h.session()
	if !s.Direct || (s.Gateway != "hk" && s.Gateway != "eu") {
		t.Fatalf("session on %s direct=%v, want an IP-direct session on a regional gateway", s.Gateway, s.Direct)
	}
	eventually(t, "status connected", func() bool { st := h.status(); return st.Connected && st.GatewayID == s.Gateway })
	_ = h.stop()
}

// The center cannot be reached for bootstrap, every domain and the fallback are
// blocked: a fresh process (same state directory) still connects over IP, from
// the addresses and pins cached by the first run.
func TestCacheOnlyOperation(t *testing.T) {
	h := newHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"}})
	h.start()
	_ = h.session()
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	cached, err := centerapi.LoadCache(filepath.Join(h.cfg.Profile.StateDir, "bootstrap.json"))
	if err != nil || len(cached.Gateways) != 2 || len(cached.Gateways[0].Addrs) != 1 || cached.Gateways[0].CertPin == "" {
		t.Fatalf("bootstrap cache = %+v (%v)", cached, err)
	}

	h.c.SetBootstrapDown(true)
	for _, id := range []string{"hk", "eu"} {
		_ = h.c.Gateway(id).SetDomainDown(true)
	}
	_ = h.c.Gateway("fallback").SetDown(true)
	before := len(h.c.BootstrapQueries())
	h.start()
	s := h.session()
	if !s.Direct {
		t.Fatalf("session on %s over the domain path, want IP-direct", s.Gateway)
	}
	if n := len(h.c.BootstrapQueries()); n <= before {
		t.Fatalf("the agent did not even try the bootstrap (%d queries)", n)
	}
	_ = h.stop()
}

// A pin that does not match the gateway's certificate is never accepted. The
// agent ends on the fallback and no IP-direct session is ever established.
func TestWrongPinIsNotUsed(t *testing.T) {
	h := newHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"}})
	wrong := sha256.Sum256([]byte("not the gateway's key"))
	b := proto.Bootstrap{FallbackURL: h.c.Gateway("fallback").URL}
	for _, id := range []string{"hk", "eu"} {
		g := h.c.Gateway(id)
		if g.CertPin == base64.StdEncoding.EncodeToString(wrong[:]) {
			t.Fatal("test pin equals the real pin")
		}
		b.Gateways = append(b.Gateways, proto.GatewayInfo{ID: id, URL: g.URL, Region: id,
			Addrs: []string{g.DirectAddr}, CertPin: base64.StdEncoding.EncodeToString(wrong[:])})
		_ = g.SetDomainDown(true)
	}
	_ = os.MkdirAll(h.cfg.Profile.StateDir, 0o700)
	if err := centerapi.SaveCache(filepath.Join(h.cfg.Profile.StateDir, "bootstrap.json"), b); err != nil {
		t.Fatal(err)
	}
	h.c.SetBootstrapDown(true) // the wrong pins come from the cache
	h.start()
	s := h.session()
	if s.Gateway != "fallback" || s.Direct {
		t.Fatalf("session on %s direct=%v, want the fallback", s.Gateway, s.Direct)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if extra, err := h.c.NextSession(ctx); err == nil {
		t.Fatalf("a second session was established: %s direct=%v", extra.Gateway, extra.Direct)
	}
	_ = h.stop()
}

// A bootstrap without gateways is used for this round (its fallback applies)
// but must not replace a good cache.
func TestEmptyBootstrapDoesNotReplaceCache(t *testing.T) {
	h := newHarness(t, fakegw.Options{Gateways: []string{"eu"}})
	h.c.SetActiveGateways([]string{}) // the center lists no gateways
	// The fallback is served by hk, the gateway of the cached list (an agent
	// signs only a challenge of a listed gateway on the fallback).
	h.c.SetFallbackGateway("hk")
	cache := filepath.Join(h.cfg.Profile.StateDir, "bootstrap.json")
	_ = os.MkdirAll(h.cfg.Profile.StateDir, 0o700)
	good := proto.Bootstrap{FallbackURL: h.c.Gateway("fallback").URL, Gateways: []proto.GatewayInfo{
		{ID: "hk", URL: "wss://127.0.0.1:1/v1/ws", Region: "hk"}}}
	if err := centerapi.SaveCache(cache, good); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(cache)
	if err != nil {
		t.Fatal(err)
	}
	h.start()
	if s := h.session(); s.Gateway != "fallback" {
		t.Fatalf("session on %s, want the fallback", s.Gateway)
	}
	after, err := os.ReadFile(cache)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("the bootstrap cache changed: %v\nbefore: %s\nafter: %s", err, before, after)
	}
	if !h.logged("no gateways") {
		t.Fatal("no warning about the empty bootstrap")
	}
	_ = h.stop()
}

func TestProtocolVersionThenBootstrapUpgrade(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.c.RejectProtocol(true)
	h.start()
	eventually(t, "first bootstrap", func() bool { return len(h.c.BootstrapQueries()) >= 1 })
	up := h.offer("v2.0.0")
	h.c.SetBootstrapUpgrade(&up, "v2.0.0")
	if err := h.wait(10 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart", err)
	}
	if n := len(h.c.BootstrapQueries()); n < 2 {
		t.Fatalf("bootstrap fetched %d times; the agent must re-fetch after protocol_version", n)
	}
	st, _ := upgrade.LoadState(h.cfg.Profile.BinDir)
	if st.Current == nil || st.Current.Version != "v2.0.0" || st.Pending == nil {
		t.Fatalf("state = %+v", st)
	}
}

// The gateway pushes the upgrade right after welcome.
func TestPushedUpgradeAfterWelcome(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	up := h.offer("v2.0.0")
	h.c.SetPushUpgrade(&up)
	h.start()
	if err := h.wait(10 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart", err)
	}
	st, _ := upgrade.LoadState(h.cfg.Profile.BinDir)
	if st.Current == nil || st.Current.Version != "v2.0.0" || st.Pending == nil {
		t.Fatalf("state = %+v", st)
	}
}

// Without Config.UpgradeChecker the agent guards upgrade downloads with the
// production netguard: the center here is 127.0.0.1, which that guard refuses,
// so the pushed upgrade fails as download_failed and the center sees no request,
// while the session itself (not routed through the guard) is up.
func TestUpgradeDownloadUsesProductionGuardByDefault(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.cfg.UpgradeChecker = nil
	up := h.offer("v2.0.0")
	h.c.SetPushUpgrade(&up)
	h.start()
	_ = h.session()
	eventually(t, "the failed download reported", func() bool {
		st, _ := upgrade.LoadState(h.cfg.Profile.BinDir)
		return st.Report != nil && st.Report.Outcome == proto.UpgradeFailed && st.Report.Reason == "download_failed"
	})
	if n := h.c.Downloads("agent-v2.0.0"); n != 0 {
		t.Fatalf("the blocked center address was contacted for the download %d times", n)
	}
	st, _ := upgrade.LoadState(h.cfg.Profile.BinDir)
	if st.Current != nil || st.Pending != nil {
		t.Fatalf("state = %+v: nothing may be installed", st)
	}
	select {
	case err := <-h.done:
		t.Fatalf("Run returned %v: a refused download must not restart the agent", err)
	case <-time.After(200 * time.Millisecond):
	}
	_ = h.stop()
}

// fixedResolver answers every lookup with one address.
type fixedResolver struct{ addr netip.Addr }

func (r fixedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{r.addr}, nil
}

// When the production guard refuses the upgrade download because the resolver
// returned a reserved address (OpenClash fake-ip answers from 198.18.0.0/15),
// the rejection stays, and status.json says why in last_error; any other block
// names its reason. The center's host here is "localhost", so that the download
// has a name to resolve; the resolver is injected through
// Config.UpgradeResolver.
func TestBlockedUpgradeDownloadIsExplainedInStatus(t *testing.T) {
	cases := []struct{ name, answer, want string }{
		{"fake-ip", "198.18.0.1", "upgrade download blocked: resolver returned a reserved address (fake-ip DNS?)"},
		{"fake-ip, end of the range", "198.19.255.254", "upgrade download blocked: resolver returned a reserved address (fake-ip DNS?)"},
		{"private", "10.1.2.3", "upgrade download blocked: private"},
		{"loopback", "127.0.0.1", "upgrade download blocked: loopback"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, fakegw.Options{PublicHost: "localhost"})
			h.cfg.UpgradeChecker = nil // the production guard
			h.cfg.UpgradeResolver = fixedResolver{netip.MustParseAddr(tc.answer)}
			up := h.offer("v2.0.0")
			h.c.SetPushUpgrade(&up)
			h.start()
			_ = h.session()
			eventually(t, "the blocked download explained", func() bool { return h.status().LastError == tc.want })
			eventually(t, "the failed download reported", func() bool {
				st, _ := upgrade.LoadState(h.cfg.Profile.BinDir)
				return st.Report != nil && st.Report.Outcome == proto.UpgradeFailed && st.Report.Reason == "download_failed"
			})
			if n := h.c.Downloads("agent-v2.0.0"); n != 0 {
				t.Fatalf("the center was contacted for the download %d times", n)
			}
			if st := h.status(); st.LastError != tc.want || !st.Connected {
				t.Fatalf("status = %+v", st)
			}
			select {
			case err := <-h.done:
				t.Fatalf("Run returned %v: a refused download must not restart the agent", err)
			case <-time.After(200 * time.Millisecond):
			}
			if st := h.status(); st.LastError != tc.want {
				t.Fatalf("last_error = %q after a while, want %q", st.LastError, tc.want)
			}
			_ = h.stop()
		})
	}
}

// switchResolver answers every lookup with the address set last, so that a test
// can change what the node's resolver says while the agent runs.
type switchResolver struct{ addr atomic.Pointer[netip.Addr] }

func newSwitchResolver(addr string) *switchResolver {
	r := &switchResolver{}
	r.set(addr)
	return r
}

func (r *switchResolver) set(addr string) {
	a := netip.MustParseAddr(addr)
	r.addr.Store(&a)
}

func (r *switchResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{*r.addr.Load()}, nil
}

// holdsLastError fails the test unless status.json's last_error is want, and the
// agent connected, at every look during d (the status file is rewritten every
// 50 ms).
func (h *harness) holdsLastError(want string, d time.Duration) {
	h.t.Helper()
	for deadline := time.Now().Add(d); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		st, err := agent.ReadStatus(filepath.Join(h.cfg.Profile.RunDir, agent.StatusFile))
		if err != nil || !st.Connected || st.LastError != want {
			h.t.Fatalf("status = %+v (read error: %v), want a connected node with last_error %q", st, err, want)
		}
	}
}

// The explanation of a blocked upgrade download must not vanish when the agent
// connects. An offer in the bootstrap answer is applied before the session
// exists, welcome used to reset last_error, and the gateway's push right after
// welcome is turned down quietly by the upgrader's one-hour block of the
// version, so nothing would say why the node never upgrades. The note is kept
// in memory and put back at every welcome.
func TestBlockedBootstrapUpgradeExplanationSurvivesWelcomeAndReconnect(t *testing.T) {
	const want = "upgrade download blocked: resolver returned a reserved address (fake-ip DNS?)"
	h := newHarness(t, fakegw.Options{PublicHost: "localhost"})
	h.cfg.UpgradeChecker = nil // the production guard
	h.cfg.UpgradeResolver = fixedResolver{netip.MustParseAddr("198.18.0.1")}
	up := h.offer("v2.0.0")
	h.c.SetBootstrapUpgrade(&up, "") // applied before the first connection
	h.c.SetPushUpgrade(&up)          // and offered again right after each welcome
	h.start()
	s1 := h.session()
	// The push after welcome was looked at and turned down quietly (the blocked
	// attempt itself is logged as "upgrade not applied").
	eventually(t, "the re-pushed offer turned down", func() bool { return h.logged("upgrade offer not installed") })
	h.holdsLastError(want, 300*time.Millisecond)

	// A new session: bootstrap and push offer the same version again, which the
	// upgrader skips quietly; welcome puts the note back.
	turnedDown := h.logCount("upgrade offer not installed")
	s1.Close()
	_ = h.session()
	eventually(t, "both offers of the second round turned down", func() bool {
		return h.logCount("upgrade offer not installed") >= turnedDown+2
	})
	h.holdsLastError(want, 300*time.Millisecond)
	if n := h.c.Downloads("agent-v2.0.0"); n != 0 {
		t.Fatalf("the center was contacted for the download %d times", n)
	}
	select {
	case err := <-h.done:
		t.Fatalf("Run returned %v: a refused download must not restart the agent", err)
	default:
	}
	_ = h.stop()
}

// The note lives until an upgrade attempt gets past the guard: a quiet skip
// keeps it, a later refusal replaces it, and a download that reached the
// network (here answered with 404) clears it, in status.json and for all later
// welcomes.
func TestUpgradeBlockNoteLifecycle(t *testing.T) {
	const fakeIP = "upgrade download blocked: resolver returned a reserved address (fake-ip DNS?)"
	const private = "upgrade download blocked: private"
	h := newHarness(t, fakegw.Options{PublicHost: "localhost"})
	// The default checker is a guard that lets 127.0.0.1 through, like the
	// production one in every other respect; the resolver decides who is refused.
	res := newSwitchResolver("198.18.0.1")
	h.cfg.UpgradeResolver = res
	first := h.offer("v2.0.0")
	h.c.SetPushUpgrade(&first)
	h.start()
	s1 := h.session()
	eventually(t, "the fake-ip block explained", func() bool { return h.status().LastError == fakeIP })

	// A later refusal replaces the note.
	res.set("10.1.2.3")
	if err := s1.Send(proto.TypeUpgrade, h.offer("v3.0.0")); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the newer block explained", func() bool { return h.status().LastError == private })

	// A reconnect: the gateway pushes v2.0.0 again, skipped quietly (blocked for an
	// hour); welcome puts the newest note back, not the first one.
	turnedDown := h.logCount("upgrade offer not installed")
	s1.Close()
	s2 := h.session()
	eventually(t, "the re-push turned down", func() bool { return h.logCount("upgrade offer not installed") > turnedDown })
	h.holdsLastError(private, 300*time.Millisecond)

	// The resolver is fine now and the next offer's download reaches the center,
	// which does not have the file: the attempt is past the guard.
	res.set("127.0.0.1")
	if err := s2.Send(proto.TypeUpgrade, h.offerMissing("v4.0.0")); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the download reached the center", func() bool { return h.c.Downloads("agent-v4.0.0") == 1 })
	eventually(t, "the note cleared", func() bool { return h.status().LastError == "" })

	// Cleared for good: the next welcome does not bring it back.
	turnedDown = h.logCount("upgrade offer not installed")
	s2.Close()
	_ = h.session()
	eventually(t, "the re-push turned down", func() bool { return h.logCount("upgrade offer not installed") > turnedDown })
	h.holdsLastError("", 300*time.Millisecond)
	select {
	case err := <-h.done:
		t.Fatalf("Run returned %v: no upgrade was installed", err)
	default:
	}
	_ = h.stop()
}

// An offer that fails before it reaches the network says nothing about the
// version the guard refused: the note stays, in status.json and across the next
// welcome, while the version the guard refused stays blocked for an hour. (An
// offer with a bad signature makes the agent fetch the release key chain; the
// guard refuses that fetch for the same reason, so the note it brings is the
// same.)
func TestUpgradeBlockNoteSurvivesOffersThatNeverReachTheGuard(t *testing.T) {
	const fakeIP = "upgrade download blocked: resolver returned a reserved address (fake-ip DNS?)"
	resign := func(h *harness, up proto.Upgrade) proto.Upgrade {
		sig, err := proto.SignUpgrade(h.priv, up, proto.PlatformLinux, proto.ArchAMD64)
		if err != nil {
			t.Fatalf("SignUpgrade: %v", err)
		}
		up.Signature = sig
		return up
	}
	cases := []struct {
		name, reason string
		offer        func(h *harness) proto.Upgrade
	}{
		{"bad signature", "bad_signature", func(h *harness) proto.Upgrade {
			up := h.offer("v3.0.0")
			up.Signature = h.offer("v3.0.1").Signature // valid, but for another offer
			return up
		}},
		{"beta offer to a stable node", "channel_mismatch", func(h *harness) proto.Upgrade {
			up := h.offer("v3.0.0")
			up.Channel = proto.ChannelBeta
			return resign(h, up)
		}},
		{"bad origin", "bad_origin", func(h *harness) proto.Upgrade {
			up := h.offer("v3.0.0")
			up.URL = "https://download.invalid/dl/agent-v3.0.0"
			return resign(h, up)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, fakegw.Options{PublicHost: "localhost"})
			h.cfg.UpgradeResolver = fixedResolver{netip.MustParseAddr("198.18.0.1")}
			first := h.offer("v2.0.0")
			h.c.SetPushUpgrade(&first)
			h.start()
			s1 := h.session()
			eventually(t, "the fake-ip block explained", func() bool { return h.status().LastError == fakeIP })

			if err := s1.Send(proto.TypeUpgrade, tc.offer(h)); err != nil {
				t.Fatal(err)
			}
			// The refusal is reported (status.json and the next hello carry it), but
			// from memory: an offer refused before any download writes nothing to disk.
			eventually(t, "the offer refused before any download", func() bool {
				r := h.status().LastUpgrade
				return r != nil && r.ToVersion != "v2.0.0" && r.Reason == tc.reason
			})
			h.holdsLastError(fakeIP, 300*time.Millisecond)

			turnedDown := h.logCount("upgrade offer not installed")
			s1.Close()
			_ = h.session()
			eventually(t, "the re-push turned down", func() bool { return h.logCount("upgrade offer not installed") > turnedDown })
			h.holdsLastError(fakeIP, 300*time.Millisecond)
			if n := h.c.Downloads("agent-v2.0.0") + h.c.Downloads("agent-v3.0.0"); n != 0 {
				t.Fatalf("the center was contacted for the download %d times", n)
			}
			_ = h.stop()
		})
	}
}

// An upgrade that installs clears the note too: the restart is under way, and
// the last status.json the old process writes must not still blame the download.
// (The note is in memory, the next process starts without it.) The restart makes
// the clearing observable through the final status.json.
func TestUpgradeBlockNoteClearedByInstall(t *testing.T) {
	const fakeIP = "upgrade download blocked: resolver returned a reserved address (fake-ip DNS?)"
	h := newHarness(t, fakegw.Options{PublicHost: "localhost"})
	res := newSwitchResolver("198.18.0.1")
	h.cfg.UpgradeResolver = res
	first := h.offer("v2.0.0")
	h.c.SetPushUpgrade(&first)
	h.start()
	s1 := h.session()
	eventually(t, "the fake-ip block explained", func() bool { return h.status().LastError == fakeIP })
	h.holdsLastError(fakeIP, 200*time.Millisecond)

	res.set("127.0.0.1")
	if err := s1.Send(proto.TypeUpgrade, h.offer("v3.0.0")); err != nil {
		t.Fatal(err)
	}
	if err := h.wait(10 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart", err)
	}
	st, _ := upgrade.LoadState(h.cfg.Profile.BinDir)
	if st.Current == nil || st.Current.Version != "v3.0.0" || st.Pending == nil {
		t.Fatalf("state = %+v", st)
	}
	if got := h.status(); got.Phase != "stopped" || got.LastError != "" {
		t.Fatalf("status after the restart = %+v, want stopped without last_error", got)
	}
}

// hello.channel carries the owner's channel (the gateway pushes by it).
func TestBetaChannelInHelloAndBootstrap(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.cfg.Settings.Channel = proto.ChannelBeta
	h.start()
	if s := h.session(); s.Hello.Channel != proto.ChannelBeta {
		t.Fatalf("hello.channel = %q, want beta", s.Hello.Channel)
	}
	if q := h.c.BootstrapQueries()[0]; q.Get("channel") != proto.ChannelBeta {
		t.Fatalf("bootstrap channel = %q", q.Get("channel"))
	}
	_ = h.stop()
}

func TestDuplicateSessionWaitsLong(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.cfg.LongWait = 1500 * time.Millisecond
	h.start()
	s := h.session()
	_ = s.SendError(proto.CodeDuplicateSession, "another process uses this identity")
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	if _, err := h.c.NextSession(ctx); err == nil {
		t.Fatal("reconnected right after duplicate_session")
	}
	_ = h.session() // after LongWait it tries again
	_ = h.stop()
}

func TestUpgradeFrameDrainsAndRestarts(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.fake.Fn = taskstest.Blocking(make(chan struct{})) // never finishes by itself
	h.start()
	s := h.session()
	_ = s.SendTask(newTask("k1", proto.KindPing, `{"host":"example.com"}`))
	if _, err := s.WaitFor(ctx10(t), proto.TypeAck, "k1"); err != nil {
		t.Fatal(err)
	}
	_ = s.Send(proto.TypeUpgrade, h.offer("v2.0.0"))
	f, err := s.WaitFor(ctx10(t), proto.TypeResult, "k1")
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := proto.Payload[proto.Result](f); r.Status != proto.StatusCancelled {
		t.Fatalf("drained task = %+v", r)
	}
	if err := h.wait(10 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart", err)
	}
}

// A restart while connected waits (at most 5 s) for the result_ack of the
// results it still holds, so a result produced just before the restart is
// acknowledged before the process exits instead of being sent once more by the
// next one.
func TestRestartWaitsForResultAcks(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.c.SetResultAckDelay(300 * time.Millisecond)
	release := make(chan struct{})
	h.fake.Fn = taskstest.Blocking(release)
	h.start()
	s := h.session()
	_ = s.SendTask(newTask("k1", proto.KindPing, `{"host":"example.com"}`))
	if _, err := s.WaitFor(ctx10(t), proto.TypeAck, "k1"); err != nil {
		t.Fatal(err)
	}
	_ = s.Send(proto.TypeUpgrade, h.offer("v2.0.0"))
	eventually(t, "the upgrade installed", func() bool { return h.logged("upgrade installed") })
	close(release) // the task ends during the drain: its result goes out right before the restart
	if _, err := s.WaitFor(ctx10(t), proto.TypeResult, "k1"); err != nil {
		t.Fatal(err)
	}
	if err := h.wait(10 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart", err)
	}
	if n := h.c.ResultAcks("k1"); n != 1 {
		t.Fatalf("result_acks of k1 = %d, want 1", n)
	}
	if st := h.status(); st.BufferedResults != 0 {
		t.Fatalf("status after the restart = %+v, want no unacknowledged result", st)
	}
}

// The wait for result_acks before a restart never takes longer than 5 s: a
// gateway that does not acknowledge (JetStream down) delays the restart by at
// most that.
func TestRestartWaitForResultAcksIsBounded(t *testing.T) {
	h := newHarness(t, fakegw.Options{NoResultAck: true})
	h.start()
	s := h.session()
	_ = s.SendTask(newTask("k1", proto.KindDNS, `{"name":"example.com"}`))
	if _, err := s.WaitFor(ctx10(t), proto.TypeResult, "k1"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_ = s.Send(proto.TypeUpgrade, h.offer("v2.0.0"))
	if err := h.wait(15 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart", err)
	}
	if d := time.Since(start); d > 5*time.Second+h.cfg.DrainTimeout+3*time.Second {
		t.Fatalf("restart took %v", d)
	}
	if st := h.status(); st.BufferedResults != 1 {
		t.Fatalf("status = %+v, want the unacknowledged result still buffered", st)
	}
}

func TestHealthWindowRollbackAndReport(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	bin := h.cfg.Profile.BinDir
	_ = os.MkdirAll(bin, 0o755)
	v2 := filepath.Join(bin, upgrade.BinaryPrefix+"v2.0.0")
	_ = os.WriteFile(v2, []byte("#!/bin/sh\necho v2.0.0\n"), 0o755)
	v1 := h.cfg.Self
	_ = upgrade.SaveState(bin, upgrade.State{Format: 1, Current: &upgrade.Binary{Version: "v2.0.0", Path: v2},
		Previous: &v1, Pending: &upgrade.Pending{Version: "v2.0.0", FromVersion: "v1.0.0",
			DeadlineUnixMs: time.Now().Add(time.Hour).UnixMilli()}})
	h.c.RejectVersion("v2.0.0", true) // the new version cannot reach the center
	h.cfg.Self = upgrade.Binary{Version: "v2.0.0", Path: v2}
	h.cfg.Settings.UpgradeHealth = 300 * time.Millisecond
	h.start()
	if err := h.wait(10 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart", err)
	}
	st, _ := upgrade.LoadState(bin)
	if st.Current == nil || st.Current.Version != "v1.0.0" || st.Report == nil || st.Report.Reason != "no_welcome" {
		t.Fatalf("state = %+v", st)
	}

	// The old version starts again and reports the rollback in its hello. The
	// gateway keeps pushing v2.0.0 after welcome; it must not be installed again
	// (blocked for 24 h), so the agent stays up.
	h.cfg.Self = v1
	again := h.offer("v2.0.0")
	h.c.SetPushUpgrade(&again)
	h.start()
	s := h.session()
	if s.Hello.LastUpgrade == nil || s.Hello.LastUpgrade.Outcome != proto.UpgradeRolledBack || s.Hello.LastUpgrade.ToVersion != "v2.0.0" {
		t.Fatalf("hello.last_upgrade = %+v", s.Hello.LastUpgrade)
	}
	eventually(t, "report cleared after welcome", func() bool {
		st, _ := upgrade.LoadState(bin)
		return st.Report == nil
	})
	// Positive signal that the pushed offer was looked at and turned down (not
	// merely that the push has not been processed yet).
	eventually(t, "pushed upgrade turned down", func() bool { return h.logged("upgrade offer not installed") })
	select {
	case err := <-h.done:
		t.Fatalf("Run returned %v: the rolled-back version was installed again", err)
	case <-time.After(300 * time.Millisecond):
	}
	if n := h.c.Downloads("agent-v2.0.0"); n != 0 {
		t.Fatalf("rolled-back version downloaded %d times", n)
	}
	_ = h.stop()
}

// The running binary is an upgrade that has not reached welcome yet. At welcome
// it is confirmed first, and only then does the pushed next upgrade get
// through: the upgrader turns offers down while the running binary is pending.
func TestWelcomeConfirmsBeforePushedUpgrade(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	bin := h.cfg.Profile.BinDir
	_ = os.MkdirAll(bin, 0o755)
	v1 := h.cfg.Self
	v2 := filepath.Join(bin, upgrade.BinaryPrefix+"v2.0.0")
	_ = os.WriteFile(v2, []byte("#!/bin/sh\necho v2.0.0\n"), 0o755)
	if err := upgrade.SaveState(bin, upgrade.State{Format: 1, Current: &upgrade.Binary{Version: "v2.0.0", Path: v2},
		Previous: &v1, Pending: &upgrade.Pending{Version: "v2.0.0", FromVersion: "v1.0.0",
			DeadlineUnixMs: time.Now().Add(time.Hour).UnixMilli()}}); err != nil {
		t.Fatal(err)
	}
	h.cfg.Self = upgrade.Binary{Version: "v2.0.0", Path: v2}
	next := h.offer("v3.0.0")
	h.c.SetPushUpgrade(&next)
	h.start()
	if err := h.wait(10 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart (v3.0.0 installed after v2.0.0 was confirmed)", err)
	}
	st, _ := upgrade.LoadState(bin)
	if st.Current == nil || st.Current.Version != "v3.0.0" || st.Previous == nil || st.Previous.Version != "v2.0.0" ||
		st.Pending == nil || st.Pending.Version != "v3.0.0" {
		t.Fatalf("state = %+v", st)
	}
}

// A new version that cannot get past registration (it cannot read its identity,
// has no token, or its token is refused) never reaches welcome. The health
// window still runs, so it rolls back instead of waiting offline for an owner
// who has no reason to look at the old version's problem.
func TestPendingUpgradeRollsBackWhenBlockedBeforeWelcome(t *testing.T) {
	cases := []struct {
		name  string
		setup func(h *harness)
		phase string
	}{
		{"corrupt identity", func(h *harness) {
			_ = os.MkdirAll(h.cfg.Profile.ConfigDir, 0o700)
			_ = os.WriteFile(filepath.Join(h.cfg.Profile.ConfigDir, identity.FileName), []byte("{broken"), 0o600)
		}, "identity_error"},
		{"no token", func(h *harness) { h.cfg.Settings.Token = "" }, "need_token"},
		{"token refused", func(h *harness) { h.cfg.Settings.Token = "nope" }, "token_rejected"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, fakegw.Options{})
			bin := h.cfg.Profile.BinDir
			_ = os.MkdirAll(bin, 0o755)
			v1 := h.cfg.Self
			v2 := filepath.Join(bin, upgrade.BinaryPrefix+"v2.0.0")
			_ = os.WriteFile(v2, []byte("#!/bin/sh\necho v2.0.0\n"), 0o755)
			if err := upgrade.SaveState(bin, upgrade.State{Format: 1, Current: &upgrade.Binary{Version: "v2.0.0", Path: v2},
				Previous: &v1, Pending: &upgrade.Pending{Version: "v2.0.0", FromVersion: "v1.0.0",
					DeadlineUnixMs: time.Now().Add(time.Hour).UnixMilli()}}); err != nil {
				t.Fatal(err)
			}
			h.cfg.Self = upgrade.Binary{Version: "v2.0.0", Path: v2}
			h.cfg.Settings.UpgradeHealth = 300 * time.Millisecond
			tc.setup(h)
			h.start()
			if err := h.wait(10 * time.Second); !errors.Is(err, agent.ErrRestart) {
				t.Fatalf("Run = %v, want ErrRestart (rollback after the health window)", err)
			}
			if st := h.status(); st.Phase != "stopped" && st.Phase != tc.phase {
				t.Fatalf("phase = %q, want %q or stopped", st.Phase, tc.phase)
			}
			st, _ := upgrade.LoadState(bin)
			if st.Current == nil || st.Current.Version != "v1.0.0" || st.Pending != nil ||
				st.Report == nil || st.Report.Outcome != proto.UpgradeRolledBack || st.Report.Reason != "no_welcome" {
				t.Fatalf("state = %+v report = %+v", st, st.Report)
			}
		})
	}
}

// state.json is not trusted to be small: the hello carries a cut copy of the
// upgrade report, and the stored one is still cleared after welcome.
func TestHelloUpgradeReportIsBounded(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	bin := h.cfg.Profile.BinDir
	_ = os.MkdirAll(bin, 0o755)
	long := strings.Repeat("r", 5000)
	if err := upgrade.SaveState(bin, upgrade.State{Format: 1, Report: &proto.UpgradeReport{FromVersion: "v1.0.0",
		ToVersion: "v2.0.0", Outcome: proto.UpgradeFailed, Reason: long, AtUnixMs: 1}}); err != nil {
		t.Fatal(err)
	}
	h.start()
	s := h.session()
	if r := s.Hello.LastUpgrade; r == nil || r.ToVersion != "v2.0.0" || len(r.Reason) != 64 {
		t.Fatalf("hello.last_upgrade = %+v", r)
	}
	eventually(t, "stored report cleared", func() bool {
		st, _ := upgrade.LoadState(bin)
		return st.Report == nil
	})
	_ = h.stop()
}

func TestTokenProblemsBlockWithoutExiting(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.cfg.Settings.Token = "nope"
	h.start()
	eventually(t, "token_rejected", func() bool { return h.status().Phase == "token_rejected" })
	select {
	case err := <-h.done:
		t.Fatalf("Run returned %v; it must wait for the owner instead", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}

	h2 := newHarness(t, fakegw.Options{})
	h2.cfg.Settings.Token = ""
	h2.start()
	eventually(t, "need_token", func() bool { return h2.status().Phase == "need_token" })
	_ = h2.stop()
}

func TestCorruptIdentityBlocksWithoutExiting(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	_ = os.MkdirAll(h.cfg.Profile.ConfigDir, 0o700)
	_ = os.WriteFile(filepath.Join(h.cfg.Profile.ConfigDir, identity.FileName), []byte("{broken"), 0o600)
	h.start()
	eventually(t, "identity_error", func() bool { return h.status().Phase == "identity_error" })
	select {
	case err := <-h.done:
		t.Fatalf("Run returned %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if st := h.status(); st.LastError == "" {
		t.Fatalf("status = %+v, want the reason in last_error", st)
	}
	if n := len(h.c.Registrations()); n != 0 {
		t.Fatalf("registered %d times with a corrupt identity", n)
	}
	_ = h.stop()
}

// A transient registration failure (here: the center is not reachable) is
// retried with backoff until it works.
func TestRegisterRetriesOnTransientError(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	realURL := h.cfg.Settings.CenterURL
	h.cfg.Settings.CenterURL = "https://127.0.0.1:1" // nothing listens here
	h.start()
	eventually(t, "registering", func() bool { st := h.status(); return st.Phase == "registering" && st.LastError != "" })
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	h.cfg.Settings.CenterURL = realURL
	h.start()
	_ = h.session()
	_ = h.stop()
}

// A 403 from a CDN or WAF in front of the center is no verdict on the install
// token. The agent keeps retrying (phase registering, the refusal as
// last_error) instead of waiting in token_rejected until the next restart, and
// registers as soon as the center answers again.
func TestRegisterRetriesOnForbiddenFromAWAF(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	center, err := url.Parse(h.c.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(center)
	proxy.Transport = h.c.Client.Transport
	var blocked atomic.Bool
	blocked.Store(true)
	var refused atomic.Int32
	waf := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if blocked.Load() && r.URL.Path == proto.RegisterPath {
			refused.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("<!DOCTYPE html><html><head><title>Attention Required! | Cloudflare</title></head></html>"))
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(waf.Close)
	pool := h.c.RootCAs.Clone()
	pool.AddCert(waf.Certificate())
	h.cfg.TLS = &tls.Config{RootCAs: pool}
	h.cfg.Settings.CenterURL = waf.URL
	h.start()

	eventually(t, "three refused registrations", func() bool { return refused.Load() >= 3 })
	eventually(t, "registering with the refusal as last_error", func() bool {
		st := h.status()
		return st.Phase == "registering" && strings.Contains(st.LastError, "403")
	})
	select {
	case err := <-h.done:
		t.Fatalf("Run returned %v while the registration is only blocked by a WAF", err)
	default:
	}
	if st := h.status(); st.Phase == "token_rejected" {
		t.Fatalf("status = %+v: a WAF 403 is not a token verdict", st)
	}
	if n := len(h.c.Registrations()); n != 0 {
		t.Fatalf("%d registrations reached the center through the WAF", n)
	}

	blocked.Store(false)
	if s := h.session(); s.Hello.NodeID != "nAgent1" {
		t.Fatalf("hello = %+v", s.Hello)
	}
	if n := len(h.c.Registrations()); n != 1 {
		t.Fatalf("registrations = %d, want 1", n)
	}
	_ = h.stop()
}

// Stopping the agent while it waits for the center is no failure: no
// "registration failed" or "bootstrap failed" warning and no last_error
// "context canceled" in the final status.
func TestStopWhileWaitingForTheCenterIsNoFailure(t *testing.T) {
	t.Run("register", func(t *testing.T) {
		h := newHarness(t, fakegw.Options{})
		h.cfg.Settings.CenterURL = "https://" + blackhole(t) // the request hangs until the stop
		h.start()
		eventually(t, "registering", func() bool { return h.status().Phase == "registering" })
		time.Sleep(200 * time.Millisecond)
		if err := h.stop(); err != nil {
			t.Fatal(err)
		}
		if h.logged("registration failed") {
			t.Fatal("the stop was logged as a failed registration")
		}
		if st := h.status(); st.LastError != "" || st.Phase != "stopped" {
			t.Fatalf("final status = %+v", st)
		}
	})
	t.Run("bootstrap", func(t *testing.T) {
		h := newHarness(t, fakegw.Options{})
		id, err := identity.LoadOrCreate(h.cfg.Profile.ConfigDir)
		if err == nil {
			_, err = id.WithNodeID(h.cfg.Profile.ConfigDir, "nAgent1")
		}
		if err != nil {
			t.Fatal(err)
		}
		h.cfg.Settings.CenterURL = "https://" + blackhole(t)
		h.start()
		time.Sleep(300 * time.Millisecond) // the bootstrap request is in flight
		if err := h.stop(); err != nil {
			t.Fatal(err)
		}
		if h.logged("bootstrap failed") || h.logged("context canceled") {
			t.Fatalf("the stop was logged as a failure:\n%s", h.logs)
		}
		if st := h.status(); st.LastError != "" || st.Phase != "stopped" {
			t.Fatalf("final status = %+v", st)
		}
	})
}

// The directories are created in a fixed order (config, state, run, bin), so
// that a bin directory inside the state directory (the linux and docker
// layouts) never creates the state directory with its own mode. Several fresh
// runs make a random order show up.
func TestDirectoryModes(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	for i := 0; i < 8; i++ {
		root := t.TempDir()
		h.cfg.Profile.ConfigDir, h.cfg.Profile.StateDir = filepath.Join(root, "etc"), filepath.Join(root, "var")
		h.cfg.Profile.RunDir, h.cfg.Profile.BinDir = filepath.Join(root, "run"), filepath.Join(root, "var", "bin")
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // Run creates the directories and returns
		if err := agent.Run(ctx, h.cfg); err != nil {
			t.Fatal(err)
		}
		// The umask can only take bits away: the private directories must stay
		// 0700 whatever it is.
		for _, dir := range []string{h.cfg.Profile.ConfigDir, h.cfg.Profile.StateDir} {
			fi, err := os.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}
			if got := fi.Mode().Perm(); got != 0o700 {
				t.Fatalf("run %d: %s has mode %v, want 0700", i, dir, got)
			}
		}
		for _, dir := range []string{h.cfg.Profile.RunDir, h.cfg.Profile.BinDir} {
			if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm()&0o700 != 0o700 {
				t.Fatalf("run %d: %s: %v %v", i, dir, fi, err)
			}
		}
	}
}

func TestTrafficCapReportedAndEnforced(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.cfg.Settings.TrafficDayMB = 1
	h.cfg.Traffic = func(tk proto.Task, r proto.Result) int64 { // probe.EstimateBytes in production
		if r.Status == proto.StatusOK {
			return 2 << 20
		}
		return 0
	}
	h.start()
	s := h.session()
	_ = s.SendTask(newTask("k1", proto.KindDNS, `{"name":"example.com"}`))
	if _, err := s.WaitFor(ctx10(t), proto.TypeResult, "k1"); err != nil {
		t.Fatal(err)
	}
	var hb proto.Heartbeat
	eventually(t, "limited heartbeat", func() bool {
		f, err := s.WaitFor(ctx10(t), proto.TypeHeartbeat, "")
		if err != nil {
			return false
		}
		hb, _ = proto.Payload[proto.Heartbeat](f)
		return hb.LimitedBy == proto.LimitTrafficDay
	})
	if hb.TrafficDayBytes < 2<<20 {
		t.Fatalf("heartbeat = %+v", hb)
	}
	_ = s.SendTask(newTask("k2", proto.KindDNS, `{"name":"example.com"}`))
	f, _ := s.WaitFor(ctx10(t), proto.TypeAck, "k2")
	if a, _ := proto.Payload[proto.Ack](f); a.Accepted || a.Code != proto.CodeNodeLimit {
		t.Fatalf("ack = %+v", a)
	}
	_ = h.stop()
}

// The traffic counters are written when the agent exits (the periodic save is
// every 5 minutes on servers and every 30 minutes on routers).
func TestTrafficCountersSavedOnExit(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.start()
	s := h.session()
	_ = s.SendTask(newTask("k1", proto.KindDNS, `{"name":"example.com"}`))
	if _, err := s.WaitFor(ctx10(t), proto.TypeResult, "k1"); err != nil {
		t.Fatal(err)
	}
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(h.cfg.Profile.StateDir, "traffic.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		DayBytes   int64 `json:"day_bytes"`
		MonthBytes int64 `json:"month_bytes"`
	}
	if err := json.Unmarshal(b, &c); err != nil || c.DayBytes != 1000 || c.MonthBytes != 1000 {
		t.Fatalf("traffic.json = %s (%v)", b, err)
	}
}

// A router waits for a believable clock before its first TLS connection, and
// continues after the wait ran out (the log says so) instead of staying down.
// The clock never becomes believable here, so the outcome does not depend on
// whether the test host's kernel reports NTP sync.
func TestRouterWaitsForClockThenContinues(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.cfg.Profile.Router = true
	h.cfg.Settings.ClockWait = 100 * time.Millisecond
	h.cfg.Now = func() time.Time { return time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC) }
	h.start()
	eventually(t, "clock phase", func() bool { return h.status().Phase == "clock" })
	_ = h.session() // WaitClock polls every 2 s, so this takes a couple of seconds
	if !h.logged("clock not confirmed") {
		t.Fatal("no warning that the wait for the clock ran out")
	}
	_ = h.stop()
}

// A router whose kernel never reports NTP sync (BusyBox ntpd on OpenWrt) does not wait
// out the whole clock wait when the center's time, read over verified HTTPS, agrees with
// its clock: it connects at once and says why.
func TestRouterClockConfirmedByTheCenter(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.cfg.Profile.Router = true
	h.cfg.Settings.ClockWait = time.Minute
	h.cfg.KernelSynced = func() (bool, error) { return false, nil }
	start := time.Now()
	h.start()
	_ = h.session()
	if d := time.Since(start); d > 15*time.Second {
		t.Fatalf("connected after %v, want long before the minute of the clock wait", d)
	}
	if !h.logged("clock confirmed by the center's time") || h.logged("clock not confirmed") {
		t.Fatalf("logs:\n%s", h.logs.String())
	}
	_ = h.stop()
}

// ... but a clock that disagrees with the center's by more than the tolerance (an hour
// here, while TLS still works) is not confirmed: the wait runs out as before.
func TestRouterClockOffIsNotConfirmed(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.cfg.Profile.Router = true
	h.cfg.Settings.ClockWait = 3 * time.Second
	h.cfg.KernelSynced = func() (bool, error) { return false, nil }
	h.cfg.Now = func() time.Time { return time.Now().Add(time.Hour) }
	start := time.Now()
	h.start()
	_ = h.session()
	if d := time.Since(start); d < 3*time.Second {
		t.Fatalf("connected after %v, before the clock wait ran out", d)
	}
	if !h.logged("clock not yet confirmed by the center's time") || !h.logged("clock not confirmed") ||
		h.logged("clock confirmed by the center's time") {
		t.Fatalf("logs:\n%s", h.logs.String())
	}
	_ = h.stop()
}

// A router without an RTC starts at an implausible clock. The status written
// before the clock wait (and the final save) must neither reset nor re-date the
// stored traffic counters.
func TestImplausibleClockKeepsTrafficCounters(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.cfg.Profile.Router = true
	h.cfg.Settings.ClockWait = time.Minute // stays in the clock phase until stopped
	h.cfg.Now = func() time.Time { return time.Unix(0, 0) }
	store := filepath.Join(h.cfg.Profile.StateDir, "traffic.json")
	const stored = `{"day":"2027-01-05","day_bytes":5242880,"month":"2027-01","month_bytes":52428800}`
	if err := os.MkdirAll(h.cfg.Profile.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store, []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}
	h.start()
	eventually(t, "clock phase", func() bool { return h.status().Phase == "clock" })
	if st := h.status(); st.TrafficDayBytes != 5<<20 || st.TrafficMonthBytes != 50<<20 {
		t.Fatalf("status = %+v, want the stored counters", st)
	}
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(store); err != nil || string(b) != stored {
		t.Fatalf("traffic.json = %s (%v), want it untouched: %s", b, err, stored)
	}
}

// blackhole accepts TCP connections and never answers (TLS included), like a
// gateway domain whose packets are dropped after the TCP handshake.
func blackhole(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var conns []net.Conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns = append(conns, c)
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		<-done
		for _, c := range conns {
			c.Close()
		}
	})
	return ln.Addr().String()
}

// The domains that Rank could not reach are tried before the IP-direct
// addresses that answered. A domain that accepts TCP and never answers TLS gets
// the short handshake timeout (5 s), not the session default (15 s), so a node
// whose gateway domains are all blackholed reaches an IP-direct gateway within
// the upgrade's health window.
func TestBlackholedDomainsGetAShortHandshake(t *testing.T) {
	ids := []string{"hk", "eu"}
	h := newHarness(t, fakegw.Options{Gateways: ids})
	b := proto.Bootstrap{FallbackURL: h.c.Gateway("fallback").URL}
	for _, id := range ids {
		g := h.c.Gateway(id)
		b.Gateways = append(b.Gateways, proto.GatewayInfo{ID: id, URL: "wss://" + blackhole(t) + "/v1/ws", Region: id,
			Addrs: []string{g.DirectAddr}, CertPin: g.CertPin})
	}
	if err := os.MkdirAll(h.cfg.Profile.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := centerapi.SaveCache(filepath.Join(h.cfg.Profile.StateDir, "bootstrap.json"), b); err != nil {
		t.Fatal(err)
	}
	h.c.SetBootstrapDown(true) // the blackholed domains come from the cache
	_ = h.c.Gateway("fallback").SetDown(true)
	h.cfg.Prober = gwselect.TLSProber(h.cfg.TLS, 300*time.Millisecond, 1)
	start := time.Now()
	h.start()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s, err := h.c.NextSession(ctx)
	if err != nil {
		t.Fatalf("no session: %v", err)
	}
	took := time.Since(start)
	if !s.Direct {
		t.Fatalf("session on %s over the domain path, want IP-direct", s.Gateway)
	}
	// Each blackholed domain costs one short handshake; with the session default
	// it would be 15 s each (30 s here).
	if bound := time.Duration(len(ids))*5*time.Second + 4*time.Second; took > bound {
		t.Fatalf("welcome after %v, want within %v", took, bound)
	}
	t.Logf("welcome over IP-direct after %v with %d blackholed domains", took.Round(time.Millisecond), len(ids))
	_ = h.stop()
}

// setupSeen is what a Config.Setup saw when the agent called it.
type setupSeen struct {
	calls         int
	phase         string
	clockWarned   bool
	registrations int
}

// setupLog records setupSeen under a lock.
type setupLog struct {
	mu sync.Mutex
	v  setupSeen
}

func (l *setupLog) get() setupSeen {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.v
}

// setupFor returns a Config.Setup that records the agent's state at the call and
// hands out the harness's fake runner, a traffic estimate of 4242 bytes and caps.
func (h *harness) setupFor(l *setupLog, caps []proto.Capability) func(context.Context) (tasks.Runner, func(proto.Task, proto.Result) int64, []proto.Capability) {
	return func(context.Context) (tasks.Runner, func(proto.Task, proto.Result) int64, []proto.Capability) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.v.calls++
		l.v.phase = h.status().Phase
		l.v.clockWarned = h.logged("clock not confirmed")
		l.v.registrations = len(h.c.Registrations())
		return h.fake, func(proto.Task, proto.Result) int64 { return 4242 }, caps
	}
}

// Capabilities are detected once, and only after the router clock wait (a
// router starts before its network is up) and before registration. The list
// from Setup goes into hello, and the runner and traffic estimate from Setup,
// not those of the Config, run the tasks.
func TestSetupRunsAfterTheRouterClockWait(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.cfg.Profile.Router = true
	h.cfg.Settings.ClockWait = 100 * time.Millisecond
	h.cfg.Now = func() time.Time { return time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC) }
	h.cfg.Runner, h.cfg.Traffic = tasks.Unsupported{}, nil // replaced by Setup
	h.cfg.Caps = []proto.Capability{proto.CapDNSTCP}       // replaced by Setup
	var l setupLog
	want := []proto.Capability{proto.CapIPv4, proto.CapIPv6, proto.CapICMP4}
	h.cfg.Setup = h.setupFor(&l, want)
	h.start()
	s := h.session()
	got := l.get()
	if got.calls != 1 || !got.clockWarned || got.phase != "starting" || got.registrations != 0 {
		t.Fatalf("Setup saw %+v: want one call after the clock wait (its warning logged), in phase starting, before registration", got)
	}
	if !slices.Equal(s.Hello.Capabilities, want) {
		t.Fatalf("hello capabilities %v, want Setup's %v", s.Hello.Capabilities, want)
	}
	_ = s.SendTask(newTask("kSetup", proto.KindDNS, `{"name":"example.com"}`))
	if _, err := s.WaitFor(ctx10(t), proto.TypeResult, "kSetup"); err != nil {
		t.Fatal(err)
	}
	if n := len(h.fake.Checked()); n != 1 {
		t.Fatalf("Setup's runner checked %d tasks, want 1", n)
	}
	eventually(t, "Setup's traffic estimate counted", func() bool { return h.status().TrafficDayBytes == 4242 })
	if n := l.get().calls; n != 1 {
		t.Fatalf("Setup called %d times, want once", n)
	}
	_ = h.stop()
}

// A server has no clock wait: Setup runs right away, still before registration.
func TestSetupOnAServerRunsBeforeRegistration(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	var l setupLog
	want := []proto.Capability{proto.CapIPv4}
	h.cfg.Setup = h.setupFor(&l, want)
	h.start()
	s := h.session()
	if got := l.get(); got.calls != 1 || got.phase != "starting" || got.registrations != 0 {
		t.Fatalf("Setup saw %+v", got)
	}
	if !slices.Equal(s.Hello.Capabilities, want) {
		t.Fatalf("hello capabilities %v, want %v", s.Hello.Capabilities, want)
	}
	_ = h.stop()
}

// The owner's local CMT_ALLOWED_KINDS without doh leaves the doh capability
// (a pure version gate) out of hello, so the center never sends a task the
// node would refuse; dot stays, and so do the host capabilities. With no
// local list (nil) hello carries the detected list as it is. doq (v1.3) is
// such a kind too: a server build that the owner keeps from doq does not
// report the doq capability.
func TestHelloLeavesOutVersionGatesOfLocallyDisabledKinds(t *testing.T) {
	detected := []proto.Capability{proto.CapAPI, proto.CapDNSTCP, proto.CapDoH, proto.CapDoQ, proto.CapDoT, proto.CapICMP4, proto.CapIPv4, proto.CapTLS}
	for _, c := range []struct {
		name    string
		allowed []proto.Kind
		want    []proto.Capability
	}{
		{"no list", nil, detected},
		{"without doh", []proto.Kind{proto.KindPing, proto.KindDNS, proto.KindDoT, proto.KindDoQ, proto.KindTLS},
			[]proto.Capability{proto.CapDNSTCP, proto.CapDoQ, proto.CapDoT, proto.CapICMP4, proto.CapIPv4, proto.CapTLS}},
		{"without doq", []proto.Kind{proto.KindPing, proto.KindDNS, proto.KindDoH, proto.KindDoT, proto.KindTLS},
			[]proto.Capability{proto.CapDNSTCP, proto.CapDoH, proto.CapDoT, proto.CapICMP4, proto.CapIPv4, proto.CapTLS}},
		{"only unknown kinds", []proto.Kind{}, []proto.Capability{proto.CapDNSTCP, proto.CapICMP4, proto.CapIPv4}},
		// tls is version-gated the same way.
		{"without tls", []proto.Kind{proto.KindDoH, proto.KindDoT}, []proto.Capability{proto.CapDNSTCP, proto.CapDoH, proto.CapDoT, proto.CapICMP4, proto.CapIPv4}},
		{"without api", []proto.Kind{proto.KindDoH, proto.KindDoQ, proto.KindDoT, proto.KindTLS}, detected[1:]},
		{"with tls", []proto.Kind{proto.KindDoH, proto.KindDoT, proto.KindTLS}, []proto.Capability{proto.CapDNSTCP, proto.CapDoH, proto.CapDoT, proto.CapICMP4, proto.CapIPv4, proto.CapTLS}},
	} {
		h := newHarness(t, fakegw.Options{})
		h.cfg.Caps = slices.Clone(detected)
		h.cfg.Settings.AllowedKinds = c.allowed
		h.start()
		s := h.session()
		if !slices.Equal(s.Hello.Capabilities, c.want) {
			t.Errorf("%s: hello capabilities %v, want %v", c.name, s.Hello.Capabilities, c.want)
		}
		_ = h.stop()
	}
}

// The context Setup gets is the agent's: stopping the agent during detection
// ends Run without registering.
func TestSetupIsCancelledByStop(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	entered := make(chan struct{})
	h.cfg.Setup = func(ctx context.Context) (tasks.Runner, func(proto.Task, proto.Result) int64, []proto.Capability) {
		close(entered)
		<-ctx.Done()
		return h.fake, nil, []proto.Capability{proto.CapIPv4}
	}
	h.start()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("Setup was not called")
	}
	if err := h.stop(); err != nil {
		t.Fatalf("Run = %v", err)
	}
	if n := len(h.c.Registrations()); n != 0 {
		t.Fatalf("%d registrations after Setup was cancelled", n)
	}
}

// ---- Following the gateway registry while connected ----

// rttProber answers the agent's latency probes from a table keyed by gateway ID
// (domain path) or ID + "/direct" (IP-direct path); a missing key is
// unreachable. It never connects, so a gateway sees only the agent's sessions.
type rttProber struct {
	mu  sync.Mutex
	rtt map[string]time.Duration
	on  func() // called for each probe
}

// onMeasure has f called for each probe from now on.
func (p *rttProber) onMeasure(f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.on = f
}

func (p *rttProber) set(key string, d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rtt[key] = d
}

// drop makes key unreachable.
func (p *rttProber) drop(key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.rtt, key)
}

func (p *rttProber) probe(ctx context.Context, c gwselect.Candidate) (time.Duration, error) {
	key := c.ID
	if c.Pin != "" {
		key += "/direct"
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.on != nil {
		p.on()
	}
	if d, ok := p.rtt[key]; ok {
		return d, nil
	}
	return 0, errors.New("unreachable")
}

// newRegistryHarness is newHarness with a table prober, short migration delays
// and a fixed Rand (every random delay is half its maximum).
func newRegistryHarness(t *testing.T, o fakegw.Options, rtt map[string]time.Duration) (*harness, *rttProber) {
	h := newHarness(t, o)
	p := &rttProber{rtt: rtt}
	h.cfg.Prober = p.probe
	h.cfg.MigrateMaxDelay, h.cfg.SwitchMaxDelay = 200*time.Millisecond, 200*time.Millisecond
	h.cfg.Rand = func() float64 { return 0.5 }
	return h, p
}

// revConfig is the harness's welcome config carrying gateways_rev rev.
func revConfig(rev string) proto.NodeConfig {
	return proto.NodeConfig{HeartbeatSec: 1, GatewaysRev: rev}.Normalized()
}

// pushRev changes the center's gateway list revision: later welcomes carry it,
// and the live session s gets a config frame with it.
func (h *harness) pushRev(s *fakegw.Session, rev string) {
	h.t.Helper()
	h.c.SetConfig(revConfig(rev))
	if err := s.Send(proto.TypeConfig, revConfig(rev)); err != nil {
		h.t.Fatalf("config push: %v", err)
	}
}

// sessionWithin returns the next session, failing the test when none reaches
// welcome within d.
func (h *harness) sessionWithin(d time.Duration) *fakegw.Session {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	s, err := h.c.NextSession(ctx)
	if err != nil {
		h.t.Fatalf("no session within %v: %v", d, err)
	}
	return s
}

// noSessionFor fails the test when a session reaches welcome within d.
func (h *harness) noSessionFor(d time.Duration) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	if s, err := h.c.NextSession(ctx); err == nil {
		h.t.Fatalf("unexpected new session on %s (direct=%v)", s.Gateway, s.Direct)
	}
}

// noSessionUntil fails the test when a session reaches welcome before cond
// holds, or when cond does not hold within 10 s. It watches for at least atLeast
// even when cond holds earlier.
//
// A count of periodic refreshes is a condition to wait for, not something a
// fixed window can promise: the periodic timer restarts only when a refresh has
// finished (follow), and a refresh is an HTTPS request plus an fsynced write of
// the bootstrap cache, which takes as long as the host's load makes it.
func (h *harness) noSessionUntil(atLeast time.Duration, what string, cond func() bool) {
	h.t.Helper()
	start := time.Now()
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		s, err := h.c.NextSession(ctx)
		cancel()
		if err == nil {
			h.t.Fatalf("unexpected new session on %s (direct=%v) while waiting for %s", s.Gateway, s.Direct, what)
		}
		if time.Since(start) >= atLeast && cond() {
			return
		}
		if time.Since(start) > 10*time.Second {
			h.t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func ended(s *fakegw.Session, within time.Duration) bool {
	select {
	case <-s.Done():
		return true
	case <-time.After(within):
		return false
	}
}

// The current gateway leaves the active list (it is draining) and the center
// pushes the new revision. The agent stops taking tasks, lets the running one
// finish and deliver its result, ends the session and connects to a gateway of
// the new list at once (no backoff), never back to the old one.
func TestRevChangeCurrentGatewayRemoved(t *testing.T) {
	h, _ := newRegistryHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"},
		Config: proto.NodeConfig{HeartbeatSec: 1, GatewaysRev: "r1"}},
		map[string]time.Duration{"hk": 10 * time.Millisecond, "eu": 50 * time.Millisecond})
	h.cfg.DrainTimeout = 10 * time.Second
	h.cfg.BackoffMin, h.cfg.BackoffMax = 30*time.Second, 30*time.Second
	release := make(chan struct{})
	h.fake.Fn = func(ctx context.Context, tk proto.Task, emit tasks.Emit) proto.Result {
		if tk.TaskID == "k1" {
			return taskstest.Blocking(release)(ctx, tk, emit)
		}
		return taskstest.OK(tk, emit)
	}
	h.start()
	s1 := h.session()
	if s1.Gateway != "hk" || s1.Direct {
		t.Fatalf("first session on %s direct=%v, want hk", s1.Gateway, s1.Direct)
	}
	_ = s1.SendTask(newTask("k1", proto.KindPing, `{"host":"example.com"}`))
	if _, err := s1.WaitFor(ctx10(t), proto.TypeAck, "k1"); err != nil {
		t.Fatal(err)
	}
	queries := len(h.c.BootstrapQueries())

	hk := h.c.Gateway("hk")
	h.c.SetActiveGateways([]string{"eu"})
	hk.SetDraining(true)
	before := hk.Handshakes()
	h.pushRev(s1, "r2")

	eventually(t, "migration under way", func() bool { return h.logged("migrating to another gateway") })
	if !h.logged("gateway list changed") || !h.logged("migration scheduled") {
		t.Fatal("no log line about the list change or the scheduled migration")
	}
	if n := len(h.c.BootstrapQueries()); n <= queries {
		t.Fatalf("bootstrap not re-fetched after the new revision (%d queries)", n)
	}
	// Paused: a new task on the old session is refused with node_busy.
	_ = s1.SendTask(newTask("k2", proto.KindDNS, `{"name":"example.com"}`))
	f, err := s1.WaitFor(ctx10(t), proto.TypeAck, "k2")
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := proto.Payload[proto.Ack](f); a.Accepted || a.Code != proto.CodeNodeBusy {
		t.Fatalf("task during migration: ack %+v, want refused node_busy", a)
	}
	if ended(s1, 200*time.Millisecond) {
		t.Fatal("the session ended before the running task finished")
	}

	// The running task finishes; its result goes out on the old session.
	close(release)
	if _, err := s1.WaitFor(ctx10(t), proto.TypeResult, "k1"); err != nil {
		t.Fatalf("result of the running task: %v", err)
	}
	if r, ok := h.c.LastResult("k1"); !ok || r.Status != proto.StatusOK {
		t.Fatalf("result of k1 = %+v", r)
	}
	if !ended(s1, 2*time.Second) {
		t.Fatal("the old session did not end after the task finished")
	}
	s2 := h.sessionWithin(2 * time.Second) // BackoffMin is 30 s: no backoff before the reconnect
	if s2.Gateway != "eu" {
		t.Fatalf("session after migration on %s, want eu", s2.Gateway)
	}
	if n := hk.Handshakes(); n != before {
		t.Fatalf("the draining gateway saw %d new handshakes", n-before)
	}
	// Tasks are taken again on the new session.
	_ = s2.SendTask(newTask("k3", proto.KindDNS, `{"name":"example.com"}`))
	f, err = s2.WaitFor(ctx10(t), proto.TypeAck, "k3")
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := proto.Payload[proto.Ack](f); !a.Accepted {
		t.Fatalf("task on the new session: ack %+v, want accepted", a)
	}
	eventually(t, "status on the new gateway", func() bool {
		st := h.status()
		return st.Connected && st.GatewayID == "eu" && st.LastError == ""
	})
	_ = h.stop()
}

// A new gateway that is much faster (≥ 30 % and ≥ 20 ms) than the current one:
// the agent moves to it.
func TestRevChangeMuchFasterGateway(t *testing.T) {
	h, _ := newRegistryHarness(t, fakegw.Options{Gateways: []string{"hk", "sg"},
		Config: proto.NodeConfig{HeartbeatSec: 1, GatewaysRev: "r1"}},
		map[string]time.Duration{"hk": 100 * time.Millisecond, "sg": 10 * time.Millisecond})
	h.cfg.BackoffMin, h.cfg.BackoffMax = 30*time.Second, 30*time.Second
	h.c.SetActiveGateways([]string{"hk"})
	h.start()
	s1 := h.session()
	if s1.Gateway != "hk" {
		t.Fatalf("first session on %s, want hk", s1.Gateway)
	}
	h.c.SetActiveGateways([]string{"hk", "sg"})
	h.pushRev(s1, "r2")
	s2 := h.sessionWithin(3 * time.Second)
	if s2.Gateway != "sg" || s2.Direct {
		t.Fatalf("session after the switch on %s direct=%v, want sg", s2.Gateway, s2.Direct)
	}
	if !ended(s1, 2*time.Second) {
		t.Fatal("the old session is still up")
	}
	_ = h.stop()
}

// A faster gateway that does not pass both thresholds (30 % and 20 ms) is no
// reason to move, however often the list is refreshed.
func TestNoSwitchBelowThresholds(t *testing.T) {
	cases := []struct {
		name   string
		hk, sg time.Duration
	}{
		{"only 20 percent faster", 100 * time.Millisecond, 80 * time.Millisecond},
		{"only 15 ms faster", 40 * time.Millisecond, 25 * time.Millisecond},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newRegistryHarness(t, fakegw.Options{Gateways: []string{"hk", "sg"},
				Config: proto.NodeConfig{HeartbeatSec: 1, GatewaysRev: "r1"}},
				map[string]time.Duration{"hk": tc.hk, "sg": tc.sg})
			h.cfg.RefreshEvery = 300 * time.Millisecond
			h.c.SetActiveGateways([]string{"hk"})
			h.start()
			s1 := h.session()
			if s1.Gateway != "hk" {
				t.Fatalf("first session on %s, want hk", s1.Gateway)
			}
			queries := len(h.c.BootstrapQueries())
			h.c.SetActiveGateways([]string{"hk", "sg"})
			h.pushRev(s1, "r2")
			// Several refresh periods, and at least three refreshes (rev change + periodic).
			h.noSessionUntil(1500*time.Millisecond, "three bootstrap queries while connected (rev change + periodic)",
				func() bool { return len(h.c.BootstrapQueries()) >= queries+3 })
			if h.logged("migration scheduled") || ended(s1, 0) {
				t.Fatal("the agent moved for a gateway below the thresholds")
			}
			_ = h.stop()
		})
	}
}

// The safety net: without any config push, the periodic refresh notices that
// the current gateway left the list.
func TestPeriodicRefreshMigrates(t *testing.T) {
	h, _ := newRegistryHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"}},
		map[string]time.Duration{"hk": 10 * time.Millisecond, "eu": 50 * time.Millisecond})
	h.cfg.RefreshEvery = 300 * time.Millisecond
	h.cfg.BackoffMin, h.cfg.BackoffMax = 30*time.Second, 30*time.Second
	h.start()
	s1 := h.session()
	if s1.Gateway != "hk" {
		t.Fatalf("first session on %s, want hk", s1.Gateway)
	}
	queries := len(h.c.BootstrapQueries())
	eventually(t, "periodic refreshes while connected", func() bool { return len(h.c.BootstrapQueries()) >= queries+2 })
	if ended(s1, 0) {
		t.Fatal("the session ended during the periodic refresh")
	}
	h.c.SetActiveGateways([]string{"eu"})
	s2 := h.sessionWithin(3 * time.Second)
	if s2.Gateway != "eu" {
		t.Fatalf("session after the periodic refresh on %s, want eu", s2.Gateway)
	}
	_ = h.stop()
}

// An empty gateways_rev means "no information" and an unchanged one means
// nothing changed: neither makes the agent fetch bootstrap.
func TestEmptyOrUnchangedRevDoesNotRefresh(t *testing.T) {
	h, _ := newRegistryHarness(t, fakegw.Options{Gateways: []string{"hk"},
		Config: proto.NodeConfig{HeartbeatSec: 1, GatewaysRev: "r1"}},
		map[string]time.Duration{"hk": 10 * time.Millisecond})
	h.start()
	s := h.session()
	// The welcome carries r1 and the list was fetched just before it: r1 is taken
	// as known without a refresh. The only bootstrap request is the connect loop's.
	const queries = 1
	for i := 0; i < 3; i++ {
		_ = s.Send(proto.TypeConfig, revConfig(""))
		_ = s.Send(proto.TypeConfig, revConfig("r1"))
	}
	// Frames are handled in order: once the task is answered, the config frames
	// before it have been handled too. Then give a (wrong) refresh time to run.
	_ = s.SendTask(newTask("k1", proto.KindDNS, `{"name":"example.com"}`))
	if _, err := s.WaitFor(ctx10(t), proto.TypeResult, "k1"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(h.c.BootstrapQueries()); n != queries {
		t.Fatalf("%d bootstrap fetches after the welcome and empty or unchanged revisions, want 0", n-queries)
	}
	// Positive control: a new revision is noticed.
	_ = s.Send(proto.TypeConfig, revConfig("r2"))
	eventually(t, "refresh after a new revision", func() bool { return len(h.c.BootstrapQueries()) > queries })
	_ = h.stop()
}

// A draining gateway refuses the handshake before welcome; the agent tries the
// next candidate at once, without backing off.
func TestDrainingGatewayBeforeWelcome(t *testing.T) {
	h, _ := newRegistryHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"}},
		map[string]time.Duration{"hk": 10 * time.Millisecond, "eu": 50 * time.Millisecond})
	h.cfg.BackoffMin, h.cfg.BackoffMax = 30*time.Second, 30*time.Second
	hk := h.c.Gateway("hk")
	hk.SetDraining(true)
	h.start()
	s := h.sessionWithin(3 * time.Second)
	if s.Gateway != "eu" || s.Direct {
		t.Fatalf("session on %s direct=%v, want eu over its domain", s.Gateway, s.Direct)
	}
	if hk.Handshakes() == 0 {
		t.Fatal("the agent never tried the draining gateway (the test proves nothing)")
	}
	_ = h.stop()
}

// The center's bootstrap lists no gateways: the connect loop treats that like a
// failed fetch for the gateway list (Task 17c), so a fresh process takes the
// gateways of the disk cache (which the empty answer did not touch) instead of
// the fallback alone, and a later round without the center still finds them.
func TestCacheUsedAfterEmptyBootstrap(t *testing.T) {
	h := newHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"}})
	h.start()
	_ = h.session()
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	if cached, err := centerapi.LoadCache(filepath.Join(h.cfg.Profile.StateDir, "bootstrap.json")); err != nil || len(cached.Gateways) != 2 {
		t.Fatalf("bootstrap cache = %+v (%v)", cached, err)
	}

	h.c.SetActiveGateways([]string{}) // the center lists no gateways
	h.start()
	s1 := h.session()
	if s1.Gateway != "hk" && s1.Gateway != "eu" {
		t.Fatalf("session on %s, want a gateway from the disk cache (the empty answer is not trusted)", s1.Gateway)
	}
	h.c.SetBootstrapDown(true)
	s1.Close()
	s2 := h.session()
	if s2.Gateway != "hk" && s2.Gateway != "eu" {
		t.Fatalf("session on %s after the center went away, want a gateway from the disk cache", s2.Gateway)
	}
	_ = h.stop()
}

// On the fallback because the listed gateway could not be reached (an agent
// with no list at all signs nothing on the fallback); the gateway comes back:
// the agent moves to it.
func TestMovesOffFallbackWhenGatewayAppears(t *testing.T) {
	h, _ := newRegistryHarness(t, fakegw.Options{Gateways: []string{"hk"},
		Config: proto.NodeConfig{HeartbeatSec: 1, GatewaysRev: "r1"}},
		map[string]time.Duration{"hk": 10 * time.Millisecond})
	h.cfg.BackoffMin, h.cfg.BackoffMax = 30*time.Second, 30*time.Second
	if err := h.c.Gateway("hk").SetDown(true); err != nil {
		t.Fatal(err)
	}
	h.start()
	s1 := h.session()
	if s1.Gateway != "fallback" {
		t.Fatalf("first session on %s, want the fallback", s1.Gateway)
	}
	if err := h.c.Gateway("hk").SetDown(false); err != nil {
		t.Fatal(err)
	}
	h.pushRev(s1, "r2")
	if s2 := h.sessionWithin(3 * time.Second); s2.Gateway != "hk" {
		t.Fatalf("session after the gateway appeared on %s, want hk", s2.Gateway)
	}
	_ = h.stop()
}

// A refresh whose list has no gateways moves nobody and does not replace the
// agent's list, like the disk cache is never overwritten by an empty answer. A
// later reconnect without the center (and without the disk cache) still finds
// the gateways.
func TestEmptyGatewayListStays(t *testing.T) {
	h, _ := newRegistryHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"},
		Config: proto.NodeConfig{HeartbeatSec: 1, GatewaysRev: "r1"}},
		map[string]time.Duration{"hk": 10 * time.Millisecond, "eu": 50 * time.Millisecond})
	h.cfg.RefreshEvery = 300 * time.Millisecond
	h.start()
	s1 := h.session()
	if s1.Gateway != "hk" {
		t.Fatalf("first session on %s, want hk", s1.Gateway)
	}
	queries := len(h.c.BootstrapQueries())
	h.c.SetActiveGateways([]string{}) // empty, not nil: the center lists no gateway
	h.pushRev(s1, "r2")
	// Several refresh periods, and at least three refreshes (rev change + periodic).
	h.noSessionUntil(1500*time.Millisecond, "three bootstrap queries while connected (rev change + periodic)",
		func() bool { return len(h.c.BootstrapQueries()) >= queries+3 })
	if !h.logged("gateway list from the center is empty; staying") {
		t.Fatal("no warning about the empty gateway list")
	}
	if h.logged("migration scheduled") || ended(s1, 0) {
		t.Fatal("the agent moved because of an empty gateway list")
	}

	h.c.SetBootstrapDown(true)
	if err := os.Remove(filepath.Join(h.cfg.Profile.StateDir, "bootstrap.json")); err != nil {
		t.Fatal(err)
	}
	s1.Close()
	if s2 := h.session(); s2.Gateway != "hk" {
		t.Fatalf("session after the center went away on %s, want hk from the list kept in memory", s2.Gateway)
	}
	_ = h.stop()
}

// On the fallback the agent moves only to a gateway that answers; with every
// listed gateway unreachable it stays, instead of pausing and draining for
// nothing at every push and refresh.
func TestFallbackStaysWhenNoGatewayAnswers(t *testing.T) {
	h, _ := newRegistryHarness(t, fakegw.Options{Gateways: []string{"hk"},
		Config: proto.NodeConfig{HeartbeatSec: 1, GatewaysRev: "r1"}},
		map[string]time.Duration{}) // every probe fails
	h.cfg.RefreshEvery = 300 * time.Millisecond
	if err := h.c.Gateway("hk").SetDown(true); err != nil { // listed, but unreachable
		t.Fatal(err)
	}
	h.start()
	s1 := h.session()
	if s1.Gateway != "fallback" {
		t.Fatalf("first session on %s, want the fallback", s1.Gateway)
	}
	queries := len(h.c.BootstrapQueries())
	h.pushRev(s1, "r2")
	// Several refresh periods, and at least three refreshes (rev change + periodic).
	h.noSessionUntil(1500*time.Millisecond, "three bootstrap queries while connected (rev change + periodic)",
		func() bool { return len(h.c.BootstrapQueries()) >= queries+3 })
	if h.logged("migration scheduled") || h.logged("migrating to another gateway") || ended(s1, 0) {
		t.Fatal("the agent left the fallback although no gateway answered")
	}
	_ = h.stop()
}

// A refresh asked for by a new revision that cannot reach the center is tried
// once more after a random delay within MigrateMaxDelay, without waiting for
// the periodic refresh (6 h here).
func TestFailedRevRefreshIsRetried(t *testing.T) {
	h, _ := newRegistryHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"},
		Config: proto.NodeConfig{HeartbeatSec: 1, GatewaysRev: "r1"}},
		map[string]time.Duration{"hk": 10 * time.Millisecond, "eu": 50 * time.Millisecond})
	h.cfg.MigrateMaxDelay = time.Second // Rand is 0.5: the retry comes 500 ms after the failure
	h.start()
	s1 := h.session()
	if s1.Gateway != "hk" {
		t.Fatalf("first session on %s, want hk", s1.Gateway)
	}
	queries := len(h.c.BootstrapQueries())
	h.c.SetBootstrapDown(true)
	h.c.SetActiveGateways([]string{"eu"})
	h.pushRev(s1, "r2")
	eventually(t, "the refresh failed", func() bool { return len(h.c.BootstrapQueries()) > queries })
	h.c.SetBootstrapDown(false)
	s2 := h.sessionWithin(4 * time.Second)
	if s2.Gateway != "eu" {
		t.Fatalf("session after the retried refresh on %s, want eu", s2.Gateway)
	}
	if !h.logged("retrying the gateway list refresh") {
		t.Fatal("no log line about the retry")
	}
	_ = h.stop()
}

// v1.5: a phone's hello carries the transport of the network it starts the
// session on (asked at every hello: a phone moves) and the emulator signal;
// without them configured (every other platform) the hello has neither.
func TestHelloNetTypeAndEmulator(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.start()
	if s := h.session(); s.Hello.NetType != "" || s.Hello.Emulator != nil {
		t.Fatalf("hello without them = %+v", s.Hello)
	}
	_ = h.stop()

	h = newHarness(t, fakegw.Options{})
	no := false
	h.cfg.NetType = func() string { return proto.NetCellular }
	h.cfg.Emulator = &no
	h.start()
	s := h.session()
	if s.Hello.NetType != proto.NetCellular || s.Hello.Emulator == nil || *s.Hello.Emulator {
		t.Fatalf("hello = %+v", s.Hello)
	}
}

// v1.5: Config.PackageVersion (read by the command on platform openwrt) is
// hello's package_version; empty leaves the field out.
func TestHelloPackageVersion(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.start()
	if s := h.session(); s.Hello.PackageVersion != "" {
		t.Fatalf("hello without it = %+v", s.Hello)
	}
	_ = h.stop()

	h = newHarness(t, fakegw.Options{})
	h.cfg.PackageVersion = "1.5.0-r1"
	h.start()
	if s := h.session(); s.Hello.PackageVersion != "1.5.0-r1" {
		t.Fatalf("hello = %+v", s.Hello)
	}
}

// Config.ContainerEngine and ContainerRootless (platform.Container, read by the command) are
// hello's container_engine and container_rootless; without them (no container) the hello has neither.
func TestHelloContainer(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.start()
	if s := h.session(); s.Hello.ContainerEngine != "" || s.Hello.ContainerRootless != nil {
		t.Fatalf("hello without them = %+v", s.Hello)
	}
	_ = h.stop()

	h = newHarness(t, fakegw.Options{})
	yes := true
	h.cfg.ContainerEngine, h.cfg.ContainerRootless = proto.ContainerPodman, &yes
	h.start()
	if s := h.session(); s.Hello.ContainerEngine != proto.ContainerPodman || s.Hello.ContainerRootless == nil || !*s.Hello.ContainerRootless {
		t.Fatalf("hello = %+v", s.Hello)
	}
}

// A round over the gateways may be held by parking gateways for the round's
// park budget in all (1.5 s here); after that the rest of the round no longer
// declares handshake_park. Both regional gateways park (and never go on);
// whichever comes first takes the whole budget, the other one and the fallback
// see a hello without the feature, and the fallback welcomes the node.
func TestRoundParkBudget(t *testing.T) {
	// No IP-direct listeners: one candidate per gateway.
	h := newHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"}, NoDirect: true})
	park := fakegw.ParkScript{Before: []fakegw.ParkStep{{Type: proto.TypePark, Payload: proto.Park{MaxMs: 20000}, Wait: 30 * time.Second}}}
	hk, eu := h.c.Gateway("hk"), h.c.Gateway("eu")
	hk.SetPark(park)
	eu.SetPark(park)
	h.cfg.ParkRoundBudget = 1500 * time.Millisecond
	h.start()
	s := h.session()
	if s.Gateway != "fallback" {
		t.Fatalf("welcomed by %s, want the fallback", s.Gateway)
	}
	declared := func(f [][]string) []bool {
		var out []bool
		for _, x := range f {
			out = append(out, slices.Contains(x, proto.FeatureHandshakePark))
		}
		return out
	}
	a, b := declared(hk.Features()), declared(eu.Features())
	if len(a) != 1 || len(b) != 1 || a[0] == b[0] {
		t.Fatalf("first round: hk declared %v, eu %v; want exactly one of them", a, b)
	}
	if f := h.c.Gateway("fallback").Features(); len(f) != 1 || len(f[0]) != 0 {
		t.Fatalf("the fallback saw %q, want no feature once the budget is spent", f)
	}
}
