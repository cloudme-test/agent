package gwprobe_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/gwprobe"
	"go.cloud.me/test-agent/runtime/identity"
)

const nodeID = "nProbe1"

type env struct {
	c   *fakegw.Center
	cfg gwprobe.Config
}

// newEnv starts a fake center with the given gateways and a registered node.
// The hello is what a session would use: it carries buffered_tasks and a
// last_upgrade report, and has no protocol version, channel or capabilities
// set, so that the test also proves Probe's hello normalisation (the fake
// records a violation for each of those it would have to refuse).
func newEnv(t *testing.T, gateways ...string) *env {
	t.Helper()
	c := fakegw.Start(t, fakegw.Options{Gateways: gateways})
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode(nodeID, pub)
	return &env{c: c, cfg: gwprobe.Config{
		Identity:  identity.Identity{NodeID: nodeID, Key: priv},
		TLS:       &tls.Config{RootCAs: c.RootCAs},
		UserAgent: "CloudMeTest-Agent/test",
		Hello: proto.Hello{NodeID: nodeID, AgentVersion: "v1.0.0", Platform: proto.PlatformLinux, OS: "linux",
			Arch: proto.ArchAMD64, MemTotalMB: 1, BufferedTasks: []string{"t1", "t2"},
			LastUpgrade: &proto.UpgradeReport{FromVersion: "v1.0.0", ToVersion: "v1.1.0", Outcome: proto.UpgradeFailed,
				Reason: "bad_signature", AtUnixMs: 1}},
	}}
}

// info is the bootstrap entry of g.
func info(g *fakegw.Gateway) proto.GatewayInfo {
	return proto.GatewayInfo{ID: g.ID, URL: g.URL, Region: g.ID, Addrs: []string{g.DirectAddr}, CertPin: g.CertPin}
}

func probeIn(t *testing.T, e *env, g proto.GatewayInfo) (time.Duration, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start := time.Now()
	err := gwprobe.Probe(ctx, e.cfg, g)
	return time.Since(start), err
}

// A probe succeeds over the gateway's IP-direct listener, which the agent
// tries first; the gateway records it for this node, and the fake has no
// complaint about the frames (Start fails the test on any violation): hello
// without buffered_tasks and last_upgrade, Seq 1 and 2, the auth signed over
// the probe message, nothing after auth.
func TestProbeIsRecorded(t *testing.T) {
	e := newEnv(t, "hk", "eu")
	hk := e.c.Gateway("hk")
	if _, err := probeIn(t, e, info(hk)); err != nil {
		t.Fatal(err)
	}
	ps := hk.Probes()
	if len(ps) != 1 || ps[0].NodeID != nodeID || !ps[0].Direct {
		t.Fatalf("hk probes = %+v, want one IP-direct probe of %s", ps, nodeID)
	}
	if n := len(e.c.Gateway("eu").Probes()); n != 0 {
		t.Fatalf("eu recorded %d probes", n)
	}
	if n := hk.Handshakes(); n != 0 {
		t.Fatalf("Handshakes = %d: a probe is not a session", n)
	}
}

// The probe endpoint is down (HTTP 503): the IP-direct attempt gets that 503,
// which is the gateway's own answer and final (the domain is never tried), so
// the probe fails; once the endpoint is back the next probe succeeds.
func TestProbeEndpointDownIsAnError(t *testing.T) {
	e := newEnv(t, "hk")
	hk := e.c.Gateway("hk")
	hk.SetProbeDown(true)
	if _, err := probeIn(t, e, info(hk)); err == nil {
		t.Fatal("probe of a gateway whose probe endpoint is down succeeded")
	}
	if n := len(hk.Probes()); n != 0 {
		t.Fatalf("%d probes recorded", n)
	}
	hk.SetProbeDown(false)
	if _, err := probeIn(t, e, info(hk)); err != nil {
		t.Fatalf("probe after the endpoint came back: %v", err)
	}
}

// An identity whose key is not the registered one is refused by the gateway
// (auth_failed): the probe returns an error and nothing is recorded.
func TestProbeWithWrongKeyIsRefused(t *testing.T) {
	e := newEnv(t, "hk")
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	e.cfg.Identity.Key = other
	hk := e.c.Gateway("hk")
	_, err := probeIn(t, e, info(hk))
	if err == nil || !strings.Contains(err.Error(), string(proto.CodeAuthFailed)) {
		t.Fatalf("err = %v, want the gateway's auth_failed error", err)
	}
	if n := len(hk.Probes()); n != 0 {
		t.Fatalf("%d probes recorded for a bad signature", n)
	}
}

