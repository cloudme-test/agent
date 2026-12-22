package fakegw

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"go.cloud.me/test-agent/proto"
)

func postRegister(t *testing.T, c *Center, token string, pub ed25519.PublicKey) (int, proto.RegisterResponse) {
	t.Helper()
	body, _ := json.Marshal(proto.RegisterRequest{Token: token, PublicKey: base64.StdEncoding.EncodeToString(pub),
		AgentVersion: "v1.0.0", Platform: proto.PlatformLinux, OS: "linux", Arch: proto.ArchAMD64})
	resp, err := c.Client.Post(c.URL+proto.RegisterPath, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out proto.RegisterResponse
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// rawAgent is a minimal hand-written agent used to test the fake itself.
type rawAgent struct {
	t         *testing.T
	conn      *websocket.Conn
	seq       uint64
	challenge proto.Challenge
	welcome   proto.Welcome
}

func (a *rawAgent) send(ft proto.FrameType, seq uint64, payload any) {
	a.t.Helper()
	b, err := proto.Encode(ft, seq, payload)
	if err != nil {
		a.t.Fatal(err)
	}
	if err := a.conn.Write(context.Background(), websocket.MessageText, b); err != nil {
		a.t.Fatal(err)
	}
}

func (a *rawAgent) next(ft proto.FrameType, payload any) {
	a.seq++
	a.send(ft, a.seq, payload)
}

func (a *rawAgent) read() proto.Frame {
	a.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, b, err := a.conn.Read(ctx)
	if err != nil {
		a.t.Fatal(err)
	}
	f, err := proto.Decode(b)
	if err != nil {
		a.t.Fatal(err)
	}
	return f
}

// dial opens a WebSocket to a fake gateway, trusting the fake's CA.
func dial(t *testing.T, c *Center, wsURL string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: c.RootCAs}}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return conn
}

func helloFor(nodeID string) proto.Hello {
	return proto.Hello{ProtocolVersion: proto.Version, NodeID: nodeID, AgentVersion: "v1.0.0",
		Platform: proto.PlatformLinux, OS: "linux", Arch: proto.ArchAMD64, Channel: proto.ChannelStable, MemTotalMB: 1,
		Capabilities: []proto.Capability{}}
}

// connectWith runs the whole handshake with the given hello and returns the
// agent once it holds the welcome.
func connectWith(t *testing.T, c *Center, wsURL string, h proto.Hello, priv ed25519.PrivateKey) *rawAgent {
	t.Helper()
	return handshakeOn(t, dial(t, c, wsURL), h, priv)
}

// handshakeOn runs the handshake on an open connection (the CA-verified dial
// above, or the pinned IP-direct dial of direct_test.go).
func handshakeOn(t *testing.T, conn *websocket.Conn, h proto.Hello, priv ed25519.PrivateKey) *rawAgent {
	t.Helper()
	a := &rawAgent{t: t, conn: conn}
	a.next(proto.TypeHello, h)
	f := a.read()
	ch, err := proto.Payload[proto.Challenge](f)
	if err != nil || f.Type != proto.TypeChallenge {
		t.Fatalf("want challenge, got %+v", f)
	}
	a.challenge = ch
	a.next(proto.TypeAuth, proto.Auth{NodeID: h.NodeID, Nonce: ch.Nonce, Signature: proto.SignAuth(priv, h.NodeID, ch.Nonce)})
	f = a.read()
	w, err := proto.Payload[proto.Welcome](f)
	if err != nil || f.Type != proto.TypeWelcome {
		t.Fatalf("want welcome, got %+v", f)
	}
	a.welcome = w
	return a
}

func connect(t *testing.T, c *Center, wsURL, nodeID string, priv ed25519.PrivateKey) *rawAgent {
	t.Helper()
	return connectWith(t, c, wsURL, helloFor(nodeID), priv)
}

// newSession starts a center with one connected raw agent and returns the agent
// and the center's side of its session. It uses New, not Start: most tests
// break the rules on purpose and assert the violations themselves.
func newSession(t *testing.T, o Options) (*Center, *rawAgent, *Session) {
	t.Helper()
	c, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nT", pub)
	a := connect(t, c, c.Gateway("fallback").URL, "nT", priv)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := c.NextSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return c, a, s
}

