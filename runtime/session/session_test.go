package session_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"go.cloud.me/test-agent/internal/awaketest"
	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/gwselect"
	"go.cloud.me/test-agent/runtime/identity"
	"go.cloud.me/test-agent/runtime/session"
	"go.cloud.me/test-agent/runtime/tasks"
)

type rec struct {
	mu       sync.Mutex
	s        *session.Session
	clk      session.Clock
	tasks    []proto.Task
	cancels  []string
	configs  []proto.NodeConfig
	upgrades []proto.Upgrade
	acks     []string
}

func (r *rec) Welcome(s *session.Session, w proto.Welcome, clk session.Clock) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.s, r.clk = s, clk
}
func (r *rec) ResultAck(a proto.ResultAck) {
	r.mu.Lock()
	r.acks = append(r.acks, a.TaskID)
	r.mu.Unlock()
}
func (r *rec) Task(t proto.Task) { r.mu.Lock(); r.tasks = append(r.tasks, t); r.mu.Unlock() }
func (r *rec) Cancel(c proto.Cancel) {
	r.mu.Lock()
	r.cancels = append(r.cancels, c.TaskID)
	r.mu.Unlock()
}
func (r *rec) Config(c proto.NodeConfig) {
	r.mu.Lock()
	r.configs = append(r.configs, c)
	r.mu.Unlock()
}
func (r *rec) Upgrade(u proto.Upgrade) {
	r.mu.Lock()
	r.upgrades = append(r.upgrades, u)
	r.mu.Unlock()
}
func (r *rec) snapshot(f func(*rec) bool) bool { r.mu.Lock(); defer r.mu.Unlock(); return f(r) }

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func setup(t *testing.T, o fakegw.Options, register bool) (*fakegw.Center, session.Config, *rec) {
	c := fakegw.Start(t, o)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	id := identity.Identity{NodeID: "nSess1", Key: priv}
	if register {
		c.AddNode(id.NodeID, pub)
	}
	r := &rec{}
	cfg := session.Config{
		URL: c.Gateway("fallback").URL, TLS: &tls.Config{RootCAs: c.RootCAs}, Identity: id,
		Hello: proto.Hello{NodeID: id.NodeID, AgentVersion: "v1.0.0", Platform: proto.PlatformLinux, OS: "linux",
			Arch: proto.ArchAMD64, MemTotalMB: 512},
		Handler: r, Health: func() proto.Heartbeat { return proto.Heartbeat{Load1: 0.1, UptimeSec: 5} },
		UserAgent: "test", GatewayID: "fallback", // fakegw's own endpoint names itself in its nonces
	}
	return c, cfg, r
}

// rawNonce is a challenge nonce of gateway "gx" in the protocol's format
// (proto.ParseNonce); rawGateway configs expect gateway "gx".
const rawNonce = "1800000000123.gx.Zm9v"

