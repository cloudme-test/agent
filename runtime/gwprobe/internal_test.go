package gwprobe

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/identity"
)

func TestProbeURL(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"wss://gw-hk.cloud.me/v1/ws", "wss://gw-hk.cloud.me/v1/rtt-probe"},
		{"wss://gw-hk.cloud.me:8443/v1/ws", "wss://gw-hk.cloud.me:8443/v1/rtt-probe"},
		{"wss://gw-hk.cloud.me/prefix/v1/ws", "wss://gw-hk.cloud.me/prefix/v1/rtt-probe"},
		{"wss://gw-hk.cloud.me", "wss://gw-hk.cloud.me/v1/rtt-probe"},
		{"wss://gw-hk.cloud.me/some/other/path/?token=x#frag", "wss://gw-hk.cloud.me/v1/rtt-probe"},
		{"wss://gw-hk.cloud.me/v1/ws?token=x#frag", "wss://gw-hk.cloud.me/v1/rtt-probe"},
		{"wss://user:pw@gw-hk.cloud.me/v1/ws", "wss://gw-hk.cloud.me/v1/rtt-probe"},
		{"wss://[2001:db8::1]:8443/v1/ws", "wss://[2001:db8::1]:8443/v1/rtt-probe"},
		{"ws://127.0.0.1:9/v1/ws", "ws://127.0.0.1:9/v1/rtt-probe"},
	} {
		got, err := probeURL(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("probeURL(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	for _, in := range []string{"", "gw-hk.cloud.me/v1/ws", "https://gw-hk.cloud.me/v1/ws", "wss:///v1/ws", "wss://%zz/v1/ws"} {
		if got, err := probeURL(in); err == nil {
			t.Errorf("probeURL(%q) = %q, want an error", in, got)
		}
	}
	pin := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	cands := directCandidates(proto.GatewayInfo{ID: "hk", Addrs: []string{"192.0.2.1:8443", "not an address", "[2001:db8::1]:8443", "192.0.2.3:0"}, CertPin: pin})
	if len(cands) != 2 || cands[0].URL != "wss://192.0.2.1:8443/v1/rtt-probe" || cands[1].URL != "wss://[2001:db8::1]:8443/v1/rtt-probe" ||
		cands[0].Pin != pin || cands[1].Pin != pin || cands[0].ID != "hk" {
		t.Errorf("directCandidates = %+v, want the two usable addresses in list order", cands)
	}
	for name, g := range map[string]proto.GatewayInfo{
		"no pin":        {ID: "hk", Addrs: []string{"192.0.2.1:8443"}},
		"malformed pin": {ID: "hk", Addrs: []string{"192.0.2.1:8443"}, CertPin: "not a pin"},
		"no address":    {ID: "hk", CertPin: pin},
	} {
		if cands := directCandidates(g); len(cands) != 0 {
			t.Errorf("directCandidates(%s) = %+v, want none", name, cands)
		}
	}
}

// badGateway is a gateway that speaks the probe handshake up to auth and then
// does what mode says, to check how Probe ends in each case. It checks the
// auth like the real gateway: a signature over proto.ProbeAuthMessage.
type badGateway struct {
	t    *testing.T
	mode string // "accept", "accept-other", "ratelimited", "hang", "error", "status", "frame", "abrupt", "nochallenge"
	pub  ed25519.PublicKey
	srv  *httptest.Server
}

func newBadGateway(t *testing.T, mode string, pub ed25519.PublicKey) *badGateway {
	g := &badGateway{t: t, mode: mode, pub: pub}
	g.srv = httptest.NewTLSServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *badGateway) url() string { return "wss" + strings.TrimPrefix(g.srv.URL, "https") + "/v1/ws" }

func (g *badGateway) tls() *tls.Config {
	pool := x509.NewCertPool()
	pool.AddCert(g.srv.Certificate())
	return &tls.Config{RootCAs: pool}
}

func (g *badGateway) write(ctx context.Context, conn *websocket.Conn, ft proto.FrameType, payload any) {
	b, err := proto.Encode(ft, 0, payload)
	if err != nil {
		g.t.Error(err)
		return
	}
	_ = conn.Write(ctx, websocket.MessageText, b)
}

func (g *badGateway) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != proto.RTTProbePath {
		http.NotFound(w, r)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if _, _, err := conn.Read(ctx); err != nil { // hello
		return
	}
	if g.mode == "nochallenge" {
		g.write(ctx, conn, proto.TypeError, proto.ErrorFrame{Code: proto.CodeProtocolVersion, Message: "no"})
		_ = conn.Close(websocket.StatusPolicyViolation, "")
		return
	}
	const nonce = "1800000000123.hk.Zm9v"
	g.write(ctx, conn, proto.TypeChallenge, proto.Challenge{Nonce: nonce, ServerTimeMs: time.Now().UnixMilli()})
	_, b, err := conn.Read(ctx) // auth
	if err != nil {
		return
	}
	f, err := proto.Decode(b)
	if err != nil || f.Type != proto.TypeAuth || f.Seq != 2 {
		g.t.Errorf("second frame %s, want auth with seq 2", b)
		return
	}
	a, _ := proto.Payload[proto.Auth](f)
	if !proto.VerifyProbeAuth(g.pub, a.NodeID, nonce, a.Signature) {
		g.write(ctx, conn, proto.TypeError, proto.ErrorFrame{Code: proto.CodeAuthFailed})
		_ = conn.Close(websocket.StatusPolicyViolation, string(proto.CodeAuthFailed))
		return
	}
	switch g.mode {
	case "accept":
		_ = conn.Close(websocket.StatusNormalClosure, "probe")
	case "accept-other":
		_ = conn.Close(websocket.StatusNormalClosure, "")
	case "ratelimited":
		_ = conn.Close(websocket.StatusPolicyViolation, "probe rate limited")
	case "hang":
		<-ctx.Done()
	case "error":
		g.write(ctx, conn, proto.TypeError, proto.ErrorFrame{Code: proto.CodeNodeDisabled, Message: "disabled"})
		_ = conn.Close(websocket.StatusPolicyViolation, "")
	case "status":
		_ = conn.Close(websocket.StatusTryAgainLater, "boom")
	case "frame":
		g.write(ctx, conn, proto.TypeConfig, proto.NodeConfig{})
		<-ctx.Done()
	case "abrupt":
		// the deferred CloseNow drops the connection without a close frame
	}
}

func testConfig(t *testing.T, g *badGateway, priv ed25519.PrivateKey) Config {
	return Config{Identity: identity.Identity{NodeID: "nProbe1", Key: priv}, TLS: g.tls(),
		Hello: proto.Hello{NodeID: "nProbe1", AgentVersion: "v1.0.0", Platform: proto.PlatformLinux, OS: "linux", Arch: proto.ArchAMD64}}
}

// The endings of a probe: any normal closure after the auth is a success,
// whatever its reason; the rate limit (1008 "probe rate limited", no error
// frame), an error frame, another close status, a frame or no answer at all are
// errors, and a gateway that never closes does not keep the agent waiting for
// longer than closeWait.
func TestProbeEndings(t *testing.T) {
	old := closeWait
	closeWait = 300 * time.Millisecond
	t.Cleanup(func() { closeWait = old })

	for _, tc := range []struct {
		mode string
		want string // substring of the error; "" = success
	}{
		{"accept", ""},
		{"accept-other", ""},
		{"ratelimited", "rate-limited"},
		{"hang", "close"},
		{"error", "node_disabled"},
		{"status", "1013"},
		{"frame", "config"},
		{"abrupt", "close"},
		{"nochallenge", "protocol_version"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			pub, priv, _ := ed25519.GenerateKey(rand.Reader)
			g := newBadGateway(t, tc.mode, pub)
			start := time.Now()
			err := Probe(context.Background(), testConfig(t, g, priv), proto.GatewayInfo{ID: "hk", URL: g.url(), Region: "hk"})
			if tc.want == "" {
				if err != nil {
					t.Fatalf("Probe = %v, want success", err)
				}
				return
			}
			if err == nil {
				t.Fatal("Probe succeeded")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
			if d := time.Since(start); d > 3*time.Second {
				t.Fatalf("took %v", d)
			}
		})
	}
}

// The probe is signed over proto.ProbeAuthMessage: a gateway that checks the
// session's message (proto.VerifyAuth) refuses it, and one that checks the
// probe's accepts it (badGateway).
func TestProbeSignsTheProbeMessage(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var gotAuth proto.Auth
	var nonce string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		if _, _, err := conn.Read(ctx); err != nil {
			return
		}
		random, _ := proto.NewNonce()
		nonce = proto.FormatNonce(time.Now(), "hk", random) // the probed gateway's challenge
		b, _ := proto.Encode(proto.TypeChallenge, 0, proto.Challenge{Nonce: nonce, ServerTimeMs: 1})
		_ = conn.Write(ctx, websocket.MessageText, b)
		_, b, err = conn.Read(ctx)
		if err != nil {
			return
		}
		f, _ := proto.Decode(b)
		gotAuth, _ = proto.Payload[proto.Auth](f)
		_ = conn.Close(websocket.StatusNormalClosure, "probe")
	}))
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	c := Config{Identity: identity.Identity{NodeID: "nProbe1", Key: priv}, TLS: &tls.Config{RootCAs: pool},
		Hello: proto.Hello{NodeID: "nProbe1", AgentVersion: "v1.0.0", Platform: proto.PlatformLinux, OS: "linux", Arch: proto.ArchAMD64}}
	if err := Probe(context.Background(), c, proto.GatewayInfo{ID: "hk", URL: "wss" + strings.TrimPrefix(srv.URL, "https") + "/v1/ws"}); err != nil {
		t.Fatal(err)
	}
	if gotAuth.NodeID != "nProbe1" || gotAuth.Nonce != nonce {
		t.Fatalf("auth = %+v, nonce %q", gotAuth, nonce)
	}
	if !proto.VerifyProbeAuth(pub, gotAuth.NodeID, gotAuth.Nonce, gotAuth.Signature) {
		t.Fatal("the probe signature does not verify over proto.ProbeAuthMessage")
	}
	if proto.VerifyAuth(pub, gotAuth) {
		t.Fatal("the probe was signed over the session's message")
	}
}