// waitViolations polls until every substring of want appears in the recorded
// violations and returns all of them joined. It fails the test when some are
// still missing after 5 s.
func waitViolations(t *testing.T, c *Center, want ...string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		all := strings.Join(c.Violations(), "\n")
		var missing []string
		for _, w := range want {
			if !strings.Contains(all, w) {
				missing = append(missing, w)
			}
		}
		if len(missing) == 0 {
			return all
		}
		if time.Now().After(deadline) {
			t.Fatalf("violations %q not recorded; got:\n%s", missing, all)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func pingData(t *testing.T) []byte {
	t.Helper()
	data, err := json.Marshal(proto.PingResult{ResolvedIP: "192.0.2.1", Stats: proto.RTTStats{Sent: 1, Received: 1}})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestRegisterTokenRules(t *testing.T) {
	c := Start(t, Options{Tokens: map[string]string{"tok": "nTest1"}})
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	if code, out := postRegister(t, c, "tok", pub); code != 200 || out.NodeID != "nTest1" {
		t.Fatalf("first register: %d %+v", code, out)
	}
	if !c.Registered("nTest1") {
		t.Fatal("node not registered")
	}
	if rs := c.Registrations(); len(rs) != 1 || rs[0].Token != "tok" || rs[0].Arch != proto.ArchAMD64 {
		t.Fatalf("registrations = %+v", rs)
	}
	if code, _ := postRegister(t, c, "tok", pub); code != http.StatusConflict {
		t.Fatalf("reused token: %d, want 409", code)
	}
	if code, _ := postRegister(t, c, "nope", pub); code != http.StatusUnauthorized {
		t.Fatalf("unknown token: %d, want 401", code)
	}
}

func TestRegisterChecksRequestBody(t *testing.T) {
	c, err := New(Options{Tokens: map[string]string{"tok": "nX"}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	body, _ := json.Marshal(proto.RegisterRequest{Token: "tok", PublicKey: base64.StdEncoding.EncodeToString(pub),
		AgentVersion: "v1.0.0", Platform: proto.PlatformLinux, OS: "linux", Arch: "sparc"})
	resp, err := c.Client.Post(c.URL+proto.RegisterPath, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	all := strings.Join(c.Violations(), "\n")
	if !strings.Contains(all, "arch") {
		t.Fatalf("a non-canonical arch was not recorded; got %q", all)
	}
}

func TestHandshakeTaskAndChecks(t *testing.T) {
	c, err := New(Options{Config: proto.NodeConfig{HeartbeatSec: 25}, NoResultAck: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nA", pub)
	a := connect(t, c, c.Gateway("fallback").URL, "nA", priv)
	if a.welcome.GatewayID != "fallback" || a.welcome.Config.HeartbeatSec != 25 || a.welcome.SessionID == "" {
		t.Fatalf("welcome = %+v", a.welcome)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := c.NextSession(ctx)
	if err != nil || s.Hello.NodeID != "nA" || s.Gateway != "fallback" {
		t.Fatalf("session = %+v, %v", s, err)
	}
	task := proto.Task{TaskID: "k1", TestID: "t1", Kind: proto.KindPing, Ref: "r", Params: []byte(`{}`),
		DeadlineUnixMs: time.Now().Add(time.Minute).UnixMilli()}
	if err := s.SendTask(task); err != nil {
		t.Fatal(err)
	}
	if f := a.read(); f.Type != proto.TypeTask {
		t.Fatalf("agent got %+v", f)
	}
	a.next(proto.TypeAck, proto.Ack{TaskID: "k1", TestID: "t1", Kind: proto.KindPing, Ref: "r", Accepted: true})
	data, _ := json.Marshal(proto.PingResult{ResolvedIP: "192.0.2.1", Stats: proto.RTTStats{Sent: 1, Received: 1}})
	a.next(proto.TypeResult, proto.Result{TaskID: "k1", TestID: "t1", Kind: proto.KindPing, Ref: "r",
		Status: proto.StatusOK, StartedUnixMs: 1, FinishedUnixMs: 2, Data: data})
	if _, err := s.WaitFor(ctx, proto.TypeResult, "k1"); err != nil {
		t.Fatal(err)
	}
	if c.ResultCount("k1") != 1 || len(c.Violations()) != 0 {
		t.Fatalf("results=%d violations=%v", c.ResultCount("k1"), c.Violations())
	}
	if r, ok := c.LastResult("k1"); !ok || r.Status != proto.StatusOK || r.Ref != "r" {
		t.Fatalf("LastResult = %+v, %v", r, ok)
	}

	// Now break the rules on purpose; each must be recorded.
	a.send(proto.TypeHeartbeat, a.seq+2, proto.Heartbeat{}) // skips a seq number
	a.seq += 2
	a.next(proto.TypeResult, proto.Result{TaskID: "k1", TestID: "t1", Kind: proto.KindPing, Ref: "r",
		Status: proto.StatusOK, StartedUnixMs: 1, FinishedUnixMs: 2, Data: data}) // second result, same session
	a.next(proto.TypeAck, proto.Ack{TaskID: "zzz", TestID: "t1", Kind: proto.KindPing, Accepted: true}) // unknown task
	_ = s.SendTask(proto.Task{TaskID: "k2", TestID: "t2", Kind: proto.KindDNS, Params: []byte(`{}`), DeadlineUnixMs: 1})
	a.read()
	a.next(proto.TypeResult, proto.Result{TaskID: "k2", TestID: "tX", Kind: proto.KindDNS, Status: proto.StatusFailed,
		Code: proto.CodeInternal}) // before ack, wrong test_id echo
	if _, err := s.WaitFor(ctx, proto.TypeResult, "k2"); err != nil {
		t.Fatal(err)
	}
	all := waitViolations(t, c, "seq", "two results", "unknown task", "before ack", "echo")
	// One skipped number is one violation: the expected seq resyncs after the gap.
	if n := strings.Count(all, "agent seq"); n != 1 {
		t.Errorf("%d seq violations, want exactly 1:\n%s", n, all)
	}
}

func TestBootstrapAndGatewayDown(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk", "eu", "us", "sg", "la"}})
	up := proto.Upgrade{Version: "v2.0.0", Channel: proto.ChannelStable, URL: c.URL + "/dl/x",
		SHA256: strings.Repeat("a", 64), Size: 1, Signature: "sig"}
	c.SetBootstrapUpgrade(&up, "v1.5.0")
	resp, err := c.Client.Get(c.URL + proto.BootstrapPath + "?platform=linux&arch=amd64&version=v1.0.0&channel=stable")
	if err != nil {
		t.Fatal(err)
	}
	var b proto.Bootstrap
	_ = json.NewDecoder(resp.Body).Decode(&b)
	resp.Body.Close()
	if len(b.Gateways) != 5 || b.FallbackURL != c.Gateway("fallback").URL || b.Gateways[0].URL != c.Gateway("hk").URL ||
		b.Gateways[4].ID != "la" || b.Gateways[4].Region != "la" {
		t.Fatalf("bootstrap = %+v", b)
	}
	if b.MinAgentVersion != "v1.5.0" || b.Upgrade == nil || b.Upgrade.Version != "v2.0.0" {
		t.Fatalf("bootstrap upgrade = %q %+v", b.MinAgentVersion, b.Upgrade)
	}
	if q := c.BootstrapQueries(); len(q) != 1 || q[0].Get("arch") != "amd64" {
		t.Fatalf("queries = %v", q)
	}
	hk := c.Gateway("hk")
	if err := hk.SetDown(true); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(hk.URL)
	if conn, err := net.DialTimeout("tcp", u.Host, time.Second); err == nil {
		conn.Close()
		t.Fatal("down gateway still accepts TCP")
	}
	if err := hk.SetDown(false); err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", u.Host, time.Second)
	if err != nil {
		t.Fatalf("gateway back up on the same port: %v", err)
	}
	conn.Close()
	if hk.URL != c.Gateway("hk").URL || hk.URL != b.Gateways[0].URL {
		t.Fatalf("gateway URL changed across down/up: %s vs %s", hk.URL, b.Gateways[0].URL)
	}
}

// Bootstrap reads Gateway.URL while another goroutine takes the gateway down
// and up; the URL must be written once, so -race stays quiet.
func TestBootstrapWhileGatewayToggles(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk", "eu"}})
	hk := c.Gateway("hk")
	want := hk.URL
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			resp, err := c.Client.Get(c.URL + proto.BootstrapPath + "?platform=linux&arch=amd64&version=v1.0.0&channel=stable")
			if err != nil {
				t.Errorf("bootstrap: %v", err)
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()
	for i := 0; i < 10; i++ {
		if err := hk.SetDown(true); err != nil {
			t.Error(err)
		}
		if err := hk.SetDown(false); err != nil {
			t.Error(err)
		}
	}
	close(stop)
	wg.Wait()
	if hk.URL != want {
		t.Fatalf("URL changed: %s -> %s", want, hk.URL)
	}
}

func TestDownGatewayDropsLiveSession(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nH", pub)
	connect(t, c, c.Gateway("hk").URL, "nH", priv)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := c.NextSession(ctx)
	if err != nil || s.Gateway != "hk" {
		t.Fatalf("session = %+v, %v", s, err)
	}
	if err := c.Gateway("hk").SetDown(true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("session survived SetDown(true)")
	}
	if _, err := s.Next(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("Next after close = %v, want ErrClosed", err)
	}
}

// A connection that is between hello and welcome when the gateway goes down
// must not reach welcome.
func TestDownGatewayCutsHandshakeInProgress(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nD", pub)
	hk := c.Gateway("hk")
	a := &rawAgent{t: t, conn: dial(t, c, hk.URL)}
	a.next(proto.TypeHello, helloFor("nD"))
	f := a.read()
	ch, err := proto.Payload[proto.Challenge](f)
	if err != nil || f.Type != proto.TypeChallenge {
		t.Fatalf("want challenge, got %+v", f)
	}
	if err := hk.SetDown(true); err != nil {
		t.Fatal(err)
	}
	a.next(proto.TypeAuth, proto.Auth{NodeID: "nD", Nonce: ch.Nonce, Signature: proto.SignAuth(priv, "nD", ch.Nonce)})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, b, err := a.conn.Read(ctx)
	if err == nil {
		t.Fatalf("a down gateway sent a frame after the handshake: %s", b)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("connection stayed open on a down gateway")
	}
	sctx, scancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer scancel()
	if s, err := c.NextSession(sctx); err == nil {
		t.Fatalf("a session of the down gateway was queued: %+v", s.Hello)
	}
}

func TestDownloadsAndRejections(t *testing.T) {
	c := Start(t, Options{})
	c.PutFile("linux/amd64/agent", []byte("BIN"))
	resp, err := c.Client.Get(c.URL + "/dl/linux/amd64/agent")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	resp.Body.Close()
	if buf.String() != "BIN" || c.Downloads("linux/amd64/agent") != 1 {
		t.Fatalf("download = %q (%d)", buf.String(), c.Downloads("linux/amd64/agent"))
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nB", pub)
	c.RejectProtocol(true)
	a := &rawAgent{t: t, conn: dial(t, c, c.Gateway("fallback").URL)}
	a.next(proto.TypeHello, helloFor("nB"))
	f := a.read()
	e, _ := proto.Payload[proto.ErrorFrame](f)
	if f.Type != proto.TypeError || e.Code != proto.CodeProtocolVersion {
		t.Fatalf("want protocol_version error, got %+v", f)
	}
}

func TestDownloadFromDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "linux"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "linux", "agent.bin"), []byte("FROMDIR"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := Start(t, Options{DLDir: dir})
	get := func(name string) (int, string) {
		resp, err := c.Client.Get(c.URL + "/dl/" + name)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, body := get("linux/agent.bin"); code != 200 || body != "FROMDIR" {
		t.Fatalf("dir download = %d %q", code, body)
	}
	if code, _ := get("linux/missing"); code != http.StatusNotFound {
		t.Fatalf("missing file = %d, want 404", code)
	}
	if c.Downloads("linux/agent.bin") != 1 {
		t.Fatalf("Downloads = %d, want 1", c.Downloads("linux/agent.bin"))
	}
}

func TestRejectVersionDropsConnection(t *testing.T) {
	c := Start(t, Options{})
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nV", pub)
	c.RejectVersion("v0.0.1", true)
	a := &rawAgent{t: t, conn: dial(t, c, c.Gateway("fallback").URL)}
	h := helloFor("nV")
	h.AgentVersion = "v0.0.1"
	a.next(proto.TypeHello, h)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, b, err := a.conn.Read(ctx); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want the connection dropped, got frame %s / %v", b, err)
	}
}

func TestAuthFailureAndClockSkew(t *testing.T) {
	c := Start(t, Options{ClockSkew: time.Hour})
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nK", pub)
	a := &rawAgent{t: t, conn: dial(t, c, c.Gateway("fallback").URL)}
	a.next(proto.TypeHello, helloFor("nK"))
	f := a.read()
	ch, err := proto.Payload[proto.Challenge](f)
	if err != nil || f.Type != proto.TypeChallenge {
		t.Fatalf("want challenge, got %+v", f)
	}
	if d := time.UnixMilli(ch.ServerTimeMs).Sub(time.Now().Add(time.Hour)); d < -time.Minute || d > time.Minute {
		t.Fatalf("server_time_ms is %v off the skewed center clock", d)
	}
	a.next(proto.TypeAuth, proto.Auth{NodeID: "nK", Nonce: ch.Nonce, Signature: proto.SignAuth(other, "nK", ch.Nonce)})
	f = a.read()
	if e, _ := proto.Payload[proto.ErrorFrame](f); f.Type != proto.TypeError || e.Code != proto.CodeAuthFailed {
		t.Fatalf("want auth_failed, got %+v", f)
	}
}

func TestPushedUpgradeResultAckAndSendError(t *testing.T) {
	c := Start(t, Options{})
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nC", pub)
	push := proto.Upgrade{Version: "v9.0.0", Channel: "stable", URL: c.URL + "/dl/x",
		SHA256: strings.Repeat("a", 64), Size: 1, Signature: "sig"}
	c.SetPushUpgrade(&push)
	a := connect(t, c, c.Gateway("fallback").URL, "nC", priv)
	if f := a.read(); f.Type != proto.TypeUpgrade {
		t.Fatalf("want the pushed upgrade right after welcome, got %+v", f)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := c.NextSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	runTask := func(id string) {
		_ = s.SendTask(proto.Task{TaskID: id, TestID: "t1", Kind: proto.KindDNS, Params: []byte(`{}`),
			DeadlineUnixMs: time.Now().Add(time.Minute).UnixMilli()})
		if f := a.read(); f.Type != proto.TypeTask {
			t.Fatalf("want task, got %+v", f)
		}
		a.next(proto.TypeAck, proto.Ack{TaskID: id, TestID: "t1", Kind: proto.KindDNS, Accepted: true})
		a.next(proto.TypeResult, proto.Result{TaskID: id, TestID: "t1", Kind: proto.KindDNS, Status: proto.StatusFailed,
			Code: proto.CodeDNSFailed, StartedUnixMs: 1, FinishedUnixMs: 2})
		if _, err := s.WaitFor(ctx, proto.TypeResult, id); err != nil {
			t.Fatal(err)
		}
	}
	runTask("k1")
	f := a.read()
	ra, _ := proto.Payload[proto.ResultAck](f)
	if f.Type != proto.TypeResultAck || ra.TaskID != "k1" || c.ResultAcks("k1") != 1 {
		t.Fatalf("want result_ack for k1, got %+v (acks %d)", f, c.ResultAcks("k1"))
	}
	c.SetResultAck(false) // JetStream unavailable: the gateway keeps quiet
	runTask("k2")
	if c.ResultAcks("k2") != 0 {
		t.Fatal("result_ack sent while acks are off")
	}
	errc := make(chan error, 1)
	go func() { errc <- s.SendError(proto.CodeDuplicateSession, "replaced by a newer session") }()
	f = a.read()
	if e, _ := proto.Payload[proto.ErrorFrame](f); f.Type != proto.TypeError || e.Code != proto.CodeDuplicateSession {
		t.Fatalf("want duplicate_session, got %+v", f)
	}
	rctx, rcancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer rcancel()
	if _, _, err := a.conn.Read(rctx); err == nil {
		t.Fatal("connection still open after SendError")
	}
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
}

// With result_ack off (JetStream unavailable) the gateway still acks a result
// it refuses for good, and only those. Each refused result is still a contract
// violation of the agent.
func TestRefusedResultsAreAckedWhenAcksAreOff(t *testing.T) {
	// The center clock runs 20 minutes ahead: a deadline 5 minutes ahead of the
	// local clock is 15 minutes past for the center (grace is 10), one 15 minutes
	// ahead is still 5 minutes short.
	c, a, s := newSession(t, Options{NoResultAck: true, ClockSkew: 20 * time.Minute})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	okData := pingData(t)
	run := func(id string, deadline time.Duration, mut func(*proto.Result)) {
		t.Helper()
		if err := s.SendTask(proto.Task{TaskID: id, TestID: "t1", Kind: proto.KindPing, Params: []byte(`{}`),
			DeadlineUnixMs: time.Now().Add(deadline).UnixMilli()}); err != nil {
			t.Fatal(err)
		}
		if f := a.read(); f.Type != proto.TypeTask {
			t.Fatalf("want task, got %+v", f)
		}
		a.next(proto.TypeAck, proto.Ack{TaskID: id, TestID: "t1", Kind: proto.KindPing, Accepted: true})
		r := proto.Result{TaskID: id, TestID: "t1", Kind: proto.KindPing, Status: proto.StatusOK,
			StartedUnixMs: 1, FinishedUnixMs: 2, Data: okData}
		if mut != nil {
			mut(&r)
		}
		a.next(proto.TypeResult, r)
		if _, err := s.WaitFor(ctx, proto.TypeResult, id); err != nil {
			t.Fatal(err)
		}
	}
	wantAck := func(id string) {
		t.Helper()
		f := a.read()
		ra, _ := proto.Payload[proto.ResultAck](f)
		if f.Type != proto.TypeResultAck || ra.TaskID != id || c.ResultAcks(id) != 1 {
			t.Fatalf("want one result_ack for %s, got %+v (acks %d)", id, f, c.ResultAcks(id))
		}
	}

	run("k-good", 15*time.Minute, nil)
	if c.ResultAcks("k-good") != 0 {
		t.Fatal("a valid result was acked while acks are off")
	}
	run("k-echo", 15*time.Minute, func(r *proto.Result) { r.TestID = "other" })
	wantAck("k-echo")
	run("k-data", 15*time.Minute, func(r *proto.Result) { r.Data = []byte(`{"x":1}`) })
	wantAck("k-data")
	run("k-status", 15*time.Minute, func(r *proto.Result) { r.Status = "weird" })
	wantAck("k-status")
	run("k-code", 15*time.Minute, func(r *proto.Result) {
		r.Status, r.Code, r.Data = proto.StatusFailed, "bogus_code", nil
	})
	wantAck("k-code")
	run("k-late", 5*time.Minute, nil)
	wantAck("k-late")
	// A result for a task the center never sent.
	a.next(proto.TypeResult, proto.Result{TaskID: "k-ghost", TestID: "t1", Kind: proto.KindPing,
		Status: proto.StatusFailed, Code: proto.CodeInternal, StartedUnixMs: 1, FinishedUnixMs: 2})
	if _, err := s.WaitFor(ctx, proto.TypeResult, "k-ghost"); err != nil {
		t.Fatal(err)
	}
	wantAck("k-ghost")

	all := waitViolations(t, c, "echo", "result data", "unknown status", "unknown code", "unknown task k-ghost")
	if strings.Contains(all, "task k-good") || strings.Contains(all, "task k-late") {
		t.Errorf("a valid or merely late result was reported as a violation:\n%s", all)
	}
}

func TestResultAndAckChecks(t *testing.T) {
	type step struct {
		ft      proto.FrameType
		payload any
	}
	refuse := func(code proto.ErrorCode) step {
		return step{proto.TypeAck, proto.Ack{TaskID: "k", TestID: "t1", Kind: proto.KindPing, Code: code}}
	}
	rejected := func(code proto.ErrorCode) step {
		return step{proto.TypeResult, proto.Result{TaskID: "k", TestID: "t1", Kind: proto.KindPing,
			Status: proto.StatusRejected, Code: code, StartedUnixMs: 1, FinishedUnixMs: 2}}
	}
	accept := step{proto.TypeAck, proto.Ack{TaskID: "k", TestID: "t1", Kind: proto.KindPing, Accepted: true}}
	failed := func(mut func(*proto.Result)) step {
		r := proto.Result{TaskID: "k", TestID: "t1", Kind: proto.KindPing, Status: proto.StatusFailed,
			Code: proto.CodeInternal, StartedUnixMs: 1, FinishedUnixMs: 2}
		mut(&r)
		return step{proto.TypeResult, r}
	}
	// Frames the runtime may write between the refusal ack and the rejected
	// result of "k": a heartbeat, and the ack and result of the other task "k2"
	// (Manager.reject sends the two frames with separate writes).
	heartbeat := step{proto.TypeHeartbeat, proto.Heartbeat{}}
	ack2 := step{proto.TypeAck, proto.Ack{TaskID: "k2", TestID: "t1", Kind: proto.KindPing, Accepted: true}}
	ok2 := step{proto.TypeResult, proto.Result{TaskID: "k2", TestID: "t1", Kind: proto.KindPing, Status: proto.StatusOK,
		StartedUnixMs: 1, FinishedUnixMs: 2, Data: pingData(t)}}
	progressK := step{proto.TypeProgress, proto.Progress{TaskID: "k", TestID: "t1", Kind: proto.KindPing, Step: 1,
		Data: json.RawMessage(`{}`)}}
	cases := []struct {
		name  string
		steps []step
		want  string // substring of a violation; "" = none allowed
	}{
		{"data null", []step{accept, failed(func(r *proto.Result) { r.Data = json.RawMessage("null") })}, "null"},
		{"invalid data on a failed result", []step{accept, failed(func(r *proto.Result) { r.Data = json.RawMessage(`{"bogus":1}`) })}, "result data"},
		{"valid partial data on a timeout", []step{accept, failed(func(r *proto.Result) {
			r.Status, r.Code, r.Data = proto.StatusTimeout, proto.CodeTimeout, pingData(t)
		})}, ""},
		{"no data on a failed result", []step{accept, failed(func(r *proto.Result) {})}, ""},
		{"unknown status", []step{accept, failed(func(r *proto.Result) { r.Status = "weird" })}, "unknown status"},
		{"unknown result code", []step{accept, failed(func(r *proto.Result) { r.Code = "bogus_code" })}, "unknown code"},
		{"unknown refusal code", []step{refuse("nope"), rejected("nope")}, "unknown code"},
		{"refusal then result", []step{refuse(proto.CodeNodeBusy), rejected(proto.CodeNodeBusy)}, ""},
		{"heartbeat between refusal and rejected result", []step{refuse(proto.CodeNodeBusy), heartbeat, rejected(proto.CodeNodeBusy)}, ""},
		{"other task between refusal and rejected result", []step{refuse(proto.CodeNodeBusy), ack2, ok2, rejected(proto.CodeNodeBusy)}, ""},
		{"heartbeat and other task between refusal and rejected result", []step{refuse(proto.CodeNodeBusy), heartbeat, ack2, heartbeat, ok2, rejected(proto.CodeNodeBusy)}, ""},
		{"progress of the refused task", []step{refuse(proto.CodeNodeBusy), progressK, rejected(proto.CodeNodeBusy)}, "before an accepting ack"},
		{"second ack of the refused task", []step{refuse(proto.CodeNodeBusy), accept, rejected(proto.CodeNodeBusy)}, "second ack"},
		{"refusal and result with different codes", []step{refuse(proto.CodeNodeBusy), rejected(proto.CodeNodeLimit)}, "refused with"},
		{"refusal ended by a non-rejected result", []step{refuse(proto.CodeNodeBusy), failed(func(r *proto.Result) { r.Code = proto.CodeNodeBusy })}, "refused with"},
		{"accepted task ends as rejected", []step{accept, rejected(proto.CodeNodeBusy)}, "accepted task"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, a, s := newSession(t, Options{})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			for _, id := range []string{"k", "k2"} {
				if err := s.SendTask(proto.Task{TaskID: id, TestID: "t1", Kind: proto.KindPing, Params: []byte(`{}`),
					DeadlineUnixMs: time.Now().Add(time.Minute).UnixMilli()}); err != nil {
					t.Fatal(err)
				}
				if f := a.read(); f.Type != proto.TypeTask {
					t.Fatalf("want task, got %+v", f)
				}
			}
			for _, st := range tc.steps {
				a.next(st.ft, st.payload)
			}
			if _, err := s.WaitFor(ctx, proto.TypeResult, "k"); err != nil {
				t.Fatal(err)
			}
			all := strings.Join(c.Violations(), "\n")
			switch {
			case tc.want == "" && all != "":
				t.Fatalf("unexpected violations:\n%s", all)
			case tc.want != "" && !strings.Contains(all, tc.want):
				t.Fatalf("violation %q not recorded; got:\n%s", tc.want, all)
			}
		})
	}
}

func TestHelloChecks(t *testing.T) {
	ids := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("k%d", i)
		}
		return out
	}
	cases := []struct {
		name string
		mut  func(*proto.Hello)
		want string // substring of a violation; "" = none allowed
	}{
		{"stable channel", func(h *proto.Hello) {}, ""},
		{"beta channel", func(h *proto.Hello) { h.Channel = proto.ChannelBeta }, ""},
		{"empty channel", func(h *proto.Hello) { h.Channel = "" }, "channel"},
		{"unknown arch", func(h *proto.Hello) { h.Arch = "sparc" }, "arch"},
		{"max buffered tasks", func(h *proto.Hello) { h.BufferedTasks = ids(proto.MaxBufferedTaskIDs) }, ""},
		{"too many buffered tasks", func(h *proto.Hello) { h.BufferedTasks = ids(proto.MaxBufferedTaskIDs + 1) }, "buffered_tasks"},
		{"hello of 16 KiB", func(h *proto.Hello) { h.CPUModel = strings.Repeat("x", 16<<10) }, "16 KiB"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(c.Close)
			pub, priv, _ := ed25519.GenerateKey(rand.Reader)
			c.AddNode("nH", pub)
			h := helloFor("nH")
			tc.mut(&h)
			connectWith(t, c, c.Gateway("fallback").URL, h, priv)
			all := strings.Join(c.Violations(), "\n")
			switch {
			case tc.want == "" && all != "":
				t.Fatalf("unexpected violations:\n%s", all)
			case tc.want != "" && !strings.Contains(all, tc.want):
				t.Fatalf("violation %q not recorded; got:\n%s", tc.want, all)
			}
		})
	}
}

// The queue of sessions nobody took with NextSession is bounded; when it is
// full the oldest untaken session is dropped from it, silently.
func TestSessionQueueDropsOldestWithoutViolation(t *testing.T) {
	c := Start(t, Options{})
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	const total = 66
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("n%d", i)
		c.AddNode(id, pub)
		connect(t, c, c.Gateway("fallback").URL, id, priv)
	}
	var got []string
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		s, err := c.NextSession(ctx)
		cancel()
		if err != nil {
			t.Fatalf("queue ran dry after %v: %v", got, err)
		}
		got = append(got, s.Hello.NodeID)
		if s.Hello.NodeID == fmt.Sprintf("n%d", total-1) {
			break
		}
	}
	if len(got) != cap(c.sessions) || got[0] != "n2" {
		t.Fatalf("queued sessions %v: want the newest %d, oldest dropped (first n2)", got, cap(c.sessions))
	}
}

// SetBootstrapDown makes only the bootstrap endpoint answer 503; register and
// downloads keep working, gateways stay up.
func TestSetBootstrapDown(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}, Tokens: map[string]string{"tok": "nBoot1"}})
	get := func() int {
		resp, err := c.Client.Get(c.URL + proto.BootstrapPath + "?platform=linux&arch=amd64&version=v1.0.0&channel=stable")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	c.PutFile("f", []byte("x"))
	if code := get(); code != http.StatusOK {
		t.Fatalf("bootstrap = %d", code)
	}
	c.SetBootstrapDown(true)
	if code := get(); code != http.StatusServiceUnavailable {
		t.Fatalf("bootstrap while down = %d, want 503", code)
	}
	if n := len(c.BootstrapQueries()); n != 2 {
		t.Fatalf("queries = %d; a refused request is still recorded", n)
	}
	if resp, err := c.Client.Get(c.URL + "/dl/f"); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("download while bootstrap is down: %v %v", resp, err)
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	if code, out := postRegister(t, c, "tok", pub); code != http.StatusOK || out.NodeID != "nBoot1" {
		t.Fatalf("register while bootstrap is down = %d %+v", code, out)
	}
	c.SetBootstrapDown(false)
	if code := get(); code != http.StatusOK {
		t.Fatalf("bootstrap after = %d", code)
	}
}

// SetActiveGateways restricts the gateways bootstrap lists (only active
// gateways are listed); nil lists every gateway again. The listeners of the
// gateways left out keep working.
func TestSetActiveGateways(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk", "eu", "us"}})
	ids := func() []string {
		b, raw := fetchBootstrap(t, c)
		if b.FallbackURL != c.Gateway("fallback").URL {
			t.Fatalf("bootstrap without the fallback: %s", raw)
		}
		out := []string{}
		for _, g := range b.Gateways {
			out = append(out, g.ID)
		}
		return out
	}
	if got := ids(); strings.Join(got, ",") != "hk,eu,us" {
		t.Fatalf("default gateways = %v, want all", got)
	}
	c.SetActiveGateways([]string{"us", "hk", "xx"})
	if got := ids(); strings.Join(got, ",") != "hk,us" {
		t.Fatalf("active [us hk xx] lists %v, want hk,us (bootstrap order, unknown IDs ignored)", got)
	}
	c.SetActiveGateways([]string{})
	if got := ids(); len(got) != 0 {
		t.Fatalf("an empty active list lists %v", got)
	}
	c.SetActiveGateways(nil)
	if got := ids(); strings.Join(got, ",") != "hk,eu,us" {
		t.Fatalf("after SetActiveGateways(nil): %v, want all", got)
	}

	c.SetActiveGateways([]string{"hk"})
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nAct", pub)
	connect(t, c, c.Gateway("eu").URL, "nAct", priv)
	if s := nextSession(t, c); s.Gateway != "eu" {
		t.Fatalf("session on %s, want eu (a gateway left out of bootstrap still listens)", s.Gateway)
	}
}

// dialStatus dials url and returns the HTTP status of the refused upgrade; it
// fails the test when the dial succeeds or never got an HTTP answer.
func dialStatus(t *testing.T, url string, cfg *tls.Config) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}}})
	if err == nil {
		conn.CloseNow()
		t.Fatalf("dial of %s accepted", url)
	}
	if resp == nil {
		t.Fatalf("dial of %s got no HTTP answer: %v", url, err)
	}
	return resp.StatusCode
}

