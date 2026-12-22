package fakegw

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"go.cloud.me/test-agent/proto"
)

// dialProbe opens the probe endpoint of g: over the domain path with the fake's
// CA, or over the IP-direct path (direct) with the pinned config.
func dialProbe(t *testing.T, c *Center, g *Gateway, direct bool) *websocket.Conn {
	t.Helper()
	conn, resp, err := tryDialProbe(c, g, direct, t)
	if err != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		t.Fatalf("probe dial (direct=%v): %v (HTTP %d)", direct, err, code)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return conn
}

func tryDialProbe(c *Center, g *Gateway, direct bool, t *testing.T) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	u, cfg := strings.TrimSuffix(g.URL, "/v1/ws")+proto.RTTProbePath, &tls.Config{RootCAs: c.RootCAs}
	if direct {
		u, cfg = "wss://"+g.DirectAddr+proto.RTTProbePath, pinnedConfig(t, g)
	}
	return websocket.Dial(ctx, u, &websocket.DialOptions{HTTPClient: &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}}})
}

// probeHandshake sends hello (Seq 1) and auth (Seq 2) like a probe does, the
// auth signed over proto.ProbeAuthMessage, and returns the agent without
// reading anything after the auth.
func probeHandshake(t *testing.T, conn *websocket.Conn, h proto.Hello, priv ed25519.PrivateKey) *rawAgent {
	t.Helper()
	return probeHandshakeSigned(t, conn, h, func(nonce string) string { return proto.SignProbeAuth(priv, h.NodeID, nonce) })
}

// probeHandshakeSigned is probeHandshake with the signature made by sign.
func probeHandshakeSigned(t *testing.T, conn *websocket.Conn, h proto.Hello, sign func(nonce string) string) *rawAgent {
	t.Helper()
	a := &rawAgent{t: t, conn: conn}
	a.next(proto.TypeHello, h)
	f := a.read()
	ch, err := proto.Payload[proto.Challenge](f)
	if err != nil || f.Type != proto.TypeChallenge || ch.Nonce == "" {
		t.Fatalf("want challenge, got %+v", f)
	}
	a.challenge = ch
	a.next(proto.TypeAuth, proto.Auth{NodeID: h.NodeID, Nonce: ch.Nonce, Signature: sign(ch.Nonce)})
	return a
}

// wantClose waits for the gateway's close of the WebSocket and checks its
// status, and, for a normal closure, the reason "probe".
func wantClose(t *testing.T, conn *websocket.Conn, want websocket.StatusCode) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, b, err := conn.Read(ctx)
	if err == nil {
		t.Fatalf("got a frame %s, want the gateway to close with status %d", b, want)
	}
	if got := websocket.CloseStatus(err); got != want {
		t.Fatalf("read after auth: %v (close status %d), want %d", err, got, want)
	}
	var ce websocket.CloseError
	if want == websocket.StatusNormalClosure && (!errors.As(err, &ce) || ce.Reason != "probe") {
		t.Fatalf("normal closure %v, want the reason %q", err, "probe")
	}
}

func probeNode(t *testing.T, c *Center, nodeID string) ed25519.PrivateKey {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode(nodeID, pub)
	return priv
}

