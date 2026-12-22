package gwselect

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

// pinOf is the certificate pin of cert: base64 (standard, padded) of the
// SHA-256 of its SubjectPublicKeyInfo.
func pinOf(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:])
}

func randomPin(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// selfSigned makes a fresh self-signed ECDSA P-256 certificate. Every server of
// these tests gets its own key (httptest's built-in certificate is shared by all
// its servers, which would make "another server's pin" equal to the right pin).
func selfSigned(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "gateway"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// directServer is a loopback TLS server with its own self-signed certificate (no
// CA the client knows about) that records the SNI of every ClientHello.
type directServer struct {
	*httptest.Server
	addr string
	pin  string
	mu   sync.Mutex
	snis []string
}

func (d *directServer) serverNames() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.snis...)
}

func newDirectServer(t *testing.T, tlsCfg *tls.Config) *directServer {
	t.Helper()
	d := &directServer{}
	d.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	if tlsCfg == nil {
		tlsCfg = &tls.Config{}
	}
	tlsCfg.Certificates = []tls.Certificate{selfSigned(t)}
	tlsCfg.GetConfigForClient = func(chi *tls.ClientHelloInfo) (*tls.Config, error) {
		d.mu.Lock()
		d.snis = append(d.snis, chi.ServerName)
		d.mu.Unlock()
		return nil, nil
	}
	d.Server.TLS = tlsCfg
	d.Server.StartTLS()
	t.Cleanup(d.Server.Close)
	d.addr = d.Listener.Addr().String()
	d.pin = pinOf(d.Certificate())
	return d
}

func (d *directServer) candidate(pin string) Candidate {
	return Candidate{ID: "hk", URL: "wss://" + d.addr + "/v1/ws", Pin: pin}
}

func TestParsePin(t *testing.T) {
	good := base64.StdEncoding.EncodeToString(make([]byte, 32))
	if b, err := ParsePin(good); err != nil || len(b) != 32 {
		t.Fatalf("good pin: %v %v", b, err)
	}
	for name, pin := range map[string]string{
		"empty":         "",
		"not base64":    "not base64!",
		"31 bytes":      base64.StdEncoding.EncodeToString(make([]byte, 31)),
		"33 bytes":      base64.StdEncoding.EncodeToString(make([]byte, 33)),
		"no padding":    strings.TrimSuffix(good, "="),
		"url-safe":      base64.URLEncoding.EncodeToString([]byte(strings.Repeat("\xfb\xff", 16))),
		"raw url-safe":  base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("\xfb\xff", 16))),
		"newline":       good[:10] + "\n" + good[10:],
		"hex":           strings.Repeat("ab", 32),
		"trailing bits": good[:42] + "B=",
	} {
		if b, err := ParsePin(pin); err == nil || b != nil {
			t.Errorf("%s: accepted (%v)", name, b)
		}
	}
}

func TestParseDirectAddr(t *testing.T) {
	for _, a := range []string{"203.0.113.7:8443", "[2001:db8::1]:8443", "127.0.0.1:1", "[::1]:65535"} {
		if _, err := ParseDirectAddr(a); err != nil {
			t.Errorf("%q rejected: %v", a, err)
		}
	}
	for _, a := range []string{"", "203.0.113.7", "203.0.113.7:0", "203.0.113.7:65536", "2001:db8::1:8443", "[2001:db8::1]",
		"gw-hk.cloud.me:8443", ":8443", "[fe80::1%eth0]:8443", "203.0.113.7:8443/v1/ws", " 203.0.113.7:8443", "203.0.113.7:8443\n"} {
		if _, err := ParseDirectAddr(a); err == nil {
			t.Errorf("%q accepted", a)
		}
	}
}

func TestTLSForDomainAndFallbackReturnBase(t *testing.T) {
	base := &tls.Config{ServerName: "gw-hk.cloud.me", MinVersion: tls.VersionTLS12}
	for _, c := range []Candidate{
		{ID: "hk", URL: "wss://gw-hk.cloud.me/v1/ws"},
		{ID: "fallback", URL: "wss://agent.cloud.me/v1/ws", Fallback: true},
	} {
		got, err := TLSFor(base, c)
		if err != nil || got != base {
			t.Fatalf("%s: got %p %v, want base %p", c.ID, got, err, base)
		}
		if got.InsecureSkipVerify || got.VerifyConnection != nil {
			t.Fatalf("%s: domain config must verify normally: %+v", c.ID, got)
		}
	}
	got, err := TLSFor(nil, Candidate{ID: "hk", URL: "wss://gw-hk.cloud.me/v1/ws"})
	if err != nil || got == nil || got.InsecureSkipVerify {
		t.Fatalf("nil base: %+v %v", got, err)
	}
}

