package agent_test

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/centerapi"
	"go.cloud.me/test-agent/runtime/identity"
	"go.cloud.me/test-agent/runtime/upgrade"
)

// theLine is the Mac's own line, which a test takes away and gives back. No socket is
// bound: the center of these tests is on the loopback interface.
type theLine struct {
	mu   sync.Mutex
	line egress.Line
	err  error
}

func useLine(t *testing.T) *theLine {
	t.Helper()
	l := &theLine{line: egress.Line{Name: "en0", Index: 15, Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.10")}, V4: true,
		Resolver: netip.MustParseAddrPort("192.0.2.1:53")}}
	egress.UseForTest(func() (egress.Line, error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.line, l.err
	})
	t.Cleanup(func() { egress.UseForTest(nil) })
	return l
}

func (l *theLine) set(err error, change func(*egress.Line)) {
	l.mu.Lock()
	l.err = err
	if change != nil {
		change(&l.line)
	}
	l.mu.Unlock()
	egress.Refresh()
}

// lineHarness is a harness whose waits are so long that only the line can explain a
// session soon after the last one.
func lineHarness(t *testing.T, o fakegw.Options) *harness {
	o.Config = proto.NodeConfig{HeartbeatSec: 300}
	h := newHarness(t, o)
	h.cfg.BackoffMin, h.cfg.BackoffMax, h.cfg.ReconnectSpread, h.cfg.LongWait = time.Hour, time.Hour, time.Hour, time.Hour
	return h
}

// Without a line the node does not even register. It says why, goes on as soon as
// there is one, and tells the center once why it was away.
func TestTheNodeWaitsForItsLine(t *testing.T) {
	l := useLine(t)
	l.set(errors.New("no Ethernet or Wi-Fi interface has an address with a default route"), nil)
	h := lineHarness(t, fakegw.Options{})
	h.start()
	eventually(t, "the phase", func() bool { return h.status().Phase == agent.PhaseNoLine })
	time.Sleep(500 * time.Millisecond)
	if n := len(h.c.Registrations()); n != 0 {
		t.Fatalf("%d registrations without a line", n)
	}
	if st := h.status(); st.Connected || !strings.HasPrefix(st.RealLine, "unavailable: no Ethernet") || st.LastError == "" {
		t.Errorf("status %+v", st)
	}
	l.set(nil, nil)
	s := h.session()
	if s.Hello.RealLineOut != "no_line" {
		t.Errorf("hello.real_line_out = %q", s.Hello.RealLineOut)
	}
	eventually(t, "the line in the status", func() bool {
		st := h.status()
		return st.Connected && st.Phase == "connected" && st.RealLine == "en0" && st.LastError == ""
	})

	// It goes in the middle of a session.
	l.set(egress.ErrManaged, nil)
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the session goes on without a line")
	}
	eventually(t, "the phase again", func() bool {
		st := h.status()
		return !st.Connected && st.Phase == agent.PhaseNoLine && st.RealLine == "unavailable: "+egress.ErrManaged.Error()
	})
	h.noSession(time.Second, "without a line")
	l.set(nil, nil)
	if s = h.session(); s.Hello.RealLineOut != "managed" {
		t.Errorf("hello.real_line_out = %q", s.Hello.RealLineOut)
	}
	eventually(t, "the welcome", func() bool { return h.status().Connected }) // only then the center has heard it

	// Another line: what was connected over the old one is left at once.
	start := time.Now()
	l.set(nil, func(l *egress.Line) { l.Name, l.Index = "en1", 16 })
	next := h.session()
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("connected again after %v", d)
	}
	if next.Hello.RealLineOut != "" {
		t.Errorf("it was never offline, and says %q", next.Hello.RealLineOut)
	}
	eventually(t, "the new line in the status", func() bool { return h.status().RealLine == "en1" })
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
}

// A line without a name server is none: no name could be looked up by it.
func TestALineWithoutAResolver(t *testing.T) {
	l := useLine(t)
	l.set(nil, func(l *egress.Line) { l.Resolver, l.ResolverNote = netip.AddrPort{}, "the system lists none for en0" })
	h := lineHarness(t, fakegw.Options{})
	h.start()
	eventually(t, "the phase", func() bool {
		st := h.status()
		return st.Phase == agent.PhaseNoLine && strings.Contains(st.RealLine, "the system lists none for en0")
	})
	l.set(nil, func(l *egress.Line) { l.Resolver = netip.MustParseAddrPort("192.0.2.1:53") })
	if s := h.session(); s.Hello.RealLineOut != "no_resolver" {
		t.Errorf("hello.real_line_out = %q", s.Hello.RealLineOut)
	}
}