// A probe is hello, challenge, auth and then the gateway's normal close, on the
// domain path and on the IP-direct path, and the gateway records it. It is not
// a session: no handshake is counted and nothing reaches NextSession.
func TestProbeRecordedAndClosedNormally(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk", "eu"}})
	g := c.Gateway("hk")
	priv := probeNode(t, c, "nP1")
	before := time.Now()
	for _, direct := range []bool{false, true} {
		a := probeHandshake(t, dialProbe(t, c, g, direct), helloFor("nP1"), priv)
		wantClose(t, a.conn, websocket.StatusNormalClosure)
	}
	probes := g.Probes()
	if len(probes) != 2 {
		t.Fatalf("probes = %+v, want 2", probes)
	}
	for i, p := range probes {
		if p.NodeID != "nP1" || p.Direct != (i == 1) || p.At.Before(before) || p.At.After(time.Now()) {
			t.Fatalf("probe %d = %+v", i, p)
		}
	}
	if n := len(c.Gateway("eu").Probes()); n != 0 {
		t.Fatalf("eu recorded %d probes it never got", n)
	}
	if n := g.Handshakes(); n != 0 {
		t.Fatalf("Handshakes = %d: a probe is not a session handshake", n)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if s, err := c.NextSession(ctx); err == nil {
		t.Fatalf("a probe produced a session on %s", s.Gateway)
	}
}

// A signature that does not verify with the registered key (or a node that is
// not registered) gets auth_failed and is never recorded; the fake does not
// count it as a protocol violation either (the agent behaved).
func TestProbeBadSignatureIsRefused(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	g := c.Gateway("hk")
	_ = probeNode(t, c, "nP1")
	_, otherKey, _ := ed25519.GenerateKey(rand.Reader)
	for _, tc := range []struct {
		name, node string
		key        ed25519.PrivateKey
	}{{"wrong key", "nP1", otherKey}, {"unknown node", "nNobody", otherKey}} {
		a := probeHandshake(t, dialProbe(t, c, g, false), helloFor(tc.node), tc.key)
		f := a.read()
		e, _ := proto.Payload[proto.ErrorFrame](f)
		if f.Type != proto.TypeError || e.Code != proto.CodeAuthFailed {
			t.Fatalf("%s: got %+v, want an auth_failed error frame", tc.name, f)
		}
	}
	if n := len(g.Probes()); n != 0 {
		t.Fatalf("%d probes recorded for bad signatures", n)
	}
}

// A probe is answered with a signature over proto.ProbeAuthMessage. The
// registered key's signature over the session's message (proto.SignAuth) is
// refused with auth_failed and never recorded, on the domain path and on the
// IP-direct path.
func TestProbeWithSessionSignatureIsRefused(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	g := c.Gateway("hk")
	priv := probeNode(t, c, "nP1")
	for _, direct := range []bool{false, true} {
		a := probeHandshakeSigned(t, dialProbe(t, c, g, direct), helloFor("nP1"),
			func(nonce string) string { return proto.SignAuth(priv, "nP1", nonce) })
		f := a.read()
		e, _ := proto.Payload[proto.ErrorFrame](f)
		if f.Type != proto.TypeError || e.Code != proto.CodeAuthFailed {
			t.Fatalf("direct=%v: got %+v, want an auth_failed error frame", direct, f)
		}
		wantClose(t, a.conn, websocket.StatusPolicyViolation)
	}
	if n := len(g.Probes()); n != 0 {
		t.Fatalf("%d probes recorded for session signatures", n)
	}
	// The same node with the probe signature is accepted.
	a := probeHandshake(t, dialProbe(t, c, g, false), helloFor("nP1"), priv)
	wantClose(t, a.conn, websocket.StatusNormalClosure)
	if n := len(g.Probes()); n != 1 {
		t.Fatalf("probes = %d, want 1", n)
	}
}

// A probe signature never logs a session in: the session handshake still
// verifies proto.AuthMessage only.
func TestSessionWithProbeSignatureIsRefused(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	g := c.Gateway("hk")
	priv := probeNode(t, c, "nP1")
	a := probeHandshakeSigned(t, dial(t, c, g.URL), helloFor("nP1"), func(nonce string) string { return proto.SignProbeAuth(priv, "nP1", nonce) })
	f := a.read()
	e, _ := proto.Payload[proto.ErrorFrame](f)
	if f.Type != proto.TypeError || e.Code != proto.CodeAuthFailed {
		t.Fatalf("got %+v, want an auth_failed error frame", f)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel2()
	if s, err := c.NextSession(ctx2); err == nil {
		t.Fatalf("a probe signature logged a session in on %s", s.Gateway)
	}
}

// A gateway in draining still takes probes: draining is about new sessions
// only.
func TestDrainingGatewayTakesProbes(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	g := c.Gateway("hk")
	priv := probeNode(t, c, "nP1")
	g.SetDraining(true)
	for _, direct := range []bool{false, true} {
		a := probeHandshake(t, dialProbe(t, c, g, direct), helloFor("nP1"), priv)
		wantClose(t, a.conn, websocket.StatusNormalClosure)
	}
	if n := len(g.Probes()); n != 2 {
		t.Fatalf("probes = %d, want 2", n)
	}
}

// The probe endpoint of a gateway that is down answers HTTP 503 on both paths;
// the session endpoint is unaffected.
func TestProbeDownAnswers503(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	g := c.Gateway("hk")
	priv := probeNode(t, c, "nP1")
	g.SetProbeDown(true)
	for _, direct := range []bool{false, true} {
		conn, resp, err := tryDialProbe(c, g, direct, t)
		if err == nil {
			conn.CloseNow()
			t.Fatalf("direct=%v: probe dial succeeded on a gateway with its probe endpoint down", direct)
		}
		if resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("direct=%v: %v (response %v), want HTTP 503", direct, err, resp)
		}
	}
	connect(t, c, g.URL, "nP1", priv) // sessions still work
	g.SetProbeDown(false)
	a := probeHandshake(t, dialProbe(t, c, g, false), helloFor("nP1"), priv)
	wantClose(t, a.conn, websocket.StatusNormalClosure)
	if n := len(g.Probes()); n != 1 {
		t.Fatalf("probes = %d, want 1 (the one after SetProbeDown(false))", n)
	}
}

// A probe never replaces or disturbs the live session of the same node on the
// same gateway.
func TestProbeDoesNotTouchTheLiveSession(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	g := c.Gateway("hk")
	priv := probeNode(t, c, "nP1")
	connect(t, c, g.URL, "nP1", priv)
	s := nextSession(t, c)
	a := probeHandshake(t, dialProbe(t, c, g, false), helloFor("nP1"), priv)
	wantClose(t, a.conn, websocket.StatusNormalClosure)
	if ended(s, 300*time.Millisecond) {
		t.Fatal("the live session ended because of a probe")
	}
	if fr := s.Frames(); len(fr) != 0 {
		t.Fatalf("the live session saw frames: %+v", fr)
	}
	if n := len(g.Probes()); n != 1 {
		t.Fatalf("probes = %d, want 1", n)
	}
}

// The fake checks what a probe may and may not do and records a violation for
// each deviation (the agent's own tests rely on that).
func TestProbeViolations(t *testing.T) {
	hello := func(f func(*proto.Hello)) proto.Hello { h := helloFor("nP1"); f(&h); return h }
	for _, tc := range []struct {
		name  string
		hello proto.Hello
		run   func(t *testing.T, a *rawAgent)
		want  string
		wait  time.Duration // Options.ProbeFrameWait
	}{
		{"buffered_tasks", hello(func(h *proto.Hello) { h.BufferedTasks = []string{"t1"} }), nil, "buffered_tasks", 0},
		{"last_upgrade", hello(func(h *proto.Hello) {
			h.LastUpgrade = &proto.UpgradeReport{FromVersion: "v1.0.0", ToVersion: "v1.1.0", Outcome: proto.UpgradeFailed, Reason: "bad_signature", AtUnixMs: 1}
		}), nil, "last_upgrade", 0},
		{"invalid hello", hello(func(h *proto.Hello) { h.Channel = "nightly" }), nil, "agent frame #1", 0},
		// The heartbeat right after the auth must be read before the close. The fake waits for it
		// as long as for any frame of a probe: its read ends the wait, however late a busy host
		// lets this test send it (a fixed 200 ms missed one).
		{"frame after auth", helloFor("nP1"), func(t *testing.T, a *rawAgent) { a.next(proto.TypeHeartbeat, proto.Heartbeat{}) }, "frame after auth",
			probeTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(Options{Gateways: []string{"hk"}, ProbeFrameWait: tc.wait})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(c.Close)
			priv := probeNode(t, c, "nP1")
			a := probeHandshake(t, dialProbe(t, c, c.Gateway("hk"), false), tc.hello, priv)
			if tc.run != nil {
				tc.run(t, a)
			}
			waitViolations(t, c, tc.want)
		})
	}

	t.Run("hello with Seq 2", func(t *testing.T) {
		c, err := New(Options{Gateways: []string{"hk"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		conn := dialProbe(t, c, c.Gateway("hk"), false)
		a := &rawAgent{t: t, conn: conn}
		a.send(proto.TypeHello, 2, helloFor("nP1"))
		waitViolations(t, c, "seq 2, want 1")
	})
}

// Only regional gateways serve probes: a probe sent to the fallback endpoint is
// refused and recorded as a violation (agents must never probe the fallback).
func TestProbeOnFallbackIsAViolation(t *testing.T) {
	for name, o := range map[string]Options{
		"with a regional gateway": {Gateways: []string{"hk"}},
		"without one":             {},
		"fallback listed":         {ListFallback: true},
	} {
		t.Run(name, func(t *testing.T) { probeTheFallback(t, o) })
	}
}

func probeTheFallback(t *testing.T, o Options) {
	c, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	fb := c.Gateway("fallback")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, strings.TrimSuffix(fb.URL, "/v1/ws")+proto.RTTProbePath,
		&websocket.DialOptions{HTTPClient: &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: c.RootCAs}}}})
	if err == nil {
		conn.CloseNow()
		t.Fatal("the fallback accepted a probe")
	}
	if resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("fallback probe: %v (response %v), want HTTP 404", err, resp)
	}
	waitViolations(t, c, "fallback")
	if n := len(fb.Probes()); n != 0 {
		t.Fatalf("the fallback recorded %d probes", n)
	}
}
