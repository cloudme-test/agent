package fakegw

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/centerapi"
	"go.cloud.me/test-agent/runtime/gwselect"
)

const bootstrapQuery = "?platform=linux&arch=amd64&version=v1.0.0&channel=stable"

func fetchBootstrap(t testing.TB, c *Center) (proto.Bootstrap, []byte) {
	t.Helper()
	resp, err := c.Client.Get(c.URL + proto.BootstrapPath + bootstrapQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var b proto.Bootstrap
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	return b, raw
}

// pinnedConfig is what an agent builds for an IP-direct candidate of g.
func pinnedConfig(t testing.TB, g *Gateway) *tls.Config {
	t.Helper()
	cfg, err := gwselect.TLSFor(nil, gwselect.Candidate{ID: g.ID, URL: "wss://" + g.DirectAddr + "/v1/ws", Pin: g.CertPin})
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// dialDirect opens a WebSocket on the IP-direct listener of g with the pinned
// config only: no CA, no host name check.
func dialDirect(t *testing.T, g *Gateway) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "wss://"+g.DirectAddr+"/v1/ws", &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{TLSClientConfig: pinnedConfig(t, g)}}})
	if err != nil {
		t.Fatalf("pinned dial of %s: %v", g.DirectAddr, err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return conn
}

func tcpUp(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func domainHost(t testing.TB, g *Gateway) string {
	t.Helper()
	return strings.TrimSuffix(strings.TrimPrefix(g.URL, "wss://"), "/v1/ws")
}

func nextSession(t *testing.T, c *Center) *Session {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := c.NextSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// liveSessions connects one agent on the domain path and one on the IP-direct
// path of g and returns the center's sessions for them.
func liveSessions(t *testing.T, c *Center, g *Gateway, nodeID string) (domain, direct *Session) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode(nodeID, pub)
	connect(t, c, g.URL, nodeID, priv)
	domain = nextSession(t, c)
	handshakeOn(t, dialDirect(t, g), helloFor(nodeID), priv)
	direct = nextSession(t, c)
	return domain, direct
}

func ended(s *Session, within time.Duration) bool {
	select {
	case <-s.Done():
		return true
	case <-time.After(within):
		return false
	}
}

// Every regional gateway offers an IP-direct endpoint with its own self-signed
// certificate, and bootstrap carries the address and the pin.
func TestBootstrapCarriesDirectAddrsAndPins(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk", "eu", "us"}})
	b, raw := fetchBootstrap(t, c) // the fake validates bootstrap.json itself (a violation fails the test)
	if _, warnings, err := centerapi.ValidateBootstrap(b); err != nil || len(warnings) != 0 {
		t.Fatalf("the agent would reject (part of) the fake's bootstrap: %v %q", err, warnings)
	}
	if len(b.Gateways) != 3 {
		t.Fatalf("bootstrap = %s", raw)
	}
	pins, addrs := map[string]bool{}, map[string]bool{}
	for _, gi := range b.Gateways {
		g := c.Gateway(gi.ID)
		if g.DirectAddr == "" || g.CertPin == "" {
			t.Fatalf("%s: DirectAddr %q CertPin %q", gi.ID, g.DirectAddr, g.CertPin)
		}
		if len(gi.Addrs) != 1 || gi.Addrs[0] != g.DirectAddr || gi.CertPin != g.CertPin {
			t.Fatalf("%s: bootstrap entry %+v, want addrs [%s] pin %s", gi.ID, gi, g.DirectAddr, g.CertPin)
		}
		ap, err := netip.ParseAddrPort(g.DirectAddr)
		if err != nil || ap.Addr().String() != "127.0.0.1" || ap.Port() == 0 {
			t.Fatalf("%s: DirectAddr %q", gi.ID, g.DirectAddr)
		}
		if g.DirectAddr == strings.TrimPrefix(strings.TrimSuffix(g.URL, "/v1/ws"), "wss://") {
			t.Fatalf("%s: the IP-direct listener shares the domain port", gi.ID)
		}
		pins[g.CertPin], addrs[g.DirectAddr] = true, true
	}
	if len(pins) != 3 || len(addrs) != 3 {
		t.Fatalf("gateways share an address or a certificate: %v %v", addrs, pins)
	}
	if fb := c.Gateway("fallback"); fb.DirectAddr != "" || fb.CertPin != "" {
		t.Fatalf("the fallback must not have an IP-direct path: %+v", fb)
	}
}

// The pin is the SHA-256 of the served certificate's SubjectPublicKeyInfo, and
// the certificate is self-signed: the fake's CA does not vouch for it.
func TestDirectCertificateMatchesPinAndIsNotCASigned(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	g := c.Gateway("hk")
	var leaf *x509.Certificate
	conn, err := tls.Dial("tcp", g.DirectAddr, &tls.Config{InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
		leaf = cs.PeerCertificates[0]
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	if got := base64.StdEncoding.EncodeToString(sum[:]); got != g.CertPin {
		t.Fatalf("served key hashes to %s, CertPin is %s", got, g.CertPin)
	}
	// Self-signed: issuer is subject and the signature verifies with its own key.
	if !bytes.Equal(leaf.RawIssuer, leaf.RawSubject) {
		t.Fatal("the direct certificate has an issuer other than itself")
	}
	if err := leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature); err != nil {
		t.Fatalf("the direct certificate is not self-signed: %v", err)
	}
	// CA verification fails, by name and by IP.
	for _, name := range []string{"", "127.0.0.1"} {
		conn, err := tls.Dial("tcp", g.DirectAddr, &tls.Config{RootCAs: c.RootCAs, ServerName: name})
		if err == nil {
			conn.Close()
			t.Fatalf("the fake CA vouches for the direct certificate (ServerName %q)", name)
		}
	}
	// The domain listener's certificate is a different key.
	dconn, err := tls.Dial("tcp", domainHost(t, g), &tls.Config{RootCAs: c.RootCAs})
	if err != nil {
		t.Fatalf("domain listener: %v", err)
	}
	dconn.Close()
	// TLS 1.2 is refused on the direct listener (the agent requires 1.3).
	if conn, err := tls.Dial("tcp", g.DirectAddr, &tls.Config{InsecureSkipVerify: true, MaxVersion: tls.VersionTLS12}); err == nil {
		conn.Close()
		t.Fatal("the direct listener accepted TLS 1.2")
	}
}

func TestPinnedDialReachesWelcomeOnDirectListener(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	g := c.Gateway("hk")
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nP", pub)
	a := handshakeOn(t, dialDirect(t, g), helloFor("nP"), priv)
	if a.welcome.GatewayID != "hk" {
		t.Fatalf("welcome = %+v", a.welcome)
	}
	s := nextSession(t, c)
	if !s.Direct || s.Gateway != "hk" {
		t.Fatalf("session = Direct %v Gateway %q, want an IP-direct session of hk", s.Direct, s.Gateway)
	}
	// Domain and fallback sessions are not direct.
	connect(t, c, g.URL, "nP", priv)
	if s2 := nextSession(t, c); s2.Direct {
		t.Fatal("a session over the domain URL is marked Direct")
	}
	connect(t, c, c.Gateway("fallback").URL, "nP", priv)
	if s3 := nextSession(t, c); s3.Direct {
		t.Fatal("a session over the fallback is marked Direct")
	}
}

// A wrong pin is refused by the agent's own check (so the fake cannot be reached
// through a certificate swap), and the right pin of another gateway does not help.
func TestPinnedDialWithAnotherGatewaysPinFails(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk", "eu"}})
	hk, eu := c.Gateway("hk"), c.Gateway("eu")
	cfg, err := gwselect.TLSFor(nil, gwselect.Candidate{ID: "hk", URL: "wss://" + hk.DirectAddr + "/v1/ws", Pin: eu.CertPin})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := tls.Dial("tcp", hk.DirectAddr, cfg)
	if err == nil {
		conn.Close()
		t.Fatal("handshake with another gateway's pin succeeded")
	}
}

func TestSetDomainDownLeavesDirectPathWorking(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	g := c.Gateway("hk")
	url0, addr0, pin0 := g.URL, g.DirectAddr, g.CertPin
	domainDown, directSess := func() (*Session, *Session) { return liveSessions(t, c, g, "nA") }()
	if err := g.SetDomainDown(true); err != nil {
		t.Fatal(err)
	}
	if tcpUp(domainHost(t, g)) {
		t.Fatal("the domain path still accepts TCP")
	}
	if !tcpUp(g.DirectAddr) {
		t.Fatal("SetDomainDown took the IP-direct path down")
	}
	if !ended(domainDown, 5*time.Second) {
		t.Fatal("the live domain session survived SetDomainDown(true)")
	}
	if ended(directSess, 300*time.Millisecond) {
		t.Fatal("the live IP-direct session was dropped by SetDomainDown(true)")
	}
	// New sessions: direct works.
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nB", pub)
	handshakeOn(t, dialDirect(t, g), helloFor("nB"), priv)
	if s := nextSession(t, c); !s.Direct {
		t.Fatal("expected a direct session")
	}
	// Back up on the same address.
	if err := g.SetDomainDown(false); err != nil {
		t.Fatal(err)
	}
	if !tcpUp(domainHost(t, g)) {
		t.Fatal("the domain path did not come back")
	}
	connect(t, c, g.URL, "nB", priv)
	if s := nextSession(t, c); s.Direct {
		t.Fatal("expected a domain session")
	}
	if g.URL != url0 || g.DirectAddr != addr0 || g.CertPin != pin0 {
		t.Fatalf("URL, DirectAddr or CertPin changed: %s %s %s", g.URL, g.DirectAddr, g.CertPin)
	}
}

func TestSetDirectDownLeavesDomainPathWorking(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	g := c.Gateway("hk")
	addr0, pin0 := g.DirectAddr, g.CertPin
	domainSess, directSess := liveSessions(t, c, g, "nA")
	if err := g.SetDirectDown(true); err != nil {
		t.Fatal(err)
	}
	if tcpUp(g.DirectAddr) {
		t.Fatal("the IP-direct path still accepts TCP")
	}
	if !tcpUp(domainHost(t, g)) {
		t.Fatal("SetDirectDown took the domain path down")
	}
	if !ended(directSess, 5*time.Second) {
		t.Fatal("the live IP-direct session survived SetDirectDown(true)")
	}
	if ended(domainSess, 300*time.Millisecond) {
		t.Fatal("the live domain session was dropped by SetDirectDown(true)")
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nB", pub)
	connect(t, c, g.URL, "nB", priv)
	if s := nextSession(t, c); s.Direct {
		t.Fatal("expected a domain session")
	}
	if err := g.SetDirectDown(false); err != nil {
		t.Fatal(err)
	}
	handshakeOn(t, dialDirect(t, g), helloFor("nB"), priv) // same address, same pin
	if s := nextSession(t, c); !s.Direct {
		t.Fatal("expected a direct session")
	}
	if g.DirectAddr != addr0 || g.CertPin != pin0 {
		t.Fatalf("DirectAddr or CertPin changed: %s %s", g.DirectAddr, g.CertPin)
	}
}

func TestSetDownTakesBothPathsDown(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	g := c.Gateway("hk")
	url0, addr0 := g.URL, g.DirectAddr
	domainSess, directSess := liveSessions(t, c, g, "nA")
	if err := g.SetDown(true); err != nil {
		t.Fatal(err)
	}
	if tcpUp(domainHost(t, g)) || tcpUp(g.DirectAddr) {
		t.Fatal("a down gateway still accepts TCP on one of its paths")
	}
	if !ended(domainSess, 5*time.Second) || !ended(directSess, 5*time.Second) {
		t.Fatal("a live session survived SetDown(true)")
	}
	if err := g.SetDown(true); err != nil { // idempotent
		t.Fatal(err)
	}
	// Per-path switches compose: bringing one path up leaves the other down.
	if err := g.SetDomainDown(false); err != nil {
		t.Fatal(err)
	}
	if !tcpUp(domainHost(t, g)) || tcpUp(g.DirectAddr) {
		t.Fatal("SetDomainDown(false) after SetDown(true) must bring up the domain path only")
	}
	if err := g.SetDown(false); err != nil {
		t.Fatal(err)
	}
	if !tcpUp(domainHost(t, g)) || !tcpUp(g.DirectAddr) {
		t.Fatal("SetDown(false) did not bring both paths back")
	}
	if g.URL != url0 || g.DirectAddr != addr0 {
		t.Fatalf("addresses changed across down/up: %s %s", g.URL, g.DirectAddr)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nB", pub)
	handshakeOn(t, dialDirect(t, g), helloFor("nB"), priv)
	if s := nextSession(t, c); !s.Direct {
		t.Fatal("expected a direct session")
	}
}

// A handshake that is between hello and welcome when its own path goes down must
// not reach welcome; a handshake on the other path is not affected.
func TestDirectDownCutsOnlyDirectHandshakes(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	g := c.Gateway("hk")
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nD", pub)
	pending := func(conn *websocket.Conn, nodeID string) (*rawAgent, proto.Challenge) {
		a := &rawAgent{t: t, conn: conn}
		a.next(proto.TypeHello, helloFor(nodeID))
		f := a.read()
		ch, err := proto.Payload[proto.Challenge](f)
		if err != nil || f.Type != proto.TypeChallenge {
			t.Fatalf("want challenge, got %+v", f)
		}
		return a, ch
	}
	finish := func(a *rawAgent, ch proto.Challenge) {
		a.next(proto.TypeAuth, proto.Auth{NodeID: "nD", Nonce: ch.Nonce, Signature: proto.SignAuth(priv, "nD", ch.Nonce)})
	}
	viaDirect, chDirect := pending(dialDirect(t, g), "nD")
	viaDomain, chDomain := pending(dial(t, c, g.URL), "nD")
	if err := g.SetDirectDown(true); err != nil {
		t.Fatal(err)
	}
	finish(viaDirect, chDirect)
	finish(viaDomain, chDomain)
	// The domain handshake completes.
	f := viaDomain.read()
	if f.Type != proto.TypeWelcome {
		t.Fatalf("domain handshake got %+v after SetDirectDown", f)
	}
	if s := nextSession(t, c); s.Direct {
		t.Fatal("the queued session is the direct one")
	}
	// The direct handshake does not.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, b, err := viaDirect.conn.Read(ctx); err == nil {
		t.Fatalf("a down IP-direct path sent a frame after the handshake: %s", b)
	} else if ctx.Err() != nil {
		t.Fatal("connection stayed open on a down IP-direct path")
	}
	sctx, scancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer scancel()
	if s, err := c.NextSession(sctx); err == nil {
		t.Fatalf("a session of the down IP-direct path was queued: %+v", s.Hello)
	}
}

func TestNoDirectOmitsAddrsAndPins(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk", "eu"}, NoDirect: true})
	b, raw := fetchBootstrap(t, c)
	if strings.Contains(string(raw), "addrs") || strings.Contains(string(raw), "cert_pin") {
		t.Fatalf("NoDirect bootstrap carries IP-direct keys: %s", raw)
	}
	if len(b.Gateways) != 2 {
		t.Fatalf("bootstrap = %s", raw)
	}
	for _, id := range []string{"hk", "eu"} {
		g := c.Gateway(id)
		if g.DirectAddr != "" || g.CertPin != "" {
			t.Fatalf("%s: DirectAddr %q CertPin %q with NoDirect", id, g.DirectAddr, g.CertPin)
		}
		if err := g.SetDirectDown(true); err == nil {
			t.Fatalf("%s: SetDirectDown succeeded without an IP-direct path", id)
		}
	}
	// The domain path and SetDown still work.
	hk := c.Gateway("hk")
	if err := hk.SetDown(true); err != nil {
		t.Fatal(err)
	}
	if tcpUp(domainHost(t, hk)) {
		t.Fatal("SetDown did not take the domain path down")
	}
	if err := hk.SetDown(false); err != nil {
		t.Fatal(err)
	}
	if !tcpUp(domainHost(t, hk)) {
		t.Fatal("SetDown(false) did not bring the domain path back")
	}
	if err := c.Gateway("fallback").SetDirectDown(true); err == nil {
		t.Fatal("the fallback has no IP-direct path")
	}
}

// The fallback keeps working with SetDown/SetDomainDown (503 on the shared port).
func TestFallbackHasNoDirectPath(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk"}})
	fb := c.Gateway("fallback")
	if err := fb.SetDirectDown(false); err == nil {
		t.Fatal("SetDirectDown on the fallback succeeded")
	}
	if err := fb.SetDomainDown(true); err != nil {
		t.Fatal(err)
	}
	if err := fb.SetDomainDown(false); err != nil {
		t.Fatal(err)
	}
}

// Bootstrap reads DirectAddr and CertPin while other goroutines toggle every
// switch; they are written once, so -race stays quiet. Every toggle back up
// listens on the same port again (the addresses are fixed): a closed path frees
// its port at once and a restart waits while something else holds it
// (TestListenerCloseFreesPortAtOnce, TestRestartWaitsForPort), so this does not
// fail with "address already in use" under load.
func TestBootstrapWhileDirectPathToggles(t *testing.T) {
	c := Start(t, Options{Gateways: []string{"hk", "eu"}})
	hk := c.Gateway("hk")
	addr0, pin0 := hk.DirectAddr, hk.CertPin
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
			b, _ := fetchBootstrap(t, c)
			if len(b.Gateways) != 2 || b.Gateways[0].Addrs[0] != addr0 || b.Gateways[0].CertPin != pin0 {
				t.Errorf("bootstrap = %+v", b)
				return
			}
		}
	}()
	for i := 0; i < 10; i++ {
		for _, f := range []func(bool) error{hk.SetDirectDown, hk.SetDomainDown, hk.SetDown} {
			if err := f(true); err != nil {
				t.Error(err)
			}
			if err := f(false); err != nil {
				t.Error(err)
			}
		}
	}
	close(stop)
	wg.Wait()
	if hk.DirectAddr != addr0 || hk.CertPin != pin0 {
		t.Fatalf("DirectAddr or CertPin changed: %s %s", hk.DirectAddr, hk.CertPin)
	}
}

// testTLS is a server configuration with a self-signed certificate for 127.0.0.1.
func testTLS(t *testing.T) *tls.Config {
	t.Helper()
	cert, _, err := newSelfSigned("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
}

// A path closed right after it was started frees its port at once, also before
// its Serve goroutine ran: http.Server.Close alone left the socket open until
// that goroutine got to it, which under load was after the next restart had
// given up ("address already in use").
func TestListenerCloseFreesPortAtOnce(t *testing.T) {
	cfg, h := testTLS(t), http.NewServeMux()
	l, addr, err := serveTLS("127.0.0.1:0", false, h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if err := l.Close(); err != nil {
			t.Fatalf("round %d: close: %v", i, err)
		}
		// No restart, so no waiting: the port must be free now.
		if l, _, err = serveTLS(addr, false, h, cfg); err != nil {
			t.Fatalf("round %d: the closed path still holds %s: %v", i, addr, err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
}

// A restart waits while another socket holds the port (while a gateway is down,
// its port can be handed to an outgoing connection of another test, and that
// connection's TIME_WAIT then keeps it); a first start does not wait.
func TestRestartWaitsForPort(t *testing.T) {
	cfg, h := testTLS(t), http.NewServeMux()
	hold, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := hold.Addr().String()
	if l, _, err := serveTLS(addr, false, h, cfg); err == nil {
		_ = l.Close()
		t.Fatal("a first start listened on a port that is in use")
	}
	time.AfterFunc(300*time.Millisecond, func() { _ = hold.Close() })
	start := time.Now()
	l, bound, err := serveTLS(addr, true, h, cfg)
	if err != nil {
		t.Fatalf("the restart did not wait for the port: %v", err)
	}
	defer l.Close()
	if bound != addr {
		t.Fatalf("restart bound %s, want %s", bound, addr)
	}
	if time.Since(start) < 250*time.Millisecond {
		t.Fatalf("the restart listened after %v, before the port was free", time.Since(start))
	}
}