func TestTLSForPinnedConfigShape(t *testing.T) {
	pool := x509.NewCertPool()
	base := &tls.Config{ServerName: "gw-hk.cloud.me", RootCAs: pool, MinVersion: tls.VersionTLS12,
		VerifyPeerCertificate: func([][]byte, [][]*x509.Certificate) error { return errors.New("caller hook") },
		// ECH would put an outer SNI on the wire and a client certificate would
		// identify the node: neither belongs on the IP-direct path.
		EncryptedClientHelloConfigList: []byte{1, 2, 3},
		Certificates:                   []tls.Certificate{{Certificate: [][]byte{{1}}}},
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return &tls.Certificate{}, nil
		}}
	pin := base64.StdEncoding.EncodeToString(make([]byte, 32))
	got, err := TLSFor(base, Candidate{ID: "hk", URL: "wss://203.0.113.7:8443/v1/ws", Pin: pin})
	if err != nil {
		t.Fatal(err)
	}
	if got == base {
		t.Fatal("the pinned config must be a clone")
	}
	if !got.InsecureSkipVerify || got.ServerName != "" || got.MinVersion != tls.VersionTLS13 ||
		got.VerifyConnection == nil || got.VerifyPeerCertificate != nil {
		t.Fatalf("pinned config = %+v", got)
	}
	if got.EncryptedClientHelloConfigList != nil || got.Certificates != nil || got.GetClientCertificate != nil {
		t.Fatalf("pinned config keeps ECH or a client identity: ech=%v certs=%d getcert=%v",
			got.EncryptedClientHelloConfigList, len(got.Certificates), got.GetClientCertificate != nil)
	}
	// base is untouched.
	if base.InsecureSkipVerify || base.ServerName != "gw-hk.cloud.me" || base.MinVersion != tls.VersionTLS12 ||
		base.VerifyConnection != nil || base.VerifyPeerCertificate == nil ||
		len(base.EncryptedClientHelloConfigList) != 3 || len(base.Certificates) != 1 || base.GetClientCertificate == nil {
		t.Fatalf("base was modified: %+v", base)
	}
	// nil base works too.
	if got, err := TLSFor(nil, Candidate{ID: "hk", URL: "wss://203.0.113.7:8443/v1/ws", Pin: pin}); err != nil || got.VerifyConnection == nil {
		t.Fatalf("nil base, pinned: %+v %v", got, err)
	}
}

// An unusable pin never yields a config: no fall-back to unverified TLS.
func TestTLSForRejectsMalformedPin(t *testing.T) {
	good := base64.StdEncoding.EncodeToString(make([]byte, 32))
	for name, pin := range map[string]string{
		"not base64": "not base64!",
		"short":      base64.StdEncoding.EncodeToString(make([]byte, 31)),
		"long":       base64.StdEncoding.EncodeToString(make([]byte, 33)),
		"unpadded":   strings.TrimSuffix(good, "="),
		"whitespace": " " + good,
	} {
		cfg, err := TLSFor(&tls.Config{}, Candidate{ID: "hk", URL: "wss://203.0.113.7:8443/v1/ws", Pin: pin})
		if err == nil || cfg != nil {
			t.Errorf("%s: TLSFor = %+v, %v", name, cfg, err)
		}
	}
}

// An empty pin marks a domain or fallback candidate: it keeps full certificate
// verification (system roots, host name). It must never be treated as pinned
// and never as "skip verification".
func TestEmptyPinNeverMeansUnverified(t *testing.T) {
	srv := newDirectServer(t, nil)
	cfg, err := TLSFor(nil, srv.candidate(""))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.InsecureSkipVerify || cfg.VerifyConnection != nil {
		t.Fatalf("empty pin produced a lenient config: %+v", cfg)
	}
	conn, err := tls.Dial("tcp", srv.addr, cfg)
	if err == nil {
		conn.Close()
		t.Fatal("self-signed certificate accepted without a pin")
	}
	if _, err := ParsePin(""); err == nil {
		t.Fatal("ParsePin accepted an empty pin")
	}
}