// A new version that has no line says nothing about itself: it is not rolled back
// for that.
func TestNoLineIsNoReasonToRollBack(t *testing.T) {
	l := useLine(t)
	l.set(errors.New("gone"), nil)
	h := lineHarness(t, fakegw.Options{})
	const health = 300 * time.Millisecond
	bin := pendingV2(t, h, health)
	h.start()
	time.Sleep(8 * health) // longer than all the windows it would get
	if st, _ := upgrade.LoadState(bin); st.Pending == nil || st.Report != nil {
		t.Fatalf("rolled back without a line: %+v, %+v", st, st.Report)
	}
	l.set(nil, nil)
	h.session()
	eventually(t, "the upgrade confirmed", func() bool { st, _ := upgrade.LoadState(bin); return st.Pending == nil && st.Report == nil })
}

// But not for ever: a version that has lost the way over the line itself looks the same
// as one whose line is blocked. After its time it is taken back, where the version
// before knows the option.
func TestAVersionWithoutALineForTooLongIsTakenBack(t *testing.T) {
	const health, grace = 200 * time.Millisecond, 4500 * time.Millisecond
	without := func(t *testing.T) (*harness, string) {
		l := useLine(t)
		l.set(errors.New("gone"), nil)
		h := lineHarness(t, fakegw.Options{})
		bin := pendingV2(t, h, health)
		h.cfg.LineGrace = grace
		return h, bin
	}
	t.Run("taken back", func(t *testing.T) {
		h, bin := without(t)
		start := time.Now()
		h.start()
		if err := h.wait(20 * time.Second); !errors.Is(err, agent.ErrRestart) {
			t.Fatalf("Run = %v, want ErrRestart", err)
		}
		if d := time.Since(start); d < grace {
			t.Errorf("after %v, before its %v were over", d, grace)
		}
		if st, _ := upgrade.LoadState(bin); st.Current == nil || st.Current.Version != "v1.0.0" || st.Report == nil || st.Report.Reason != "no_welcome" {
			t.Errorf("state %+v", st)
		}
	})
	t.Run("the time goes on after a restart", func(t *testing.T) {
		h, bin := without(t)
		h.start()
		time.Sleep(grace * 3 / 5)
		if err := h.stop(); err != nil {
			t.Fatal(err)
		}
		st, _ := upgrade.LoadState(bin)
		if st.Pending == nil || st.Pending.ExcusedMs < health.Milliseconds() || st.Pending.ExcusedMs > grace.Milliseconds() {
			t.Fatalf("pending %+v", st.Pending)
		}
		start := time.Now()
		h.start()
		if err := h.wait(20 * time.Second); !errors.Is(err, agent.ErrRestart) {
			t.Fatalf("Run = %v, want ErrRestart", err)
		}
		if d := time.Since(start); d > grace {
			t.Errorf("taken back %v after the restart: the time before does not count", d)
		}
	})
	t.Run("not to a version without the option", func(t *testing.T) {
		h, bin := without(t)
		h.cfg.MayGoBack = func(string) error { return egress.ErrOldProgram }
		h.start()
		eventually(t, "the refusal", func() bool { return h.logged("not going back to the older version") })
		time.Sleep(3 * health)
		if st, _ := upgrade.LoadState(bin); st.Pending == nil || st.Current.Version != "v2.0.0" {
			t.Errorf("state %+v", st)
		}
		if n := h.logCount("not going back to the older version"); n != 1 {
			t.Errorf("asked %d times", n)
		}
	})
	t.Run("blocked", func(t *testing.T) {
		useLine(t)
		h, _ := cutOff(t)
		bin := pendingV2(t, h, health)
		h.cfg.LineGrace, h.cfg.BlockedRetry = grace, 100*time.Millisecond
		r := &reach{}
		r.blocked.Store(true)
		h.cfg.Reach = r.look
		h.start()
		if err := h.wait(20 * time.Second); !errors.Is(err, agent.ErrRestart) {
			t.Fatalf("Run = %v, want ErrRestart", err)
		}
		if st, _ := upgrade.LoadState(bin); st.Current == nil || st.Current.Version != "v1.0.0" {
			t.Errorf("state %+v", st)
		}
	})
}