func TestHandshakeHeartbeatAndDispatch(t *testing.T) {
	c, cfg, r := setup(t, fakegw.Options{Config: proto.NodeConfig{HeartbeatSec: 1}, ClockSkew: 10 * time.Minute}, true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan session.Result, 1)
	go func() { res, _ := session.Run(ctx, cfg); done <- res }()

	wctx, wcancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer wcancel()
	s, err := c.NextSession(wctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.Hello.ProtocolVersion != proto.Version || s.Hello.Capabilities == nil || s.Hello.Channel != proto.ChannelStable {
		t.Fatalf("hello = %+v (channel must default to stable)", s.Hello)
	}
	eventually(t, "welcome", func() bool { return r.snapshot(func(r *rec) bool { return r.s != nil }) })
	r.mu.Lock()
	clk := r.clk
	r.mu.Unlock()
	if off := time.UnixMilli(clk.ServerTimeMs).Sub(clk.At); off < 9*time.Minute || off > 11*time.Minute {
		t.Fatalf("clock offset = %v, want about 10m", off)
	}
	if _, err := s.WaitFor(wctx, proto.TypeHeartbeat, ""); err != nil {
		t.Fatalf("no heartbeat: %v", err)
	}

	tk := proto.Task{TaskID: "k1", TestID: "t1", Kind: proto.KindPing, Params: []byte(`{}`),
		DeadlineUnixMs: time.Now().Add(time.Minute).UnixMilli()}
	_ = s.SendTask(tk)
	_ = s.Send(proto.TypeCancel, proto.Cancel{TaskID: "k1"})
	_ = s.Send(proto.TypeConfig, proto.NodeConfig{HeartbeatSec: 2}.Normalized())
	_ = s.Send(proto.TypeUpgrade, proto.Upgrade{Version: "v0.9.0", Rollback: true})
	_ = s.SendRaw([]byte(`{"t":"future_frame","d":{"x":1}}`))
	eventually(t, "dispatch", func() bool {
		return r.snapshot(func(r *rec) bool {
			return len(r.tasks) == 1 && len(r.cancels) == 1 && len(r.configs) == 1 && len(r.upgrades) == 1
		})
	})
	// Reply through the session handle, as the task manager would.
	r.mu.Lock()
	sess := r.s
	r.mu.Unlock()
	if err := sess.Send(proto.TypeAck, proto.Ack{TaskID: "k1", TestID: "t1", Kind: proto.KindPing, Code: proto.CodeUnsupported}); err != nil {
		t.Fatal(err)
	}
	_ = sess.Send(proto.TypeResult, proto.Result{TaskID: "k1", TestID: "t1", Kind: proto.KindPing,
		Status: proto.StatusRejected, Code: proto.CodeUnsupported, StartedUnixMs: 1, FinishedUnixMs: 1})
	if _, err := s.WaitFor(wctx, proto.TypeResult, "k1"); err != nil {
		t.Fatal(err)
	}
	// fakegw confirms every result with result_ack; the session hands it to the handler.
	eventually(t, "result_ack", func() bool {
		return r.snapshot(func(r *rec) bool { return len(r.acks) == 1 && r.acks[0] == "k1" })
	})
	if _, err := s.WaitFor(wctx, proto.TypeHeartbeat, ""); err != nil {
		t.Fatal("session died after an unknown frame type")
	}
	cancel()
	res := <-done
	if !res.Welcomed {
		t.Fatal("Welcomed = false")
	}
	if err := sess.Send(proto.TypeHeartbeat, proto.Heartbeat{}); !errors.Is(err, tasks.ErrNotConnected) {
		t.Fatalf("send after close: %v", err)
	}
}

func TestRemoteErrors(t *testing.T) {
	_, cfg, _ := setup(t, fakegw.Options{}, false) // node not registered
	res, err := session.Run(context.Background(), cfg)
	var re *session.RemoteError
	if !errors.As(err, &re) || re.Code != proto.CodeAuthFailed || res.Welcomed {
		t.Fatalf("auth: %+v %v", res, err)
	}
	c, cfg2, _ := setup(t, fakegw.Options{}, true)
	c.RejectProtocol(true)
	_, err = session.Run(context.Background(), cfg2)
	if !errors.As(err, &re) || re.Code != proto.CodeProtocolVersion {
		t.Fatalf("protocol: %v", err)
	}

	c3, cfg3, _ := setup(t, fakegw.Options{}, true)
	done := make(chan error, 1)
	go func() { res, err := session.Run(context.Background(), cfg3); _ = res; done <- err }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := c3.NextSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.SendError(proto.CodeDuplicateSession, "replaced")
	select {
	case err := <-done:
		if !errors.As(err, &re) || re.Code != proto.CodeDuplicateSession {
			t.Fatalf("duplicate_session: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("Run did not return after duplicate_session")
	}
}

func TestHelloBufferedTasksCapped(t *testing.T) {
	c, cfg, _ := setup(t, fakegw.Options{}, true)
	for i := 0; i < proto.MaxBufferedTaskIDs+10; i++ {
		cfg.Hello.BufferedTasks = append(cfg.Hello.BufferedTasks, fmt.Sprintf("k%039d", i))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _, _ = session.Run(ctx, cfg) }()
	wctx, wcancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer wcancel()
	s, err := c.NextSession(wctx)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(s.Hello.BufferedTasks); n != proto.MaxBufferedTaskIDs || s.Hello.BufferedTasks[0] != fmt.Sprintf("k%039d", 0) {
		t.Fatalf("hello lists %d buffered tasks, want the oldest %d", n, proto.MaxBufferedTaskIDs)
	}
}

func TestServerDropAndMalformedTask(t *testing.T) {
	c, cfg, r := setup(t, fakegw.Options{}, true)
	done := make(chan error, 1)
	go func() { _, err := session.Run(context.Background(), cfg); done <- err }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := c.NextSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.SendRaw([]byte(`{"t":"task","d":{"task_id":"kBad","test_id":"tT","kind":"ping","ip_version":"x","params":{},"deadline_unix_ms":1}}`))
	eventually(t, "malformed task", func() bool {
		return r.snapshot(func(r *rec) bool {
			return len(r.tasks) == 1 && r.tasks[0].TaskID == "kBad" && r.tasks[0].TestID == "tT"
		})
	})
	s.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Run returned nil after the gateway dropped the connection")
		}
	case <-ctx.Done():
		t.Fatal("Run did not return after the connection dropped")
	}
}

// ---- hello size, heartbeat, frames and dialing ----

// startRun runs the session in the background and returns the fakegw side.
func startRun(t *testing.T, c *fakegw.Center, cfg session.Config) (s *fakegw.Session, done <-chan runEnd, stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan runEnd, 1)
	go func() { res, err := session.Run(ctx, cfg); ch <- runEnd{res, err} }()
	wctx, wcancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer wcancel()
	s, err := c.NextSession(wctx)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(cancel)
	return s, ch, cancel
}

type runEnd struct {
	res session.Result
	err error
}

func waitEnd(t *testing.T, done <-chan runEnd) runEnd {
	t.Helper()
	select {
	case e := <-done:
		return e
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
		return runEnd{}
	}
}

// The hello stays below 16 KiB. Only the buffered IDs are too many: the newest
// ones go, the oldest stay, and last_upgrade is kept.
func TestHelloSizeGuardTrimsNewestBufferedFirst(t *testing.T) {
	c, cfg, _ := setup(t, fakegw.Options{}, true)
	for i := 0; i < proto.MaxBufferedTaskIDs; i++ {
		cfg.Hello.BufferedTasks = append(cfg.Hello.BufferedTasks, fmt.Sprintf("k%039d", i))
	}
	cfg.Hello.LastUpgrade = &proto.UpgradeReport{FromVersion: "v1.0.0", ToVersion: "v1.1.0",
		Outcome: proto.UpgradeFailed, Reason: strings.Repeat("r", 6<<10), AtUnixMs: 1}
	s, _, _ := startRun(t, c, cfg)
	b, err := proto.Encode(proto.TypeHello, 1, s.Hello)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) >= 16<<10 {
		t.Fatalf("hello is %d bytes, want < 16 KiB", len(b))
	}
	n := len(s.Hello.BufferedTasks)
	if n == 0 || n >= proto.MaxBufferedTaskIDs {
		t.Fatalf("hello lists %d buffered tasks, want some but not all", n)
	}
	for i, id := range s.Hello.BufferedTasks {
		if id != fmt.Sprintf("k%039d", i) {
			t.Fatalf("buffered_tasks[%d] = %q: the oldest IDs must stay, in order", i, id)
		}
	}
	if s.Hello.LastUpgrade == nil || len(s.Hello.LastUpgrade.Reason) != 6<<10 {
		t.Fatalf("last_upgrade must stay when trimming the IDs is enough: %+v", s.Hello.LastUpgrade)
	}
	// The next ID would not have fit: the guard keeps as many as possible.
	more := s.Hello
	more.BufferedTasks = append(append([]string(nil), more.BufferedTasks...), fmt.Sprintf("k%039d", n))
	if b2, _ := proto.Encode(proto.TypeHello, 1, more); len(b2) < 16<<10 {
		t.Fatalf("one more ID would still fit (%d bytes): the guard dropped too many", len(b2))
	}
	if v := c.Violations(); len(v) != 0 {
		t.Fatalf("violations: %v", v)
	}
}