func TestPinnedHandshakeWithRightPin(t *testing.T) {
	srv := newDirectServer(t, nil)
	cfg, err := TLSFor(nil, srv.candidate(srv.pin))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := tls.Dial("tcp", srv.addr, cfg)
	if err != nil {
		t.Fatalf("handshake with the right pin: %v", err)
	}
	if v := conn.ConnectionState().Version; v != tls.VersionTLS13 {
		t.Errorf("negotiated %x, want TLS 1.3", v)
	}
	conn.Close()

	// The same config through an HTTP transport (what a WebSocket dial uses): the
	// transport fills ServerName with the IP literal, which still sends no SNI.
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}, Timeout: 5 * time.Second}
	defer hc.CloseIdleConnections()
	resp, err := hc.Get("https://" + srv.addr + "/v1/ws")
	if err != nil {
		t.Fatalf("HTTP over the pinned config: %v", err)
	}
	resp.Body.Close()

	names := srv.serverNames()
	if len(names) == 0 {
		t.Fatal("server saw no ClientHello")
	}
	for _, n := range names {
		if n != "" {
			t.Errorf("client sent SNI %q on the IP-direct path", n)
		}
	}
}

func TestPinnedHandshakeWithWrongPinIsRefused(t *testing.T) {
	srv := newDirectServer(t, nil)
	// Another server's key is a wrong pin that is well formed.
	other := newDirectServer(t, nil)
	for name, pin := range map[string]string{"random": randomPin(t), "other server": other.pin} {
		cfg, err := TLSFor(nil, srv.candidate(pin))
		if err != nil {
			t.Fatal(err)
		}
		conn, err := tls.Dial("tcp", srv.addr, cfg)
		if err == nil {
			conn.Close()
			t.Fatalf("%s: handshake with a wrong pin succeeded", name)
		}
		if !errors.Is(err, ErrPinMismatch) || !strings.Contains(err.Error(), "pin") {
			t.Errorf("%s: error %q does not report the pin mismatch", name, err)
		}
	}
}

// VerifyConnection looks at the leaf only and never at an empty chain.
func TestPinCheckLooksAtTheLeaf(t *testing.T) {
	a, b := newDirectServer(t, nil), newDirectServer(t, nil)
	if a.pin == b.pin {
		t.Fatal("test servers share a key")
	}
	cfg, err := TLSFor(nil, a.candidate(a.pin))
	if err != nil {
		t.Fatal(err)
	}
	ok := tls.ConnectionState{PeerCertificates: []*x509.Certificate{a.Certificate()}}
	if err := cfg.VerifyConnection(ok); err != nil {
		t.Fatalf("matching leaf: %v", err)
	}
	for name, cs := range map[string]tls.ConnectionState{
		"other leaf":              {PeerCertificates: []*x509.Certificate{b.Certificate()}},
		"right cert only in 2nd":  {PeerCertificates: []*x509.Certificate{b.Certificate(), a.Certificate()}},
		"no peer certificates":    {},
		"nil first certificate":   {PeerCertificates: []*x509.Certificate{nil}},
		"empty non-nil chain":     {PeerCertificates: []*x509.Certificate{}},
		"leaf without public key": {PeerCertificates: []*x509.Certificate{{}}},
	} {
		if err := cfg.VerifyConnection(cs); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPinnedPathRequiresTLS13(t *testing.T) {
	srv := newDirectServer(t, &tls.Config{MaxVersion: tls.VersionTLS12})
	cfg, err := TLSFor(nil, srv.candidate(srv.pin))
	if err != nil {
		t.Fatal(err)
	}
	if conn, err := tls.Dial("tcp", srv.addr, cfg); err == nil {
		conn.Close()
		t.Fatal("handshake with a TLS 1.2-only server succeeded on the pinned path")
	}
}

func TestTLSProberPinned(t *testing.T) {
	srv := newDirectServer(t, nil)
	probe := TLSProber(nil, 2*time.Second, 2) // no roots needed: the pin decides
	d, err := probe(context.Background(), srv.candidate(srv.pin))
	if err != nil || d <= 0 {
		t.Fatalf("right pin: %v %v", d, err)
	}
	if _, err := probe(context.Background(), srv.candidate(randomPin(t))); !errors.Is(err, ErrPinMismatch) {
		t.Fatalf("wrong pin: %v", err)
	}
	// The same self-signed server as a domain candidate (no pin) fails normal verification.
	if _, err := probe(context.Background(), srv.candidate("")); err == nil {
		t.Fatal("self-signed server accepted without a pin")
	}
	// The probe sends no SNI for the pinned candidates.
	for _, n := range srv.serverNames() {
		if n != "" {
			t.Errorf("probe sent SNI %q", n)
		}
	}
	// A base config with other settings (RootCAs, ServerName) changes nothing.
	withBase := TLSProber(&tls.Config{RootCAs: x509.NewCertPool(), ServerName: "gw-hk.cloud.me"}, 2*time.Second, 1)
	if _, err := withBase(context.Background(), srv.candidate(srv.pin)); err != nil {
		t.Fatalf("pinned probe with a populated base config: %v", err)
	}
	for _, n := range srv.serverNames() {
		if n != "" {
			t.Errorf("populated base config leaked SNI %q", n)
		}
	}
}

// A malformed pin fails the probe without any network traffic.
func TestTLSProberMalformedPinDoesNotDial(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			c.Close()
			accepted <- struct{}{}
		}
	}()
	probe := TLSProber(nil, time.Second, 3)
	_, err = probe(context.Background(), Candidate{ID: "hk", URL: "wss://" + ln.Addr().String() + "/v1/ws", Pin: "bogus"})
	if err == nil {
		t.Fatal("malformed pin probed fine")
	}
	select {
	case <-accepted:
		t.Fatal("the probe connected despite a malformed pin")
	case <-time.After(200 * time.Millisecond):
	}
}