// The older version does not know the option: the new one is not taken back, whoever
// asks, and says so.
func TestNotBackToAProgramWithoutTheOption(t *testing.T) {
	useLine(t)
	h := lineHarness(t, fakegw.Options{})
	h.cfg.BackoffMin, h.cfg.BackoffMax, h.cfg.ReconnectSpread = 10*time.Millisecond, 50*time.Millisecond, 10*time.Millisecond
	h.cfg.MayGoBack = func(path string) error {
		if path != h.root+"/pkg/cloudme-test-agent" {
			t.Errorf("asked about %s", path)
		}
		return egress.ErrOldProgram
	}
	bin := pendingV2(t, h, 300*time.Millisecond)
	st, _ := upgrade.LoadState(bin)
	st.RollbackUntilUnixMs = time.Now().Add(time.Hour).UnixMilli() // or no rollback of the center would count
	if err := upgrade.SaveState(bin, st); err != nil {
		t.Fatal(err)
	}
	h.c.RejectVersion("v2.0.0", true)
	h.start()
	eventually(t, "the refusal", func() bool { return h.logged("not going back to the older version") })
	time.Sleep(500 * time.Millisecond)
	select {
	case err := <-h.done:
		t.Fatalf("Run returned %v", err)
	default:
	}
	if st, _ := upgrade.LoadState(bin); st.Current == nil || st.Current.Version != "v2.0.0" {
		t.Fatalf("state %+v", st)
	}
	h.c.RejectVersion("v2.0.0", false)
	s := h.session()
	if r := s.Hello.LastUpgrade; r == nil || r.Outcome != proto.UpgradeFailed || r.Reason != "old_program" || r.ToVersion != "v1.0.0" {
		t.Errorf("hello.last_upgrade = %+v", r)
	}
	eventually(t, "confirmed", func() bool { st, _ := upgrade.LoadState(bin); return st.Pending == nil })
	// A rollback frame of the center: the same answer.
	if err := s.Send(proto.TypeUpgrade, proto.Upgrade{Version: "v1.0.0", Rollback: true}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the second refusal", func() bool { return h.logCount("not going back to the older version") > 1 })
	time.Sleep(200 * time.Millisecond)
	if st, _ := upgrade.LoadState(bin); st.Current == nil || st.Current.Version != "v2.0.0" {
		t.Fatalf("state %+v", st)
	}
}

// With the option off the status and the hello have nothing of it.
func TestNothingOfTheLineWithoutTheOption(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.start()
	if s := h.session(); s.Hello.RealLineOut != "" {
		t.Errorf("hello.real_line_out = %q", s.Hello.RealLineOut)
	}
	eventually(t, "connected", func() bool { return h.status().Connected })
	if st := h.status(); st.RealLine != "" || st.RealLineNote != "" {
		t.Errorf("status %+v", st)
	}
}

// The exits of the two ways are compared once a session is there: one address for
// both means that the option changes nothing here, which the owner is told. A change
// of the line within the hour asks our site nothing.
func TestTheExitsAreCompared(t *testing.T) {
	const note = "No other exit found (the VPN may be in the router)"
	for _, c := range []struct {
		name string
		says func(n int) string
		note string
		log  string
	}{
		{"one exit", nil, note, "no other exit found"},
		{"two exits", func(n int) string { return []string{"45.76.10.1", "203.0.114.9"}[(n-1)%2] }, "", "has an exit of its own"},
		{"two IPv6 addresses of one network", func(n int) string { return []string{"2606:4700:1:2::3", "2606:4700:1:2::4"}[(n-1)%2] }, note, "no other exit found"},
		{"two IPv6 networks", func(n int) string { return []string{"2606:4700:1:2::3", "2606:4700:1:3::3"}[(n-1)%2] }, "", "has an exit of its own"},
		{"a page that says nothing", func(int) string { return "" }, "", "the exits cannot be compared"},
		{"only one of the two answers", func(n int) string { return []string{"45.76.10.1", ""}[(n-1)%2] }, "", "the exits cannot be compared"},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := useLine(t)
			h := lineHarness(t, fakegw.Options{})
			if c.says != nil {
				h.c.SetTrace(c.says)
			}
			h.start()
			h.session()
			eventually(t, "the comparison", func() bool { return h.logged(c.log) })
			eventually(t, "its note", func() bool { st := h.status(); return st.Connected && st.RealLineNote == c.note })
			n := h.c.Traces()
			if n < 1 || n > 2 {
				t.Errorf("%d requests", n)
			}
			l.set(nil, func(l *egress.Line) { l.Name, l.Index = "en1", 16 })
			h.session()
			eventually(t, "connected again", func() bool { st := h.status(); return st.Connected && st.RealLine == "en1" })
			time.Sleep(200 * time.Millisecond)
			if again := h.c.Traces(); again != n {
				t.Errorf("%d more requests within the hour", again-n)
			}
			if err := h.stop(); err != nil {
				t.Fatal(err)
			}
		})
	}
	// Never without the option.
	h := newHarness(t, fakegw.Options{})
	h.start()
	h.session()
	eventually(t, "connected", func() bool { return h.status().Connected })
	time.Sleep(200 * time.Millisecond)
	if n := h.c.Traces(); n != 0 {
		t.Errorf("%d requests without the option", n)
	}
}