// The IP-direct path is blocked (port 8443 filtered): the probe is made once
// more over the gateway's domain URL and recorded as such.
func TestProbeFallsBackToTheDomain(t *testing.T) {
	e := newEnv(t, "hk")
	hk := e.c.Gateway("hk")
	if err := hk.SetDirectDown(true); err != nil {
		t.Fatal(err)
	}
	if _, err := probeIn(t, e, info(hk)); err != nil {
		t.Fatal(err)
	}
	if ps := hk.Probes(); len(ps) != 1 || ps[0].Direct {
		t.Fatalf("probes = %+v, want one probe over the domain", ps)
	}
}

// quietTLSServer is a TLS test server whose handshake errors (a client that
// refuses its certificate) are not logged.
func quietTLSServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

// pinOf is the certificate pin (the format of GatewayInfo.CertPin) of the
// certificate of srv: base64 of the SHA-256 of its SubjectPublicKeyInfo.
func pinOf(srv *httptest.Server) string {
	sum := sha256.Sum256(srv.Certificate().RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:])
}

// On the IP-direct path any HTTP response ends the probe of that gateway, a
// refusal of the upgrade included (503, 404, 429, a redirect). The pinned TLS
// proves that the answer came from the gateway process itself, so the domain,
// which works here, is not tried: it would reach the same gateway.
func TestProbeHTTPRefusalOnIPDirectEndsTheProbe(t *testing.T) {
	e := newEnv(t, "hk")
	hk := e.c.Gateway("hk")
	domain, err := url.Parse(hk.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []int{http.StatusServiceUnavailable, http.StatusNotFound, http.StatusTooManyRequests, http.StatusFound} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			var hits atomic.Int32
			srv := quietTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if code == http.StatusFound {
					http.Redirect(w, r, "https://"+domain.Host+proto.RTTProbePath, code)
					return
				}
				http.Error(w, "refused", code)
			}))
			// The refusing server is the gateway's IP-direct address, with the pin of
			// its own certificate: the refusal comes over a verified connection.
			g := info(hk)
			g.Addrs = []string{srv.Listener.Addr().String()}
			g.CertPin = pinOf(srv)
			_, err := probeIn(t, e, g)
			if err == nil || !strings.Contains(err.Error(), fmt.Sprint("HTTP ", code)) {
				t.Fatalf("err = %v, want the IP-direct listener's HTTP %d", err, code)
			}
			if n := hits.Load(); n != 1 {
				t.Fatalf("the IP-direct listener got %d requests, want 1", n)
			}
			if ps := hk.Probes(); len(ps) != 0 {
				t.Fatalf("probes = %+v: the domain was tried after an HTTP answer", ps)
			}
		})
	}
}

// A TLS failure on the IP-direct path (the certificate does not match the pin)
// is no HTTP response: the probe falls back to the domain, and nothing, not
// even the request line, was sent to the server that failed the pin.
func TestProbeTLSFailureOnIPDirectFallsBackToTheDomain(t *testing.T) {
	e := newEnv(t, "hk")
	hk := e.c.Gateway("hk")
	var hits atomic.Int32
	srv := quietTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
	}))
	g := info(hk)
	g.Addrs = []string{srv.Listener.Addr().String()} // g.CertPin is the gateway's, not the server's
	if g.CertPin == pinOf(srv) {
		t.Fatal("the test server has the gateway's pin")
	}
	if _, err := probeIn(t, e, g); err != nil {
		t.Fatal(err)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the server whose certificate does not match the pin got %d HTTP requests", n)
	}
	if ps := hk.Probes(); len(ps) != 1 || ps[0].Direct {
		t.Fatalf("probes = %+v, want one probe over the domain", ps)
	}
}