// rankFixture covers every class the order rule names.
func rankFixture() proto.Bootstrap {
	pin := base64.StdEncoding.EncodeToString(make([]byte, 32))
	return proto.Bootstrap{
		Gateways: []proto.GatewayInfo{
			{ID: "hk", URL: "wss://gw-hk.cloud.me/v1/ws", Region: "hk", Addrs: []string{"203.0.113.1:8443"}, CertPin: pin},
			{ID: "eu", URL: "wss://gw-eu.cloud.me/v1/ws", Region: "eu", Addrs: []string{"203.0.113.2:8443"}, CertPin: pin},
			{ID: "us", URL: "wss://gw-us.cloud.me/v1/ws", Region: "us", Addrs: []string{"203.0.113.3:8443"}, CertPin: pin},
			{ID: "sg", URL: "wss://gw-sg.cloud.me/v1/ws", Region: "sg",
				Addrs: []string{"203.0.113.4:8443", "[2001:db8::4]:8443"}, CertPin: pin},
			{ID: "la", URL: "wss://gw-la.cloud.me/v1/ws", Region: "la", Addrs: []string{"203.0.113.5:8443"}}, // no pin
			{ID: "jp", URL: "wss://gw-jp.cloud.me/v1/ws", Region: "jp", Addrs: []string{"203.0.113.6:8443"}, CertPin: "bogus"},
			{ID: "au", URL: "wss://gw-au.cloud.me/v1/ws", Region: "au", Addrs: []string{"bogus", "203.0.113.7:8443"}, CertPin: pin},
		},
		FallbackURL: "wss://agent.cloud.me/v1/ws",
	}
}

func label(c Candidate) string {
	kind := "domain"
	switch {
	case c.Fallback:
		kind = "fallback"
	case c.Pin != "":
		kind = "direct"
	}
	return kind + ":" + c.ID + "=" + strings.TrimSuffix(strings.TrimPrefix(c.URL, "wss://"), "/v1/ws")
}