// cutOff is a harness of a registered node whose center cannot be reached at all, with
// one gateway in the list it has kept. The gateway is down at first.
func cutOff(t *testing.T) (*harness, *fakegw.Gateway) {
	t.Helper()
	h := lineHarness(t, fakegw.Options{Gateways: []string{"hk"}})
	id, err := identity.LoadOrCreate(h.cfg.Profile.ConfigDir)
	if err == nil {
		id, err = id.WithNodeID(h.cfg.Profile.ConfigDir, "nAgent1")
	}
	if err != nil {
		t.Fatal(err)
	}
	h.c.AddNode("nAgent1", id.Key.Public().(ed25519.PublicKey))
	const nobody = "127.0.0.1:1"
	h.cfg.Settings.CenterURL, h.cfg.Settings.FallbackURL = "https://"+nobody, "wss://"+nobody+"/v1/ws"
	gw := h.c.Gateway("hk")
	if err := os.MkdirAll(h.cfg.Profile.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := centerapi.SaveCache(filepath.Join(h.cfg.Profile.StateDir, "bootstrap.json"), proto.Bootstrap{FallbackURL: h.cfg.Settings.FallbackURL,
		Gateways: []proto.GatewayInfo{{ID: "hk", URL: gw.URL, Region: "hk"}}}); err != nil {
		t.Fatal(err)
	}
	if err := gw.SetDown(true); err != nil {
		t.Fatal(err)
	}
	h.cfg.BlockedRetry = 300 * time.Millisecond
	return h, gw
}

// reach stands for egress.Reach.
type reach struct {
	blocked atomic.Bool
	looks   atomic.Int32
}

func (r *reach) look(_ context.Context, address string, _ *tls.Config) (bool, error) {
	r.looks.Add(1)
	if address != "127.0.0.1:1" {
		return false, errors.New("asked about " + address + ", not about our site")
	}
	return r.blocked.Load(), errors.New("no answer by the line")
}

// An answer that is missing later says nothing: neither that there is another exit now
// nor that there is none.
func TestAMissingAnswerIsNoDifference(t *testing.T) {
	useLine(t)
	h := lineHarness(t, fakegw.Options{})
	h.cfg.ExitsEvery = 200 * time.Millisecond
	var gone atomic.Bool
	h.c.SetTrace(func(int) string {
		if gone.Load() {
			return ""
		}
		return "45.76.10.1"
	})
	h.start()
	h.session()
	const note = "No other exit found (the VPN may be in the router)"
	eventually(t, "one exit", func() bool { return h.status().RealLineNote == note })
	gone.Store(true)
	eventually(t, "a comparison without an answer", func() bool { return h.logged("the exits cannot be compared") })
	time.Sleep(300 * time.Millisecond)
	if st := h.status(); st.RealLineNote != note || h.logged("has an exit of its own") {
		t.Errorf("a missing answer changes the status: %+v", st)
	}
}

// The line is there and nothing gets out by it: a kill switch. The node says so after
// the first round without an answer, looks for it seldom, and tries again within the
// minute, however long its waits have become: nothing tells it that the block is gone.
func TestABlockedLine(t *testing.T) {
	useLine(t)
	h, gw := cutOff(t)
	r := &reach{}
	r.blocked.Store(true)
	h.cfg.Reach = r.look
	h.start()
	isBlocked := func() bool {
		st := h.status()
		return st.Phase == agent.PhaseNoLine && !st.Connected && st.RealLine == "unavailable: "+egress.ErrBlocked.Error()
	}
	eventually(t, "the reason", isBlocked)
	time.Sleep(1200 * time.Millisecond) // some more rounds
	if n := r.looks.Load(); n != 1 {
		t.Errorf("looked %d times within ten minutes", n)
	}
	eventually(t, "the reason, after more rounds", isBlocked)
	if err := gw.SetDown(false); err != nil {
		t.Fatal(err)
	}
	if s := h.session(); s.Hello.RealLineOut != "blocked" {
		t.Errorf("hello.real_line_out = %q", s.Hello.RealLineOut)
	}
	eventually(t, "the line again", func() bool { st := h.status(); return st.Connected && st.RealLine == "en0" })
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
}

// A node that has no ID yet, behind a kill switch: it gives the reason as well, and
// registers within the minute after the block is gone. An answer, whatever it says, ends
// what the status says of a block.
func TestABlockedLineBeforeRegistering(t *testing.T) {
	const nobody, busy, open = 0, 1, 2
	begin := func(t *testing.T, blocked bool, change func(*harness, *atomic.Int32)) (h *harness, door, tries, looks *atomic.Int32) {
		useLine(t)
		h = lineHarness(t, fakegw.Options{})
		door, tries, looks = new(atomic.Int32), new(atomic.Int32), new(atomic.Int32)
		center, err := url.Parse(h.c.URL)
		if err != nil {
			t.Fatal(err)
		}
		proxy := httputil.NewSingleHostReverseProxy(center)
		proxy.Transport = h.c.Client.Transport
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == proto.RegisterPath {
				tries.Add(1)
			}
			switch door.Load() {
			case nobody:
				panic(http.ErrAbortHandler) // the connection ends without an answer
			case busy:
				http.Error(w, "busy", http.StatusServiceUnavailable)
			default:
				proxy.ServeHTTP(w, r)
			}
		}))
		t.Cleanup(srv.Close)
		pool := h.c.RootCAs.Clone()
		pool.AddCert(srv.Certificate())
		h.cfg.TLS, h.cfg.Settings.CenterURL = &tls.Config{RootCAs: pool}, srv.URL
		h.cfg.BlockedRetry = 200 * time.Millisecond
		h.cfg.Reach = func(_ context.Context, address string, _ *tls.Config) (bool, error) {
			looks.Add(1)
			if "https://"+address != srv.URL {
				t.Errorf("asked about %s, not about our site", address)
			}
			return blocked, errors.New("no answer by the line")
		}
		if change != nil {
			change(h, door)
		}
		h.start()
		return h, door, tries, looks
	}
	isBlocked := func(h *harness) func() bool {
		return func() bool {
			st := h.status()
			return st.Phase == agent.PhaseNoLine && st.NodeID == "" && st.LastError != "" && st.RealLine == "unavailable: "+egress.ErrBlocked.Error()
		}
	}
	t.Run("registers when it is gone", func(t *testing.T) {
		h, door, tries, looks := begin(t, true, nil)
		eventually(t, "the reason", isBlocked(h))
		eventually(t, "more tries", func() bool { return tries.Load() >= 4 })
		if n := looks.Load(); n != 1 {
			t.Errorf("looked %d times within ten waits", n)
		}
		if !isBlocked(h)() {
			t.Errorf("status %+v", h.status())
		}
		door.Store(open)
		if s := h.session(); s.Hello.RealLineOut != "blocked" {
			t.Errorf("hello.real_line_out = %q", s.Hello.RealLineOut)
		}
		eventually(t, "the line again", func() bool { st := h.status(); return st.Connected && st.RealLine == "en0" })
	})
	t.Run("the token is refused", func(t *testing.T) {
		h, door, _, _ := begin(t, true, func(h *harness, _ *atomic.Int32) { h.cfg.Settings.Token = "nope" })
		eventually(t, "the reason", isBlocked(h))
		door.Store(open)
		eventually(t, "the refusal", func() bool { return h.status().Phase == "token_rejected" })
		if st := h.status(); st.RealLine != "en0" {
			t.Errorf("status %+v", st)
		}
	})
	t.Run("the center is busy", func(t *testing.T) {
		h, door, tries, looks := begin(t, true, nil)
		eventually(t, "the reason", isBlocked(h))
		door.Store(busy)
		eventually(t, "the ordinary wait", func() bool {
			st := h.status()
			return st.Phase == "registering" && st.RealLine == "en0" && strings.Contains(st.LastError, "503")
		})
		n := tries.Load()
		time.Sleep(600 * time.Millisecond)
		if looks.Load() != 1 || tries.Load() != n {
			t.Errorf("after an answer: %d looks, %d more tries", looks.Load(), tries.Load()-n)
		}
	})
	t.Run("a block after an answer", func(t *testing.T) {
		h, door, tries, looks := begin(t, true, func(h *harness, door *atomic.Int32) {
			door.Store(busy)
			h.cfg.BackoffMin, h.cfg.BackoffMax = 100*time.Millisecond, 100*time.Millisecond
		})
		eventually(t, "some answers", func() bool { return tries.Load() >= 3 })
		if n := looks.Load(); n != 0 {
			t.Errorf("looked %d times although the center answers", n)
		}
		door.Store(nobody)
		eventually(t, "the reason", isBlocked(h))
	})
	t.Run("nobody gets there", func(t *testing.T) {
		h, _, tries, looks := begin(t, false, nil)
		eventually(t, "the look", func() bool { return looks.Load() == 1 })
		eventually(t, "the ordinary wait", func() bool {
			st := h.status()
			return st.Phase == "registering" && st.RealLine == "en0" && st.LastError != ""
		})
		time.Sleep(600 * time.Millisecond)
		if n := tries.Load(); n != 1 {
			t.Errorf("%d tries, the wait is an hour", n)
		}
	})
}