// With 256 IDs of 40 bytes and an oversized last_upgrade, dropping the IDs is
// not enough: last_upgrade goes as well and the hello is still sent.
func TestHelloSizeGuardDropsLastUpgrade(t *testing.T) {
	c, cfg, _ := setup(t, fakegw.Options{}, true)
	for i := 0; i < proto.MaxBufferedTaskIDs; i++ {
		cfg.Hello.BufferedTasks = append(cfg.Hello.BufferedTasks, fmt.Sprintf("k%039d", i))
	}
	cfg.Hello.LastUpgrade = &proto.UpgradeReport{FromVersion: "v1.0.0", ToVersion: "v1.1.0",
		Outcome: proto.UpgradeFailed, Reason: strings.Repeat("r", 20<<10), AtUnixMs: 1}
	s, _, _ := startRun(t, c, cfg)
	b, err := proto.Encode(proto.TypeHello, 1, s.Hello)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) >= 16<<10 {
		t.Fatalf("hello is %d bytes, want < 16 KiB", len(b))
	}
	if s.Hello.LastUpgrade != nil {
		t.Fatalf("last_upgrade of 20 KiB was sent: %d bytes", len(s.Hello.LastUpgrade.Reason))
	}
	if v := c.Violations(); len(v) != 0 {
		t.Fatalf("violations: %v", v)
	}
	// The caller's hello is untouched.
	if len(cfg.Hello.BufferedTasks) != proto.MaxBufferedTaskIDs || cfg.Hello.LastUpgrade == nil {
		t.Fatal("Run modified the caller's Hello")
	}
}