// IP-direct addresses are used only with a usable pin: without a pin, with a
// malformed pin, with a pin that does not match, or without addresses, nothing
// goes over IP-direct (and nothing is ever sent unverified); with the domain
// blocked too, the probe fails and nothing is recorded. An unparsable address
// is skipped like gwselect.Rank skips it, and the next one is used.
func TestProbeIPDirectNeedsAUsablePin(t *testing.T) {
	e := newEnv(t, "hk")
	hk := e.c.Gateway("hk")
	if err := hk.SetDomainDown(true); err != nil {
		t.Fatal(err)
	}
	good := info(hk)
	wrong := good
	wrong.CertPin = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	noPin := good
	noPin.CertPin = ""
	badPin := good
	badPin.CertPin = "not a pin"
	noAddr := good
	noAddr.Addrs = nil
	for name, g := range map[string]proto.GatewayInfo{"wrong pin": wrong, "no pin": noPin, "malformed pin": badPin, "no address": noAddr} {
		if _, err := probeIn(t, e, g); err == nil {
			t.Fatalf("%s: probe succeeded", name)
		}
	}
	if n := len(hk.Probes()); n != 0 {
		t.Fatalf("%d probes recorded without a verified path", n)
	}
	skip := good
	skip.Addrs = []string{"not an address", hk.DirectAddr}
	if _, err := probeIn(t, e, skip); err != nil {
		t.Fatalf("probe with an unparsable first address: %v", err)
	}
	if ps := hk.Probes(); len(ps) != 1 || !ps[0].Direct {
		t.Fatalf("probes = %+v, want one IP-direct probe", ps)
	}
}

// Both paths down: an error comes back at once (connection refused), not after
// the timeout.
func TestProbeBothPathsDown(t *testing.T) {
	e := newEnv(t, "hk")
	hk := e.c.Gateway("hk")
	if err := hk.SetDown(true); err != nil {
		t.Fatal(err)
	}
	e.cfg.Timeout = 5 * time.Second
	d, err := probeIn(t, e, info(hk))
	if err == nil {
		t.Fatal("probe of a gateway that is down succeeded")
	}
	if d > 3*time.Second {
		t.Fatalf("took %v with both paths refusing connections", d)
	}
}

// blackhole accepts TCP connections and never answers, like a path whose
// packets are dropped after the handshake.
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

// The whole probe never takes longer than Timeout, every attempt included, and
// a path whose packets are dropped does not use up the budget of the next one.
func TestProbeTimeoutCoversEveryAttempt(t *testing.T) {
	e := newEnv(t, "hk")
	hk := e.c.Gateway("hk")
	hole := blackhole(t)

	// Nothing else to try: the error comes back after about Timeout.
	e.cfg.Timeout = 400 * time.Millisecond
	noDirect := proto.GatewayInfo{ID: "hk", URL: "wss://" + hole + "/v1/ws", Region: "hk"}
	d, err := probeIn(t, e, noDirect)
	if err == nil || d > 3*time.Second {
		t.Fatalf("hanging domain without IP-direct: err %v after %v, want an error after about 400ms", err, d)
	}

	// A hanging IP-direct address, a good domain: the address gets its share
	// (half), the domain the rest, and the probe succeeds within Timeout.
	e.cfg.Timeout = 4 * time.Second
	hanging := info(hk)
	hanging.Addrs = []string{hole}
	d, err = probeIn(t, e, hanging)
	if err != nil {
		t.Fatalf("hanging IP-direct address, good domain: %v", err)
	}
	if d > e.cfg.Timeout {
		t.Fatalf("took %v, more than the Timeout of %v", d, e.cfg.Timeout)
	}
	if ps := hk.Probes(); len(ps) != 1 || ps[0].Direct {
		t.Fatalf("probes = %+v, want one probe over the domain", ps)
	}

	// A hanging first address, a good second one: the second one is used.
	two := info(hk)
	two.Addrs = []string{hole, hk.DirectAddr}
	d, err = probeIn(t, e, two)
	if err != nil || d > e.cfg.Timeout {
		t.Fatalf("hanging first address, good second one: %v after %v", err, d)
	}
	if ps := hk.Probes(); len(ps) != 2 || !ps[1].Direct {
		t.Fatalf("probes = %+v, want an IP-direct probe last", ps)
	}
}

func TestProbeStopsWithContext(t *testing.T) {
	e := newEnv(t, "hk")
	hole := blackhole(t)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(150 * time.Millisecond); cancel() }()
	start := time.Now()
	err := gwprobe.Probe(ctx, e.cfg, proto.GatewayInfo{ID: "hk", URL: "wss://" + hole + "/v1/ws", Region: "hk"})
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("err %v after %v, want an error right after the cancel", err, time.Since(start))
	}
}