// Neither way gets there: the line or our servers are down, and the option has nothing
// to do with it.
func TestALineThatIsDownIsNotBlocked(t *testing.T) {
	useLine(t)
	h, _ := cutOff(t)
	r := &reach{}
	h.cfg.Reach = r.look
	h.start()
	eventually(t, "the look", func() bool { return r.looks.Load() > 0 })
	eventually(t, "an ordinary wait", func() bool { st := h.status(); return st.Phase == "waiting" && st.RealLine == "en0" })
}

// A gateway that answers shows that the line works, whatever it says and whatever our
// site does: the wait it asks for holds, and nobody looks for a block. That is so also
// right after a real one.
func TestAGatewaysWaitHoldsOnTheLine(t *testing.T) {
	for _, c := range []struct {
		name  string
		says  func(*fakegw.Gateway)
		first bool // there was a block before
	}{
		{"node disabled", func(gw *fakegw.Gateway) { gw.SetRefuse(proto.CodeNodeDisabled) }, false},
		{"node disabled, after a block", func(gw *fakegw.Gateway) { gw.SetRefuse(proto.CodeNodeDisabled) }, true},
		{"draining", func(gw *fakegw.Gateway) { gw.SetDraining(true) }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			useLine(t)
			h, gw := cutOff(t)
			h.cfg.DisabledWait = time.Hour
			h.cfg.BlockedRetry = 100 * time.Millisecond
			r := &reach{}
			r.blocked.Store(true) // our site is not there by the line, all the time
			h.cfg.Reach = r.look
			c.says(gw)
			if !c.first {
				if err := gw.SetDown(false); err != nil {
					t.Fatal(err)
				}
			}
			h.start()
			if c.first {
				eventually(t, "the block", func() bool { return h.status().Phase == agent.PhaseNoLine })
				if err := gw.SetDown(false); err != nil {
					t.Fatal(err)
				}
			}
			eventually(t, "the wait", func() bool {
				st := h.status()
				return st.Phase == "waiting" && st.RealLine == "en0" && gw.Handshakes()+drained(h) > 0
			})
			looks, asked := r.looks.Load(), gw.Handshakes()+drained(h)
			time.Sleep(time.Second)
			if n := gw.Handshakes() + drained(h); n != asked {
				t.Errorf("asked the gateway %d times more in a second", n-asked)
			}
			if n := r.looks.Load(); n != looks || !c.first && n != 0 {
				t.Errorf("looked for a block %d times, %d before", n, looks)
			}
			if st := h.status(); st.Phase != "waiting" || st.RealLine != "en0" {
				t.Errorf("status %+v", st)
			}
		})
	}
}