// Rank's order: domain URLs reachable (fastest first), domain unreachable
// (bootstrap order), IP-direct reachable (fastest first), IP-direct unreachable
// (bootstrap order), then the fallback.
func TestRankDirectOrder(t *testing.T) {
	b := rankFixture()
	rtt := map[string]time.Duration{
		// domain: us fastest, then hk; eu, sg, la, jp, au unreachable
		"wss://gw-us.cloud.me/v1/ws": 20 * time.Millisecond,
		"wss://gw-hk.cloud.me/v1/ws": 80 * time.Millisecond,
		// IP-direct: sg's IPv6 first (slowest domain-wise irrelevant), then hk, then sg v4; eu, us, au unreachable
		"wss://[2001:db8::4]:8443/v1/ws": 5 * time.Millisecond,
		"wss://203.0.113.1:8443/v1/ws":   30 * time.Millisecond,
		"wss://203.0.113.4:8443/v1/ws":   60 * time.Millisecond,
		"wss://203.0.113.7:8443/v1/ws":   45 * time.Millisecond, // au's second address
	}
	var mu sync.Mutex
	probed := map[string]int{}
	probe := func(ctx context.Context, c Candidate) (time.Duration, error) {
		mu.Lock()
		probed[label(c)]++
		mu.Unlock()
		if d, ok := rtt[c.URL]; ok {
			return d, nil
		}
		return 0, errors.New("unreachable")
	}
	got := Rank(context.Background(), b, probe)
	var labels []string
	for _, c := range got {
		labels = append(labels, label(c))
	}
	want := []string{
		"domain:us=gw-us.cloud.me", "domain:hk=gw-hk.cloud.me", // reachable, by RTT
		"domain:eu=gw-eu.cloud.me", "domain:sg=gw-sg.cloud.me", "domain:la=gw-la.cloud.me", // unreachable, bootstrap order
		"domain:jp=gw-jp.cloud.me", "domain:au=gw-au.cloud.me",
		"direct:sg=[2001:db8::4]:8443", "direct:hk=203.0.113.1:8443", "direct:au=203.0.113.7:8443", "direct:sg=203.0.113.4:8443", // reachable, by RTT
		"direct:eu=203.0.113.2:8443", "direct:us=203.0.113.3:8443", // unreachable, bootstrap order
		"fallback:fallback=agent.cloud.me",
	}
	if strings.Join(labels, "\n") != strings.Join(want, "\n") {
		t.Fatalf("order:\n%s\nwant:\n%s", strings.Join(labels, "\n"), strings.Join(want, "\n"))
	}
	for _, c := range got {
		switch {
		case c.Fallback:
			if c.Pin != "" || c.ID != "fallback" || c.URL != b.FallbackURL {
				t.Errorf("fallback = %+v", c)
			}
		case strings.Contains(label(c), "direct:"):
			if c.Pin != b.Gateways[indexOfGateway(b, c.ID)].CertPin {
				t.Errorf("%s carries pin %q", label(c), c.Pin)
			}
		default:
			if c.Pin != "" {
				t.Errorf("domain candidate %s carries a pin", label(c))
			}
		}
		if (c.Err == nil) != (rtt[c.URL] > 0) && !c.Fallback {
			t.Errorf("%s: Err = %v", label(c), c.Err)
		}
	}
	// Everything except the fallback was probed, exactly once; the fallback never.
	for _, l := range labels {
		n := probed[l]
		if strings.HasPrefix(l, "fallback:") {
			if n != 0 {
				t.Errorf("the fallback was probed %d times", n)
			}
		} else if n != 1 {
			t.Errorf("%s probed %d times", l, n)
		}
	}
	// Gateways without a usable pin or address offer no IP-direct candidate.
	for _, l := range labels {
		for _, banned := range []string{"direct:la=", "direct:jp=", "=bogus", "203.0.113.5", "203.0.113.6"} {
			if strings.HasPrefix(l, "direct:") && strings.Contains(l, banned) {
				t.Errorf("unexpected candidate %s", l)
			}
		}
	}
}

func indexOfGateway(b proto.Bootstrap, id string) int {
	for i, g := range b.Gateways {
		if g.ID == id {
			return i
		}
	}
	return -1
}

// With no IP-direct candidate at all the order is the one from before IP-direct
// existed.
func TestRankWithoutDirectAddrs(t *testing.T) {
	b := proto.Bootstrap{
		Gateways: []proto.GatewayInfo{
			{ID: "hk", URL: "wss://gw-hk.cloud.me/v1/ws", Region: "hk"},
			{ID: "sg", URL: "wss://gw-sg.cloud.me/v1/ws", Region: "sg", Addrs: []string{"203.0.113.4:8443"}}, // addrs, no pin
		},
		FallbackURL: "wss://agent.cloud.me/v1/ws",
	}
	probe := func(ctx context.Context, c Candidate) (time.Duration, error) {
		if c.Pin != "" {
			t.Errorf("probed an IP-direct candidate: %+v", c)
		}
		return 10 * time.Millisecond, nil
	}
	got := Rank(context.Background(), b, probe)
	if len(got) != 3 || got[0].ID != "hk" || got[1].ID != "sg" || !got[2].Fallback {
		t.Fatalf("candidates = %+v", got)
	}
}