// A draining gateway refuses new handshakes with HTTP 503 on both paths but
// keeps its live sessions; SetDraining(false) accepts again. Handshakes counts
// every WebSocket request, refused ones included.
func TestSetDraining(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	g := c.Gateway("hk")
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nDr", pub)
	a := connect(t, c, g.URL, "nDr", priv)
	domainSess := nextSession(t, c)
	d := handshakeOn(t, dialDirect(t, g), helloFor("nDr"), priv)
	directSess := nextSession(t, c)
	if n := g.Handshakes(); n != 2 {
		t.Fatalf("Handshakes = %d after two sessions, want 2", n)
	}

	g.SetDraining(true)
	if code := dialStatus(t, g.URL, &tls.Config{RootCAs: c.RootCAs}); code != http.StatusServiceUnavailable {
		t.Fatalf("domain path while draining: HTTP %d, want 503", code)
	}
	if code := dialStatus(t, "wss://"+g.DirectAddr+"/v1/ws", pinnedConfig(t, g)); code != http.StatusServiceUnavailable {
		t.Fatalf("IP-direct path while draining: HTTP %d, want 503", code)
	}
	if n := g.Handshakes(); n != 4 {
		t.Fatalf("Handshakes = %d, want 4 (refused requests count)", n)
	}
	if !tcpUp(domainHost(t, g)) || !tcpUp(g.DirectAddr) {
		t.Fatal("a draining gateway must keep listening")
	}
	// The live sessions keep working.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a.next(proto.TypeHeartbeat, proto.Heartbeat{})
	d.next(proto.TypeHeartbeat, proto.Heartbeat{})
	if _, err := domainSess.WaitFor(ctx, proto.TypeHeartbeat, ""); err != nil {
		t.Fatalf("live domain session while draining: %v", err)
	}
	if _, err := directSess.WaitFor(ctx, proto.TypeHeartbeat, ""); err != nil {
		t.Fatalf("live IP-direct session while draining: %v", err)
	}
	if ended(domainSess, 0) || ended(directSess, 0) {
		t.Fatal("draining dropped a live session")
	}
	sctx, scancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer scancel()
	if s, err := c.NextSession(sctx); err == nil {
		t.Fatalf("a session reached welcome on a draining gateway: %+v", s.Hello)
	}

	g.SetDraining(false)
	connect(t, c, g.URL, "nDr", priv)
	if s := nextSession(t, c); s.Gateway != "hk" || s.Direct {
		t.Fatalf("session after draining = %s direct=%v", s.Gateway, s.Direct)
	}
}