// When nothing left to drop helps, Run fails before it connects.
func TestHelloTooLargeFailsBeforeDialing(t *testing.T) {
	c, cfg, r := setup(t, fakegw.Options{}, true)
	cfg.Hello.CPUModel = strings.Repeat("x", 20<<10)
	res, err := session.Run(context.Background(), cfg)
	if err == nil || res.Welcomed {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	var re *session.RemoteError
	if errors.As(err, &re) {
		t.Fatalf("a local failure must not look like a gateway error: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if s, err := c.NextSession(ctx); err == nil {
		t.Fatalf("a session reached welcome: %+v", s.Hello)
	}
	if r.snapshot(func(r *rec) bool { return r.s != nil }) {
		t.Fatal("Welcome was called")
	}
}

// Without a private key Run fails up front instead of panicking while signing.
func TestIdentityWithoutKeyFailsBeforeDialing(t *testing.T) {
	c, cfg, _ := setup(t, fakegw.Options{}, true)
	cfg.Identity.Key = nil
	res, err := session.Run(context.Background(), cfg)
	if err == nil || res.Welcomed {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := c.NextSession(ctx); err == nil {
		t.Fatal("a session reached welcome")
	}
}

// A nil Health means an all-zero heartbeat.
// A phone that sleeps is woken for the heartbeat, long before the agent's own timer would run out, and stays awake until the
// gateway has answered. A frame of the gateway keeps it awake for a moment.
func TestASleepingPhoneIsWokenForHeartbeats(t *testing.T) {
	c, cfg, r := setup(t, fakegw.Options{Config: proto.NodeConfig{HeartbeatSec: 300}}, true)
	phone := awaketest.New()
	var heldInHealth atomic.Int32
	cfg.Awake = phone
	cfg.Health = func() proto.Heartbeat { heldInHealth.Store(int32(phone.Held())); return proto.Heartbeat{} }
	s, _, stop := startRun(t, c, cfg)
	defer stop()
	eventually(t, "welcome", func() bool { return r.snapshot(func(r *rec) bool { return r.s != nil }) })
	eventually(t, "the handshake's hold to end", func() bool { return phone.Held() == 0 })
	if phone.Holds() != 1 {
		t.Fatalf("%d holds for the handshake", phone.Holds())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for i := range 3 {
		eventually(t, "the next alarm", func() bool { return phone.Ring() == 1 })
		if _, err := s.WaitFor(ctx, proto.TypeHeartbeat, ""); err != nil {
			t.Fatalf("heartbeat %d: %v", i, err)
		}
		if heldInHealth.Load() != 1 {
			t.Fatalf("heartbeat %d: %d holds", i, heldInHealth.Load())
		}
		eventually(t, "the phone to sleep again", func() bool { return phone.Held() == 0 })
	}
	n := phone.Touches()
	_ = s.Send(proto.TypeCancel, proto.Cancel{TaskID: "k1"})
	eventually(t, "a frame to keep the phone awake", func() bool { return phone.Touches() > n })
	stop()
	eventually(t, "the session's alarm to be gone", func() bool { return phone.Alarms() == 0 && phone.Held() == 0 })
}

func TestNilHealthSendsZeroHeartbeat(t *testing.T) {
	c, cfg, _ := setup(t, fakegw.Options{Config: proto.NodeConfig{HeartbeatSec: 1}}, true)
	cfg.Health = nil
	s, _, _ := startRun(t, c, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	f, err := s.WaitFor(ctx, proto.TypeHeartbeat, "")
	if err != nil {
		t.Fatalf("no heartbeat: %v", err)
	}
	hb, err := proto.Payload[proto.Heartbeat](f)
	if err != nil || hb != (proto.Heartbeat{}) {
		t.Fatalf("heartbeat = %+v, %v", hb, err)
	}
}

// Run does not return before the heartbeat goroutine is gone, so Health is
// never called afterwards.
func TestRunWaitsForHeartbeatGoroutine(t *testing.T) {
	c, cfg, _ := setup(t, fakegw.Options{Config: proto.NodeConfig{HeartbeatSec: 1}}, true)
	var calls, inFlight atomic.Int32
	entered := make(chan struct{}, 1)
	cfg.Health = func() proto.Heartbeat {
		calls.Add(1)
		inFlight.Add(1)
		defer inFlight.Add(-1)
		select {
		case entered <- struct{}{}:
		default:
		}
		time.Sleep(300 * time.Millisecond)
		return proto.Heartbeat{}
	}
	_, done, stop := startRun(t, c, cfg)
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("Health was never called")
	}
	stop() // cancel while Health is running
	e := waitEnd(t, done)
	if !errors.Is(e.err, context.Canceled) {
		t.Fatalf("Run after cancel = %v, want context.Canceled", e.err)
	}
	if n := inFlight.Load(); n != 0 {
		t.Fatalf("Run returned while Health was still running (%d in flight)", n)
	}
	after := calls.Load()
	time.Sleep(1500 * time.Millisecond)
	if calls.Load() != after {
		t.Fatal("Health was called after Run returned")
	}
}

// A config frame changes the heartbeat interval at once, not after the old
// (here: 300 s) timer would have fired.
func TestConfigFrameChangesHeartbeatImmediately(t *testing.T) {
	c, cfg, r := setup(t, fakegw.Options{Config: proto.NodeConfig{HeartbeatSec: 300}}, true)
	s, _, _ := startRun(t, c, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_ = s.Send(proto.TypeConfig, proto.NodeConfig{HeartbeatSec: 1}.Normalized())
	if _, err := s.WaitFor(ctx, proto.TypeHeartbeat, ""); err != nil {
		t.Fatalf("no heartbeat after the interval was lowered to 1 s: %v", err)
	}
	if !r.snapshot(func(r *rec) bool { return len(r.configs) == 1 }) {
		t.Fatal("handler did not get the config")
	}
}

// Concurrent senders (task manager, heartbeats) never produce a gap or a repeat
// in Seq; fakegw records any such violation and Start reports it at cleanup.
func TestConcurrentSendsKeepSeq(t *testing.T) {
	c, cfg, r := setup(t, fakegw.Options{Config: proto.NodeConfig{HeartbeatSec: 1}}, true)
	s, _, _ := startRun(t, c, cfg)
	eventually(t, "welcome", func() bool { return r.snapshot(func(r *rec) bool { return r.s != nil }) })
	r.mu.Lock()
	sess := r.s
	r.mu.Unlock()
	const workers, each = 8, 25
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < each; i++ {
				if err := sess.Send(proto.TypeHeartbeat, proto.Heartbeat{RunningTasks: i}); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for got := 0; got < workers*each; got++ {
		if _, err := s.WaitFor(ctx, proto.TypeHeartbeat, ""); err != nil {
			t.Fatalf("only %d of %d heartbeats arrived: %v", got, workers*each, err)
		}
	}
	// hello=1 and auth=2 came before the first frame fakegw records.
	last := uint64(2)
	for _, f := range s.Frames() {
		if f.Seq != last+1 {
			t.Fatalf("seq %d after %d", f.Seq, last)
		}
		last = f.Seq
	}
	if last < 2+workers*each {
		t.Fatalf("last seq = %d, want at least %d", last, 2+workers*each)
	}
}

// Task frames without a task_id cannot be answered, so they are not handed on;
// unusable payloads of the other control frames are ignored and the session lives.
func TestMalformedControlFramesAreIgnored(t *testing.T) {
	c, cfg, r := setup(t, fakegw.Options{Config: proto.NodeConfig{HeartbeatSec: 1}}, true)
	s, _, _ := startRun(t, c, cfg)
	for _, raw := range []string{
		`{"t":"task","d":{"test_id":"tX","kind":"ping"}}`, // no task_id
		`{"t":"task","d":"nonsense"}`,
		`{"t":"task"}`,
		`{"t":"cancel","d":"x"}`,
		`{"t":"config","d":[1]}`,
		`{"t":"upgrade"}`,
		`{"t":"result_ack","d":{"task_id":""}}`,
		`{"t":"result_ack"}`,
	} {
		if err := s.SendRaw([]byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.SendRaw([]byte(`{"t":"task","d":{"task_id":"kOK","test_id":"tT","kind":"ping","ip_version":"x"}}`))
	eventually(t, "the one task with an id", func() bool {
		return r.snapshot(func(r *rec) bool { return len(r.tasks) == 1 && r.tasks[0].TaskID == "kOK" })
	})
	r.mu.Lock()
	junk := len(r.cancels) + len(r.configs) + len(r.upgrades) + len(r.acks)
	n := len(r.tasks)
	r.mu.Unlock()
	if junk != 0 || n != 1 {
		t.Fatalf("garbage reached the handler: %d tasks, %d other frames", n, junk)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := s.WaitFor(ctx, proto.TypeHeartbeat, ""); err != nil {
		t.Fatal("session died after malformed control frames")
	}
}

// The IP-direct listener of a gateway is reached with the pinned config from
// gwselect.TLSFor; fakegw sees Direct == true.
func TestDialIPDirectWithPin(t *testing.T) {
	c, cfg, r := setup(t, fakegw.Options{Gateways: []string{"hk"}}, true)
	g := c.Gateway("hk")
	cand := gwselect.Candidate{ID: "hk", URL: "wss://" + g.DirectAddr + "/v1/ws", Pin: g.CertPin}
	tc, err := gwselect.TLSFor(nil, cand) // no roots at all: only the pin vouches for the server
	if err != nil {
		t.Fatal(err)
	}
	cfg.URL, cfg.TLS, cfg.GatewayID = cand.URL, tc, "hk"
	s, _, _ := startRun(t, c, cfg)
	if !s.Direct || s.Gateway != "hk" {
		t.Fatalf("session = gateway %q direct %v, want hk over the IP-direct listener", s.Gateway, s.Direct)
	}
	eventually(t, "welcome", func() bool { return r.snapshot(func(r *rec) bool { return r.s != nil }) })
}

func TestDialIPDirectWrongPinFails(t *testing.T) {
	c, cfg, r := setup(t, fakegw.Options{Gateways: []string{"hk"}}, true)
	g := c.Gateway("hk")
	other := make([]byte, 32)
	_, _ = rand.Read(other)
	cand := gwselect.Candidate{ID: "hk", URL: "wss://" + g.DirectAddr + "/v1/ws", Pin: base64.StdEncoding.EncodeToString(other)}
	tc, err := gwselect.TLSFor(nil, cand)
	if err != nil {
		t.Fatal(err)
	}
	cfg.URL, cfg.TLS = cand.URL, tc
	res, err := session.Run(context.Background(), cfg)
	if err == nil || res.Welcomed {
		t.Fatalf("Run with a wrong pin = %+v, %v", res, err)
	}
	var re *session.RemoteError
	if errors.As(err, &re) {
		t.Fatalf("a TLS failure must not look like a gateway error: %v", err)
	}
	if !errors.Is(err, gwselect.ErrPinMismatch) {
		t.Fatalf("error does not report the pin mismatch: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := c.NextSession(ctx); err == nil {
		t.Fatal("a session reached welcome with a wrong pin")
	}
	if r.snapshot(func(r *rec) bool { return r.s != nil }) {
		t.Fatal("Welcome was called")
	}
}

// The WebSocket dial never offers HTTP/2, whatever ALPN the caller's TLS config
// lists and also with a nil config (net/http would enable h2 for a nil
// TLSClientConfig). Checked on the wire: what the ClientHello offers.
func TestDialNeverOffersHTTP2(t *testing.T) {
	var mu sync.Mutex
	var offered [][]string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusServiceUnavailable)
	}))
	srv.EnableHTTP2 = true
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // the nil-config case ends in a failed handshake
	srv.TLS = &tls.Config{GetConfigForClient: func(chi *tls.ClientHelloInfo) (*tls.Config, error) {
		mu.Lock()
		offered = append(offered, append([]string(nil), chi.SupportedProtos...))
		mu.Unlock()
		return nil, nil
	}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	roots := srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	url := "wss" + strings.TrimPrefix(srv.URL, "https") + "/v1/ws"
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	base := session.Config{URL: url, Identity: identity.Identity{NodeID: "nSess1", Key: priv},
		Hello:   proto.Hello{NodeID: "nSess1", AgentVersion: "v1.0.0", Platform: proto.PlatformLinux, Arch: proto.ArchAMD64},
		Handler: &rec{}}

	listsH2 := base
	listsH2.TLS = &tls.Config{RootCAs: roots, NextProtos: []string{"h2", "http/1.1"}}
	nilTLS := base // fails certificate verification, but the ClientHello was sent
	for name, cfg := range map[string]session.Config{"caller lists h2": listsH2, "nil TLS config": nilTLS} {
		mu.Lock()
		offered = nil
		mu.Unlock()
		res, err := session.Run(context.Background(), cfg)
		if err == nil || res.Welcomed {
			t.Fatalf("%s: Run = %+v, %v, want a failure before welcome", name, res, err)
		}
		mu.Lock()
		got := append([][]string(nil), offered...)
		mu.Unlock()
		if len(got) == 0 {
			t.Fatalf("%s: the server saw no ClientHello", name)
		}
		for _, protos := range got {
			for _, p := range protos {
				if p == "h2" {
					t.Errorf("%s: the dial offered h2 (%v)", name, protos)
				}
			}
		}
	}
	if listsH2.TLS.NextProtos[0] != "h2" {
		t.Fatal("Run modified the caller's TLS config")
	}
}

// With the caller's config as it is, the upgrade works even when the server speaks
// HTTP/2 (fakegw's does).
func TestDialWorksWhenCallerListsH2(t *testing.T) {
	c, cfg, r := setup(t, fakegw.Options{}, true)
	cfg.TLS = &tls.Config{RootCAs: c.RootCAs, NextProtos: []string{"h2", "http/1.1"}}
	startRun(t, c, cfg)
	eventually(t, "welcome", func() bool { return r.snapshot(func(r *rec) bool { return r.s != nil }) })
}

// Every failure before welcome keeps Welcomed false, is quick and is not a
// *RemoteError, so the caller can go on to the next candidate at once.
func TestPreWelcomeFailuresAreNotRemoteErrors(t *testing.T) {
	check := func(t *testing.T, name string, res session.Result, err error) {
		t.Helper()
		var re *session.RemoteError
		if err == nil || res.Welcomed || res.Connected != 0 || errors.As(err, &re) {
			t.Fatalf("%s: Run = %+v, %v", name, res, err)
		}
	}
	t.Run("draining gateway answers 503", func(t *testing.T) {
		c, cfg, _ := setup(t, fakegw.Options{}, true)
		if err := c.Gateway("fallback").SetDown(true); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		res, err := session.Run(context.Background(), cfg)
		check(t, "503", res, err)
		if !strings.Contains(err.Error(), "503") {
			t.Fatalf("error does not name the HTTP status: %v", err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("Run took %v", d)
		}
	})
	t.Run("gateway not listening", func(t *testing.T) {
		c, cfg, _ := setup(t, fakegw.Options{Gateways: []string{"hk"}}, true)
		g := c.Gateway("hk")
		cfg.URL = g.URL
		if err := g.SetDown(true); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		res, err := session.Run(context.Background(), cfg)
		check(t, "refused", res, err)
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("Run took %v", d)
		}
	})
	t.Run("connection dropped after hello", func(t *testing.T) {
		c, cfg, _ := setup(t, fakegw.Options{}, true)
		c.RejectVersion(cfg.Hello.AgentVersion, true)
		res, err := session.Run(context.Background(), cfg)
		check(t, "dropped", res, err)
	})
	t.Run("untrusted certificate", func(t *testing.T) {
		_, cfg, _ := setup(t, fakegw.Options{}, true)
		cfg.TLS = &tls.Config{} // no roots: the fake CA is unknown
		res, err := session.Run(context.Background(), cfg)
		check(t, "untrusted", res, err)
	})
	t.Run("cancelled before the dial", func(t *testing.T) {
		_, cfg, _ := setup(t, fakegw.Options{}, true)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		res, err := session.Run(ctx, cfg)
		check(t, "cancelled", res, err)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run on a cancelled context = %v", err)
		}
	})
}

// rawGateway is a WebSocket endpoint that behaves as script says after the
// upgrade, for handshakes fakegw cannot produce. script's context ends when the
// test does (a hijacked connection has no request context worth waiting for).
func rawGateway(t *testing.T, script func(ctx context.Context, conn *websocket.Conn)) session.Config {
	t.Helper()
	sctx, scancel := context.WithCancel(context.Background())
	t.Cleanup(scancel)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		script(sctx, conn)
	}))
	t.Cleanup(srv.Close)
	tc := srv.Client().Transport.(*http.Transport).TLSClientConfig
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	id := identity.Identity{NodeID: "nSess1", Key: priv}
	return session.Config{
		URL: "wss" + strings.TrimPrefix(srv.URL, "https") + "/v1/ws", TLS: tc, Identity: id,
		Hello: proto.Hello{NodeID: id.NodeID, AgentVersion: "v1.0.0", Platform: proto.PlatformLinux, OS: "linux",
			Arch: proto.ArchAMD64, MemTotalMB: 512},
		Handler: &rec{}, UserAgent: "test", GatewayID: "gx",
	}
}

func writeFrame(ctx context.Context, conn *websocket.Conn, t proto.FrameType, payload any) error {
	b, err := proto.Encode(t, 0, payload)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, b)
}

// The handshake as a whole is limited by HandshakeTimeout, also when the gateway
// accepts the connection and then says nothing.
func TestHandshakeTimeout(t *testing.T) {
	cfg := rawGateway(t, func(ctx context.Context, conn *websocket.Conn) {
		_, _, _ = conn.Read(ctx) // the hello
		<-ctx.Done()             // and no challenge
	})
	cfg.HandshakeTimeout = 300 * time.Millisecond
	start := time.Now()
	res, err := session.Run(context.Background(), cfg)
	var re *session.RemoteError
	if err == nil || res.Welcomed || errors.As(err, &re) {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if d := time.Since(start); d < 250*time.Millisecond || d > 5*time.Second {
		t.Fatalf("Run took %v, want about 300 ms", d)
	}
}

// Frames that do not belong in the handshake are protocol errors, not remote errors.
func TestHandshakeProtocolErrors(t *testing.T) {
	for name, script := range map[string]func(ctx context.Context, conn *websocket.Conn){
		"task instead of challenge": func(ctx context.Context, conn *websocket.Conn) {
			_, _, _ = conn.Read(ctx)
			_ = writeFrame(ctx, conn, proto.TypeTask, proto.Task{TaskID: "k"})
			<-ctx.Done()
		},
		"challenge without nonce": func(ctx context.Context, conn *websocket.Conn) {
			_, _, _ = conn.Read(ctx)
			_ = writeFrame(ctx, conn, proto.TypeChallenge, proto.Challenge{ServerTimeMs: 1})
			<-ctx.Done()
		},
		"heartbeat instead of welcome": func(ctx context.Context, conn *websocket.Conn) {
			_, _, _ = conn.Read(ctx)
			_ = writeFrame(ctx, conn, proto.TypeChallenge, proto.Challenge{Nonce: rawNonce, ServerTimeMs: time.Now().UnixMilli()})
			_, _, _ = conn.Read(ctx)
			_ = writeFrame(ctx, conn, proto.TypeHeartbeat, proto.Heartbeat{})
			<-ctx.Done()
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := rawGateway(t, script)
			res, err := session.Run(context.Background(), cfg)
			var re *session.RemoteError
			if err == nil || res.Welcomed || errors.As(err, &re) {
				t.Fatalf("Run = %+v, %v", res, err)
			}
		})
	}
}

// A peer that stops answering pings is detected and the session ends with an
// error (dead connection). The ping timeout is at least 5 s, so this takes a while.
func TestDeadPeerEndsSession(t *testing.T) {
	if testing.Short() {
		t.Skip("takes about 7 s")
	}
	cfg := rawGateway(t, func(ctx context.Context, conn *websocket.Conn) {
		_, _, _ = conn.Read(ctx) // hello
		_ = writeFrame(ctx, conn, proto.TypeChallenge, proto.Challenge{Nonce: rawNonce, ServerTimeMs: time.Now().UnixMilli()})
		_, _, _ = conn.Read(ctx) // auth
		_ = writeFrame(ctx, conn, proto.TypeWelcome, proto.Welcome{SessionID: "s", GatewayID: "x",
			Config: proto.NodeConfig{HeartbeatSec: 1}.Normalized()})
		<-ctx.Done() // from now on nothing reads the socket: pings are never answered
	})
	start := time.Now()
	res, err := session.Run(context.Background(), cfg)
	if err == nil || !res.Welcomed {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	d := time.Since(start)
	if d < 4*time.Second || d > 12*time.Second {
		t.Fatalf("dead peer detected after %v, want about 1 s + the 5 s ping timeout", d)
	}
	if res.Connected <= 0 || res.Connected > d {
		t.Fatalf("Connected = %v", res.Connected)
	}
	if !strings.Contains(err.Error(), "ping") {
		t.Fatalf("error does not mention the ping: %v", err)
	}
}

// Welcome's Clock carries a monotonic reading and the server time.
func TestWelcomeClockHasMonotonicReading(t *testing.T) {
	c, cfg, r := setup(t, fakegw.Options{ClockSkew: -time.Hour}, true)
	startRun(t, c, cfg)
	eventually(t, "welcome", func() bool { return r.snapshot(func(r *rec) bool { return r.s != nil }) })
	r.mu.Lock()
	clk := r.clk
	r.mu.Unlock()
	if !strings.Contains(clk.At.String(), "m=") {
		t.Fatalf("Clock.At has no monotonic reading: %v", clk.At)
	}
	if off := time.UnixMilli(clk.ServerTimeMs).Sub(clk.At); off > -59*time.Minute || off < -61*time.Minute {
		t.Fatalf("offset = %v, want about -1h", off)
	}
}

// The session never follows a redirect. A gateway (or anything in front of it)
// answering the upgrade with a redirect could otherwise move the connection to
// plain http, or to an address on the node's own network.
func TestDialDoesNotFollowRedirects(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	t.Cleanup(other.Close)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1/ws", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	cfg := session.Config{URL: "wss" + strings.TrimPrefix(srv.URL, "https") + "/v1/ws",
		TLS: srv.Client().Transport.(*http.Transport).TLSClientConfig, Identity: identity.Identity{NodeID: "nSess1", Key: priv},
		Hello: proto.Hello{NodeID: "nSess1", AgentVersion: "v1.0.0", Platform: proto.PlatformLinux, OS: "linux",
			Arch: proto.ArchAMD64, MemTotalMB: 512},
		Handler: &rec{}, UserAgent: "test"}
	res, err := session.Run(context.Background(), cfg)
	if err == nil || res.Welcomed {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the redirect was followed to plain http (%d requests)", n)
	}
	if !strings.Contains(err.Error(), "302") {
		t.Fatalf("error does not name the redirect status: %v", err)
	}
}

// Identifiers of a task are bounded when the frame is decoded, so a gateway
// cannot make the agent keep megabytes per task (the recent-task window keeps
// 4096 IDs). A task_id that is not an ID cannot be answered: the frame is
// dropped. A test_id, kind or ref that is not valid is removed and the task
// arrives without its payload, so the manager refuses it (invalid_params) with
// one result, without echoing the bad field.
func TestTaskIdentifiersAreBounded(t *testing.T) {
	c, cfg, r := setup(t, fakegw.Options{}, true)
	s, _, _ := startRun(t, c, cfg)
	long := strings.Repeat("x", 100<<10)
	send := func(t proto.Task) {
		b, err := proto.Encode(proto.TypeTask, 0, t)
		if err != nil {
			panic(err)
		}
		_ = s.SendRaw(b)
	}
	good := proto.Task{TaskID: "kGood", TestID: "tT", Kind: proto.KindPing, Ref: "r1",
		Params: []byte(`{"host":"example.com"}`), DeadlineUnixMs: time.Now().Add(time.Minute).UnixMilli()}
	for _, id := range []string{long, "k bad", "k\nbad", "", strings.Repeat("k", 65)} {
		bad := good
		bad.TaskID = id
		send(bad)
	}
	badTest := good
	badTest.TaskID, badTest.TestID = "kTest", long
	send(badTest)
	badRef := good
	badRef.TaskID, badRef.Ref = "kRef", strings.Repeat("r", proto.MaxRefBytes+1)
	send(badRef)
	badKind := good
	badKind.TaskID, badKind.Kind = "kKind", proto.Kind(long)
	send(badKind)
	// A malformed payload keeps the same bounds.
	_ = s.SendRaw([]byte(`{"t":"task","d":{"task_id":"kMal","test_id":"` + long + `","kind":"ping","ip_version":"x","params":{},"deadline_unix_ms":1}}`))
	send(good)
	eventually(t, "the good task", func() bool {
		return r.snapshot(func(r *rec) bool { return len(r.tasks) > 0 && r.tasks[len(r.tasks)-1].TaskID == "kGood" })
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	got := map[string]proto.Task{}
	for _, tk := range r.tasks {
		got[tk.TaskID] = tk
	}
	if len(r.tasks) != 5 || len(got) != 5 {
		ids := []string{}
		for _, tk := range r.tasks {
			ids = append(ids, fmt.Sprintf("%.20q", tk.TaskID))
		}
		t.Fatalf("delivered %v, want kTest, kRef, kKind, kMal and kGood", ids)
	}
	if g := got["kGood"]; g.TestID != "tT" || g.Ref != "r1" || g.Kind != proto.KindPing || len(g.Params) == 0 {
		t.Fatalf("the valid task was changed: %+v", g)
	}
	for _, id := range []string{"kTest", "kRef", "kKind", "kMal"} {
		tk := got[id]
		if len(tk.TestID) > 64 || len(tk.Ref) > proto.MaxRefBytes || len(tk.Kind) > 32 || len(tk.Params) != 0 {
			t.Errorf("%s: bad identifiers kept: test_id %d bytes, ref %d, kind %d, params %d",
				id, len(tk.TestID), len(tk.Ref), len(tk.Kind), len(tk.Params))
		}
	}
	if got["kRef"].TestID != "tT" || got["kKind"].Ref != "r1" {
		t.Errorf("valid identifiers next to a bad one must stay: %+v %+v", got["kRef"], got["kKind"])
	}
}

// The message of a gateway's error frame ends up in status.json; it is cut,
// like the agent's own messages.
func TestRemoteErrorMessageIsBounded(t *testing.T) {
	cfg := rawGateway(t, func(ctx context.Context, conn *websocket.Conn) {
		_, _, _ = conn.Read(ctx) // hello
		_ = writeFrame(ctx, conn, proto.TypeError, proto.ErrorFrame{Code: proto.CodeNodeDisabled,
			Message: strings.Repeat("é", 100<<10)})
		<-ctx.Done()
	})
	_, err := session.Run(context.Background(), cfg)
	var re *session.RemoteError
	if !errors.As(err, &re) || re.Code != proto.CodeNodeDisabled {
		t.Fatalf("Run = %v", err)
	}
	if len(re.Message) > 512 || len(re.Message) == 0 || !utf8.ValidString(re.Message) {
		t.Fatalf("message is %d bytes (valid UTF-8: %v)", len(re.Message), utf8.ValidString(re.Message))
	}
}

// The challenge is checked before anything is signed. The nonce must be a
// single-line token (proto.ValidNonce), and the server time must be plausible:
// a time before the project existed, or centuries ahead, would make every task
// deadline wrong by decades. A welcome whose IDs are not short is refused too
// (they are kept in status.json).
func TestChallengeAndWelcomeAreChecked(t *testing.T) {
	now := time.Now().UnixMilli()
	type step struct {
		ch proto.Challenge
		w  *proto.Welcome
	}
	cfgOK := proto.NodeConfig{HeartbeatSec: 25}.Normalized()
	for name, c := range map[string]step{
		"server time 0":        {ch: proto.Challenge{Nonce: rawNonce, ServerTimeMs: 0}},
		"server time in 2001":  {ch: proto.Challenge{Nonce: rawNonce, ServerTimeMs: time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()}},
		"server time in 2300":  {ch: proto.Challenge{Nonce: rawNonce, ServerTimeMs: time.Date(2300, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()}},
		"nonce with a newline": {ch: proto.Challenge{Nonce: "a\nb", ServerTimeMs: now}},
		"nonce too long":       {ch: proto.Challenge{Nonce: strings.Repeat("n", 161), ServerTimeMs: now}},
		"long gateway_id":      {ch: proto.Challenge{Nonce: rawNonce, ServerTimeMs: now}, w: &proto.Welcome{SessionID: "s", GatewayID: strings.Repeat("g", 1000), Config: cfgOK}},
		"long session_id":      {ch: proto.Challenge{Nonce: rawNonce, ServerTimeMs: now}, w: &proto.Welcome{SessionID: strings.Repeat("s", 1000), GatewayID: "hk", Config: cfgOK}},
	} {
		t.Run(name, func(t *testing.T) {
			var auths atomic.Int32
			cfg := rawGateway(t, func(ctx context.Context, conn *websocket.Conn) {
				_, _, _ = conn.Read(ctx) // hello
				_ = writeFrame(ctx, conn, proto.TypeChallenge, c.ch)
				if _, _, err := conn.Read(ctx); err != nil {
					return
				}
				auths.Add(1)
				if c.w != nil {
					_ = writeFrame(ctx, conn, proto.TypeWelcome, *c.w)
				}
				<-ctx.Done()
			})
			cfg.HandshakeTimeout = 3 * time.Second
			res, err := session.Run(context.Background(), cfg)
			if err == nil || res.Welcomed {
				t.Fatalf("Run = %+v, %v", res, err)
			}
			if c.w == nil && auths.Load() != 0 {
				t.Fatal("the agent answered an invalid challenge")
			}
			if !strings.Contains(err.Error(), "invalid") {
				t.Fatalf("err = %v, want an invalid challenge or welcome", err)
			}
		})
	}
}

// Before it signs, the agent checks that the challenge was issued by the
// gateway it dialed: the nonce names its gateway (proto.ParseNonce), and a
// compromised gateway must not pass the node another gateway's challenge and
// log in there as the node. On the fallback, where any gateway may answer
// behind Cloudflare, the nonce must name a gateway of the bootstrap list; with
// no list there is nothing to check against and nothing is signed. A nonce not
// in the protocol's format is not signed either.
func TestChallengeMustComeFromTheDialedGateway(t *testing.T) {
	now := time.Now().UnixMilli()
	cfgOK := proto.NodeConfig{HeartbeatSec: 25}.Normalized()
	cases := map[string]struct {
		nonce    string
		gateway  string
		fallback bool
		known    []string
		signs    bool
	}{
		"the dialed gateway":            {nonce: "1800000000123.hk.Zm9v", gateway: "hk", signs: true},
		"another gateway":               {nonce: "1800000000123.eu.Zm9v", gateway: "hk"},
		"no gateway known":              {nonce: "1800000000123.hk.Zm9v", gateway: ""},
		"not the protocol's format":     {nonce: "Zm9vYmFy-_", gateway: "hk"},
		"fallback, a listed gateway":    {nonce: "1800000000123.eu.Zm9v", fallback: true, known: []string{"hk", "eu"}, signs: true},
		"fallback, an unlisted gateway": {nonce: "1800000000123.zz.Zm9v", fallback: true, known: []string{"hk", "eu"}},
		"fallback, no list":             {nonce: "1800000000123.hk.Zm9v", fallback: true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var auths atomic.Int32
			cfg := rawGateway(t, func(ctx context.Context, conn *websocket.Conn) {
				_, _, _ = conn.Read(ctx) // hello
				_ = writeFrame(ctx, conn, proto.TypeChallenge, proto.Challenge{Nonce: c.nonce, ServerTimeMs: now})
				if _, _, err := conn.Read(ctx); err != nil {
					return
				}
				auths.Add(1)
				_ = writeFrame(ctx, conn, proto.TypeWelcome, proto.Welcome{SessionID: "s", GatewayID: "hk", Config: cfgOK})
				<-ctx.Done()
			})
			cfg.GatewayID, cfg.Fallback, cfg.KnownGateways = c.gateway, c.fallback, c.known
			cfg.HandshakeTimeout = 3 * time.Second
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan runEnd, 1)
			go func() { res, err := session.Run(ctx, cfg); done <- runEnd{res, err} }()
			if c.signs {
				eventually(t, "the auth", func() bool { return auths.Load() == 1 })
				eventually(t, "the welcome", func() bool { return cfg.Handler.(*rec).snapshot(func(r *rec) bool { return r.s != nil }) })
				cancel()
				if e := waitEnd(t, done); !e.res.Welcomed {
					t.Fatalf("Run = %+v, %v", e.res, e.err)
				}
				return
			}
			e := waitEnd(t, done)
			if e.err == nil || e.res.Welcomed || auths.Load() != 0 {
				t.Fatalf("signed a challenge it must refuse: Run = %+v, %v (auths %d)", e.res, e.err, auths.Load())
			}
		})
	}
}