// End to end: Rank with the real prober reaches a self-signed server through its
// pin. The domain URL of the gateway is dead (closed port), so it is listed
// first as unreachable and the IP-direct candidate follows as reachable.
func TestRankWithRealProberUsesThePin(t *testing.T) {
	srv := newDirectServer(t, nil)
	b := proto.Bootstrap{
		Gateways: []proto.GatewayInfo{{ID: "hk", URL: "wss://127.0.0.1:1/v1/ws", Region: "hk",
			Addrs: []string{srv.addr}, CertPin: srv.pin}},
		FallbackURL: "wss://agent.cloud.me/v1/ws",
	}
	got := Rank(context.Background(), b, TLSProber(nil, 2*time.Second, 1))
	if len(got) != 3 || got[0].Pin != "" || got[0].Err == nil || got[1].Pin != srv.pin || got[1].Err != nil || !got[2].Fallback {
		t.Fatalf("candidates = %+v", got)
	}
	cfg, err := TLSFor(nil, got[1])
	if err != nil {
		t.Fatal(err)
	}
	conn, err := tls.Dial("tcp", srv.addr, cfg)
	if err != nil {
		t.Fatalf("dial the ranked IP-direct candidate: %v", err)
	}
	conn.Close()
}

// v1.4.1: the center serves a gateway's IP-direct addresses IPv6 first (so
// that the RTT probe, which tries them in order, reaches a dual-stack gateway
// over IPv6). Rank does not depend on that order: it measures every address on
// its own, in parallel, and sorts by RTT. With the node's IPv6 blackholed (its
// probe hangs until it fails), sg's IPv4 candidate gets the same RTT and the
// ranked list, and so the gateway the agent picks, is the same whichever
// family comes first.
func TestRankIPv6FirstWithABlackholedIPv6(t *testing.T) {
	rtt := map[string]time.Duration{
		"wss://gw-hk.cloud.me/v1/ws":   80 * time.Millisecond,
		"wss://gw-sg.cloud.me/v1/ws":   60 * time.Millisecond,
		"wss://203.0.113.1:8443/v1/ws": 70 * time.Millisecond, // hk
		"wss://203.0.113.4:8443/v1/ws": 50 * time.Millisecond, // sg's IPv4
	}
	probe := func(ctx context.Context, c Candidate) (time.Duration, error) {
		if strings.Contains(c.URL, "[") { // the node's IPv6 is blackholed: the attempt hangs, then fails
			select {
			case <-time.After(200 * time.Millisecond):
			case <-ctx.Done():
			}
			return 0, errors.New("i/o timeout")
		}
		if d, ok := rtt[c.URL]; ok {
			return d, nil
		}
		return 0, errors.New("unreachable")
	}
	pin := base64.StdEncoding.EncodeToString(make([]byte, 32))
	boot := func(sgAddrs ...string) proto.Bootstrap {
		return proto.Bootstrap{Gateways: []proto.GatewayInfo{
			{ID: "hk", URL: "wss://gw-hk.cloud.me/v1/ws", Region: "hk", Addrs: []string{"203.0.113.1:8443"}, CertPin: pin},
			{ID: "sg", URL: "wss://gw-sg.cloud.me/v1/ws", Region: "sg", Addrs: sgAddrs, CertPin: pin},
		}, FallbackURL: "wss://agent.cloud.me/v1/ws"}
	}
	type ranked struct {
		label string
		rtt   time.Duration
		ok    bool
	}
	run := func(b proto.Bootstrap) []ranked {
		var out []ranked
		for _, c := range Rank(context.Background(), b, probe) {
			out = append(out, ranked{label(c), c.RTT, c.Err == nil})
		}
		return out
	}
	before := run(boot("203.0.113.4:8443", "[2001:db8::4]:8443")) // before v1.4.1: IPv4 first
	after := run(boot("[2001:db8::4]:8443", "203.0.113.4:8443"))  // v1.4.1: IPv6 first
	if fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatalf("the order of sg's addresses changed the ranking:\nIPv4 first %v\nIPv6 first %v", before, after)
	}
	want := []ranked{
		{"domain:sg=gw-sg.cloud.me", 60 * time.Millisecond, true}, {"domain:hk=gw-hk.cloud.me", 80 * time.Millisecond, true},
		{"direct:sg=203.0.113.4:8443", 50 * time.Millisecond, true}, {"direct:hk=203.0.113.1:8443", 70 * time.Millisecond, true},
		{"direct:sg=[2001:db8::4]:8443", 0, false}, {"fallback:fallback=agent.cloud.me", 0, true},
	}
	if fmt.Sprint(after) != fmt.Sprint(want) {
		t.Fatalf("ranking %v, want %v", after, want)
	}
}