// An answer counts for its round only: a block that begins later is found.
func TestABlockAfterAnAnswer(t *testing.T) {
	useLine(t)
	h, gw := cutOff(t)
	r := &reach{}
	h.cfg.Reach = r.look
	h.cfg.DisabledWait, h.cfg.BackoffMin, h.cfg.BackoffMax = 100*time.Millisecond, 50*time.Millisecond, 100*time.Millisecond
	gw.SetRefuse(proto.CodeNodeDisabled)
	if err := gw.SetDown(false); err != nil {
		t.Fatal(err)
	}
	h.start()
	eventually(t, "a few answers", func() bool { return gw.Handshakes() > 2 })
	if st := h.status(); r.looks.Load() != 0 || st.RealLine != "en0" {
		t.Errorf("looked %d times, status %+v", r.looks.Load(), st)
	}
	r.blocked.Store(true)
	if err := gw.SetDown(true); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the block", func() bool { return h.status().Phase == agent.PhaseNoLine })
}

// A kill switch comes and goes with its VPN. Each time it is found soon, also right
// after a session, and after a look that came too early, when the VPN was not up yet
// and neither way got there.
func TestABlockThatComesAgain(t *testing.T) {
	useLine(t)
	h, gw := cutOff(t)
	r := &reach{}
	h.cfg.Reach = r.look
	h.cfg.BackoffMin, h.cfg.BackoffMax, h.cfg.ReconnectSpread = 50*time.Millisecond, 100*time.Millisecond, 10*time.Millisecond
	if err := gw.SetDown(false); err != nil {
		t.Fatal(err)
	}
	h.start()
	for i := range 3 {
		h.session()
		eventually(t, "connected", func() bool { st := h.status(); return st.Connected && st.RealLine == "en0" })
		r.blocked.Store(false)
		looks := r.looks.Load()
		if err := gw.SetDown(true); err != nil {
			t.Fatal(err)
		}
		eventually(t, "a look that finds nothing", func() bool { return r.looks.Load() > looks })
		if st := h.status(); st.RealLine != "en0" {
			t.Errorf("block %d: named before the VPN is up: %+v", i, st)
		}
		r.blocked.Store(true)
		start := time.Now()
		eventually(t, "the block", func() bool { return h.status().Phase == agent.PhaseNoLine })
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("block %d: named after %v", i, d)
		}
		if err := gw.SetDown(false); err != nil {
			t.Fatal(err)
		}
	}
}