func TestProbeRejectsBadInput(t *testing.T) {
	e := newEnv(t, "hk")
	hk := e.c.Gateway("hk")

	noKey := *e
	noKey.cfg.Identity.Key = nil
	if _, err := probeIn(t, &noKey, info(hk)); err == nil {
		t.Fatal("probe without a private key succeeded")
	}
	for _, u := range []string{"", "not a url", "https://gw.example/v1/ws", "wss:///v1/ws"} {
		g := info(hk)
		g.URL = u
		if _, err := probeIn(t, e, g); err == nil {
			t.Fatalf("probe of URL %q succeeded", u)
		}
	}
	// A hello that would be refused by every gateway (16 KiB or more) is not sent.
	big := *e
	big.cfg.Hello.CPUModel = strings.Repeat("x", 20<<10)
	if _, err := probeIn(t, &big, info(hk)); err == nil {
		t.Fatal("probe with an oversized hello succeeded")
	}
	if n := len(hk.Probes()); n != 0 {
		t.Fatalf("%d probes recorded", n)
	}
}

// Probe does not modify the Config it was given (the agent reuses its hello).
func TestProbeLeavesTheConfigAlone(t *testing.T) {
	e := newEnv(t, "hk")
	if _, err := probeIn(t, e, info(e.c.Gateway("hk"))); err != nil {
		t.Fatal(err)
	}
	h := e.cfg.Hello
	if len(h.BufferedTasks) != 2 || h.LastUpgrade == nil || h.Channel != "" || h.Capabilities != nil || h.ProtocolVersion != 0 {
		t.Fatalf("the caller's hello was modified: %+v", h)
	}
}

// The probe signs only a challenge of the gateway it probes (the gateway ID the
// nonce names, proto.ParseNonce). Here the entry says eu but the addresses lead
// to hk, as a compromised gateway relaying another one's challenge would look:
// nothing is signed and hk records no probe.
func TestProbeSignsOnlyTheProbedGatewaysChallenge(t *testing.T) {
	e := newEnv(t, "hk", "eu")
	hk := e.c.Gateway("hk")
	g := info(hk)
	g.ID = "eu"
	if _, err := probeIn(t, e, g); err == nil {
		t.Fatal("the probe signed a challenge that names another gateway")
	}
	if ps := hk.Probes(); len(ps) != 0 {
		t.Fatalf("hk recorded %d probes", len(ps))
	}
}

// v1.4.1: the center serves a gateway's IP-direct addresses IPv6 first. For a
// node whose IPv6 is blackholed, the probe of a dual-stack gateway (sg: IPv6,
// IPv4, then the domain) spends the IPv6 attempt's share of the timeout (a
// third), then reaches the gateway over IPv4, still well within the timeout.
// The gateway measures the RTT itself, from writing the challenge, which only
// happens on the connection that works: the server module's gateway test
// TestRealAgentProbeIPv6First checks that the RTT it records leaves the wait
// out. Nothing is sent over the dead path. With a working IPv6 the probe goes
// over it at once.
func TestProbeIPv6FirstWithABlackholedIPv6(t *testing.T) {
	e := newEnv(t, "sg")
	sg := e.c.Gateway("sg")
	hole := blackhole(t) // stands for the IPv6 address: the agent treats both families alike
	e.cfg.Timeout = 3 * time.Second
	g := info(sg)
	g.Addrs = []string{hole, sg.DirectAddr}
	d, err := probeIn(t, e, g)
	if err != nil {
		t.Fatalf("blackholed first address: %v", err)
	}
	share := e.cfg.Timeout / 3
	if d < share-100*time.Millisecond || d > share+time.Second {
		t.Fatalf("took %v; want about the first address's share, %v", d, share)
	}
	if ps := sg.Probes(); len(ps) != 1 || !ps[0].Direct {
		t.Fatalf("probes = %+v, want one over the second IP-direct address", ps)
	}

	g.Addrs = []string{sg.DirectAddr, hole} // the first address works: no wait
	if d, err = probeIn(t, e, g); err != nil || d > share/2 {
		t.Fatalf("working first address: %v after %v", err, d)
	}
	if ps := sg.Probes(); len(ps) != 2 || !ps[1].Direct {
		t.Fatalf("probes = %+v", ps)
	}
}
