package agent_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/centerapi"
	"go.cloud.me/test-agent/runtime/gwselect"
	"go.cloud.me/test-agent/runtime/upgrade"
)

// gateChecker holds every address check of the upgrade download, once armed,
// until gate is closed: a download that hangs as long as the test wants. The
// checks before arm pass at once (an unverifiable offer makes the agent ask
// the center for the release key chain through the same guard).
type gateChecker struct {
	netguard.Checker
	gate, entered chan struct{}
	once          sync.Once
	armed         atomic.Bool
}

func (g *gateChecker) arm() { g.armed.Store(true) }

func (g *gateChecker) Check(ip netip.Addr) error {
	if g.armed.Load() {
		g.once.Do(func() { close(g.entered) })
		<-g.gate
	}
	return g.Checker.Check(ip)
}

// Upgrade frames that arrive while a download runs wait in a single slot, the
// newest replacing the older ones; they do not each get a goroutine that waits
// for the download. And an offer refused before any download writes nothing, so
// a flood of unverifiable offers neither grows the block list nor rewrites
// state.json.
func TestUpgradeFramesWaitInOneSlot(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	gc := &gateChecker{Checker: h.cfg.UpgradeChecker, gate: make(chan struct{}), entered: make(chan struct{})}
	var openOnce sync.Once
	open := func() { openOnce.Do(func() { close(gc.gate) }) }
	t.Cleanup(open)
	h.cfg.UpgradeChecker = gc
	h.start()
	s := h.session()
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	bad := func(ver string) proto.Upgrade {
		up := h.signedOffer(ver, []byte("#!/bin/sh\necho "+ver+"\n"))
		sig, err := proto.SignUpgrade(other, up, proto.PlatformLinux, proto.ArchAMD64)
		if err != nil {
			t.Fatal(err)
		}
		up.Signature = sig // does not verify with the release key
		return up
	}
	for i := 0; i < 20; i++ {
		if err := s.Send(proto.TypeUpgrade, bad(fmt.Sprintf("v3.0.%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the refusal reported", func() bool {
		r := h.status().LastUpgrade
		return r != nil && r.Reason == "bad_signature"
	})
	if st, _ := upgrade.LoadState(h.cfg.Profile.BinDir); len(st.Blocked) != 0 || st.Report != nil {
		t.Fatalf("unverifiable offers were written to state.json: %d blocked, report %+v", len(st.Blocked), st.Report)
	}

	// The refusals above fetched the release key chain once (a 404 here) and
	// no more within the hour: only the download of v2.0.0 is held from now on.
	gc.arm()
	if err := s.Send(proto.TypeUpgrade, h.offer("v2.0.0")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-gc.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the download did not start")
	}
	base := runtime.NumGoroutine()
	for i := 0; i < 500; i++ {
		if err := s.Send(proto.TypeUpgrade, bad(fmt.Sprintf("v4.0.%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	// Frames are handled in order: once the task after them is acknowledged,
	// every upgrade frame has reached the agent.
	if err := s.SendTask(newTask("k1", proto.KindPing, `{"host":"example.com"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WaitFor(ctx10(t), proto.TypeAck, "k1"); err != nil {
		t.Fatal(err)
	}
	if n := runtime.NumGoroutine() - base; n > 50 {
		t.Fatalf("%d more goroutines while 500 upgrade frames wait for one download", n)
	}
	open()
	if err := h.wait(15 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart after the first offer installed", err)
	}
	st, err := upgrade.LoadState(h.cfg.Profile.BinDir)
	if err != nil || st.Current == nil || st.Current.Version != "v2.0.0" {
		t.Fatalf("state = %+v, %v", st, err)
	}
	if len(st.Blocked) != 0 {
		t.Fatalf("unverifiable offers were written to the state: %d blocked versions", len(st.Blocked))
	}
}

// An error frame from one gateway before welcome (node_disabled here) is that
// gateway's answer; the agent tries the other candidates of the round before it
// waits. Otherwise one compromised gateway that measures fastest could keep the
// node off every healthy gateway.
func TestPreWelcomeRefusalTriesTheNextGateway(t *testing.T) {
	h := newHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"}})
	h.cfg.DisabledWait, h.cfg.LongWait = time.Minute, time.Minute
	h.cfg.Prober = func(ctx context.Context, c gwselect.Candidate) (time.Duration, error) {
		if c.ID == "hk" {
			return time.Millisecond, nil
		}
		return 50 * time.Millisecond, nil
	}
	h.c.Gateway("hk").SetRefuse(proto.CodeNodeDisabled)
	h.start()
	s := h.session()
	if s.Gateway != "eu" {
		t.Fatalf("connected to %q, want eu", s.Gateway)
	}
	if h.c.Gateway("hk").Handshakes() == 0 {
		t.Fatal("hk (the fastest) was not tried first")
	}
	_ = h.stop()
}

// An agent older than the center's min_agent_version must apply the offered
// upgrade before it connects (proto.Bootstrap). Without a usable upgrade it
// waits the long wait and asks the center again, instead of handshaking with
// every gateway each round.
func TestBelowTheMinimumVersionWaitsInsteadOfConnecting(t *testing.T) {
	for name, offer := range map[string]func(h *harness) *proto.Upgrade{
		"no upgrade offered": func(*harness) *proto.Upgrade { return nil },
		"the upgrade fails": func(h *harness) *proto.Upgrade {
			up := h.offerMissing("v2.0.0") // the download is answered with 404
			return &up
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, fakegw.Options{})
			h.cfg.LongWait = time.Minute
			h.c.SetBootstrapUpgrade(offer(h), "v2.0.0")
			h.start()
			eventually(t, "the bootstrap", func() bool { return len(h.c.BootstrapQueries()) >= 1 })
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if _, err := h.c.NextSession(ctx); err == nil {
				t.Fatal("connected although older than min_agent_version")
			}
			if n := h.c.Gateway("fallback").Handshakes(); n != 0 {
				t.Fatalf("%d handshakes", n)
			}
			if st := h.status(); st.Phase != "waiting" || !strings.Contains(st.LastError, "v2.0.0") {
				t.Fatalf("status = phase %q, last_error %q", st.Phase, st.LastError)
			}
			_ = h.stop()
		})
	}
}

// On the fallback any gateway may answer (Cloudflare in front), so the agent
// signs the challenge only if its nonce names a gateway of the bootstrap list.
// Here the listed gateway hk is down and the fallback names zz, a gateway the
// list does not know: nothing is signed. Once the fallback names hk the agent
// connects through it.
func TestFallbackSignsOnlyAListedGatewaysChallenge(t *testing.T) {
	h := newHarness(t, fakegw.Options{Gateways: []string{"hk"}})
	if err := h.c.Gateway("hk").SetDown(true); err != nil {
		t.Fatal(err)
	}
	h.c.SetFallbackGateway("zz")
	h.start()
	eventually(t, "a fallback round", func() bool { return h.c.Gateway("fallback").Handshakes() > 0 })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := h.c.NextSession(ctx); err == nil {
		t.Fatal("signed a fallback challenge of a gateway the list does not name")
	}
	h.c.SetFallbackGateway("")
	if s := h.session(); s.Gateway != "fallback" {
		t.Fatalf("session on %s, want the fallback", s.Gateway)
	}
	_ = h.stop()
}

// After an error frame before welcome, the other candidates of that gateway
// (its IP-direct addresses) are skipped for the round: auth_failed and
// node_disabled are the directory's answer, not the path's. A node that every
// gateway refuses tries each gateway once and then waits DisabledWait.
func TestRefusedEverywhereTriesEachGatewayOnceAndWaits(t *testing.T) {
	h := newHarness(t, fakegw.Options{Gateways: []string{"hk", "eu"}})
	h.cfg.DisabledWait = time.Minute
	for _, id := range []string{"hk", "eu", "fallback"} {
		h.c.Gateway(id).SetRefuse(proto.CodeNodeDisabled)
	}
	h.start()
	eventually(t, "the round", func() bool { return h.c.Gateway("fallback").Handshakes() > 0 })
	time.Sleep(1500 * time.Millisecond) // the harness backoff is 100 ms at most
	for _, id := range []string{"hk", "eu", "fallback"} {
		if n := h.c.Gateway(id).Handshakes(); n != 1 {
			t.Errorf("%s: %d handshakes, want 1 (its other paths skipped, then DisabledWait)", id, n)
		}
	}
	_ = h.stop()
}

// A new version that is still unconfirmed connects even when it is older than
// the center's min_agent_version (and nothing newer can be installed): without
// a welcome the health window would roll it back, block it for a day, and the
// cycle would start again.
func TestUnconfirmedUpgradeConnectsEvenBelowTheMinimum(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.cfg.LongWait = time.Minute
	h.c.SetBootstrapUpgrade(nil, "v2.0.0")
	self := h.cfg.Self
	prev := upgrade.Binary{Version: "v0.9.0", Path: self.Path + "-old"}
	if err := os.WriteFile(prev.Path, []byte("#!/bin/sh\necho v0.9.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := upgrade.SaveState(h.cfg.Profile.BinDir, upgrade.State{Format: 1, Current: &self, Previous: &prev,
		Pending: &upgrade.Pending{Version: self.Version, FromVersion: prev.Version,
			DeadlineUnixMs: time.Now().Add(3 * time.Minute).UnixMilli()}}); err != nil {
		t.Fatal(err)
	}
	h.start()
	_ = h.session()
	eventually(t, "the upgrade confirmed", func() bool {
		st, _ := upgrade.LoadState(h.cfg.Profile.BinDir)
		return st.Pending == nil
	})
	_ = h.stop()
}

// Only a fresh answer of the center can keep the agent from connecting because
// of min_agent_version. A cached list carries no upgrade offer: an agent that
// cannot reach the center connects with it.
func TestCachedMinimumDoesNotKeepTheAgentOffline(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.cfg.LongWait = time.Minute
	fb := h.c.Gateway("fallback")
	cache := filepath.Join(h.cfg.Profile.StateDir, "bootstrap.json")
	if err := os.MkdirAll(h.cfg.Profile.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := centerapi.SaveCache(cache, proto.Bootstrap{FallbackURL: fb.URL, MinAgentVersion: "v2.0.0",
		Gateways: []proto.GatewayInfo{{ID: "hk0", URL: fb.URL, Region: "hk"}}}); err != nil {
		t.Fatal(err)
	}
	h.c.SetFallbackGateway("hk0") // the cached gateway is the center's endpoint
	h.c.SetBootstrapDown(true)
	h.start()
	if s := h.session(); s.Gateway != "fallback" {
		t.Fatalf("session on %s", s.Gateway)
	}
	_ = h.stop()
}

// The fallback candidate's ID is "fallback", and the set of gateways that
// refused the node this round is keyed by ID. A listed gateway that happens to
// have that ID (the center's registry refuses it, but the agent's list may come
// from a cache) and refuses the node must not make the agent skip the fallback
// entry: Fallback candidates neither read nor write the set.
func TestRefusalOfAGatewayNamedFallbackDoesNotSkipTheFallback(t *testing.T) {
	h := newHarness(t, fakegw.Options{Gateways: []string{"hk"}})
	h.cfg.DisabledWait, h.cfg.LongWait = time.Minute, time.Minute
	hk, fb := h.c.Gateway("hk"), h.c.Gateway("fallback")
	hk.SetRefuse(proto.CodeNodeDisabled)
	h.c.SetFallbackGateway("fallback") // the fallback's nonces name the listed "fallback"
	cache := filepath.Join(h.cfg.Profile.StateDir, "bootstrap.json")
	if err := os.MkdirAll(h.cfg.Profile.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := centerapi.SaveCache(cache, proto.Bootstrap{FallbackURL: fb.URL,
		Gateways: []proto.GatewayInfo{{ID: "fallback", URL: hk.URL, Region: "hk"}}}); err != nil {
		t.Fatal(err)
	}
	h.c.SetBootstrapDown(true)
	h.start()
	if s := h.sessionWithin(5 * time.Second); s.Gateway != "fallback" {
		t.Fatalf("session on %s, want the fallback entry", s.Gateway)
	}
	if hk.Handshakes() == 0 {
		t.Fatal("the listed gateway was not tried first (the test proves nothing)")
	}
	_ = h.stop()
}