// The block goes and nobody answers all the same, as when the network goes with the VPN:
// what the status says of the line must not be the block any more.
func TestABlockThatGoesWithoutAnAnswer(t *testing.T) {
	useLine(t)
	h, _ := cutOff(t)
	h.cfg.BlockedRetry = 60 * time.Millisecond // so a block that was found counts for 0.6 s
	r := &reach{}
	r.blocked.Store(true)
	h.cfg.Reach = r.look
	h.start()
	eventually(t, "the block", func() bool { return strings.HasPrefix(h.status().RealLine, "unavailable") })
	r.blocked.Store(false)
	eventually(t, "the line without it", func() bool { st := h.status(); return st.Phase == "waiting" && st.RealLine == "en0" })
}

// drained counts the gateways' answers "come back later" in the log.
func drained(h *harness) int { return h.logCount("asks to come back later") }

// A VPN that is switched on later leaves the line as it is. The next comparison notices
// it, and there is never more than one in the time that is set.
func TestTheExitsAreComparedAgain(t *testing.T) {
	useLine(t)
	h := lineHarness(t, fakegw.Options{})
	const every = 700 * time.Millisecond
	h.cfg.ExitsEvery = every
	var vpn atomic.Bool
	h.c.SetTrace(func(n int) string {
		if vpn.Load() && n%2 == 0 {
			return "203.0.114.9"
		}
		return "45.76.10.1"
	})
	start := time.Now()
	h.start()
	h.session()
	const note = "No other exit found (the VPN may be in the router)"
	eventually(t, "one exit", func() bool { return h.status().RealLineNote == note })
	vpn.Store(true)
	eventually(t, "the VPN", func() bool { st := h.status(); return st.Connected && st.RealLineNote == "" })
	vpn.Store(false)
	eventually(t, "without the VPN", func() bool { return h.status().RealLineNote == note })
	time.Sleep(time.Until(start.Add(8*every + every/2)))
	// Every time it is due, and never more often: two requests each.
	if n, most := h.c.Traces()/2, 1+int(time.Since(start)/every); n > most || n < most-2 {
		t.Errorf("compared %d times, %d are due", n, most)
	}
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
}
