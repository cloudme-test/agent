package tlsprobe

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/proto/schemacheck"
)

var lo = netip.MustParseAddr("127.0.0.1")

type resolver map[string]string

func (r resolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if a, ok := r[host]; ok {
		return []netip.Addr{netip.MustParseAddr(a)}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func testEnv(t *testing.T, roots *x509.CertPool) Env {
	return Env{Guard: netguardtest.Loopback(t, lo), Resolver: resolver{"tls.test": "127.0.0.1"}, RootCAs: roots}
}

// server is a TLS server on 127.0.0.1 that records every connection's
// handshake (the versions offered, the version agreed) and, with a
// plain-text protocol, what the client said before and after TLS.
type server struct {
	port uint16

	mu       sync.Mutex
	offered  [][]uint16 // the versions of every ClientHello
	agreed   []uint16   // the version of every completed handshake
	alpns    [][]string
	commands []string // plain-text lines from the client, every connection
	after    []string // what the client sent over TLS after the handshake
}

type serverOpts struct {
	cfg *tls.Config
	// plain runs the protocol's plain-text side up to the go-ahead and
	// reports whether to go on with TLS.
	plain func(c net.Conn, r *bufio.Reader, s *server) bool
	// onHello may end a handshake (return an error: an alert) or close the
	// connection itself (drop).
	onHello func(hello *tls.ClientHelloInfo, c net.Conn) error
}

func startServer(t *testing.T, o serverOpts) *server {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := &server{port: uint16(l.Addr().(*net.TCPAddr).Port)}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go s.serve(c, o)
		}
	}()
	return s
}

func (s *server) serve(c net.Conn, o serverOpts) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(c)
	if o.plain != nil && !o.plain(c, r, s) {
		return
	}
	cfg := o.cfg.Clone()
	cfg.GetConfigForClient = func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		s.mu.Lock()
		s.offered = append(s.offered, slices.Clone(h.SupportedVersions))
		s.alpns = append(s.alpns, slices.Clone(h.SupportedProtos))
		s.mu.Unlock()
		if o.onHello != nil {
			if err := o.onHello(h, c); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}
	tc := tls.Server(&bufConn{Conn: c, r: r}, cfg)
	if err := tc.Handshake(); err != nil {
		return
	}
	s.mu.Lock()
	s.agreed = append(s.agreed, tc.ConnectionState().Version)
	s.mu.Unlock()
	tc.SetReadDeadline(time.Now().Add(2 * time.Second))
	b, _ := io.ReadAll(io.LimitReader(tc, 256))
	if len(b) > 0 {
		s.mu.Lock()
		s.after = append(s.after, strings.TrimSpace(string(b)))
		s.mu.Unlock()
	}
}

// bufConn reads through the buffered reader of the plain-text session.
type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufConn) Read(b []byte) (int, error) { return c.r.Read(b) }

func (s *server) said(line string) {
	s.mu.Lock()
	s.commands = append(s.commands, line)
	s.mu.Unlock()
}

func (s *server) snapshot() (offered [][]uint16, agreed []uint16, commands, after []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.offered), slices.Clone(s.agreed), slices.Clone(s.commands), slices.Clone(s.after)
}

func tlsCfg(cert tls.Certificate, min, max uint16) *tls.Config {
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: min, MaxVersion: max,
		CipherSuites: allSuites, NextProtos: []string{"h2", "http/1.1"}}
}

func params(port uint16) proto.TLSParams {
	return proto.TLSParams{Host: "tls.test", Port: int(port), TimeoutMs: proto.DefaultTLSTimeout}
}

func run(t *testing.T, env Env, p proto.TLSParams) (*proto.TLSCheckResult, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(p.TimeoutMs)*time.Millisecond)
	defer cancel()
	res, err := Run(ctx, env, p)
	if res != nil {
		valid(t, res)
	}
	return res, err
}

func valid(t *testing.T, res *proto.TLSCheckResult) {
	t.Helper()
	b, _ := json.Marshal(res)
	if err := schemacheck.ValidateFile("result-tls.json", b); err != nil {
		t.Fatalf("result-tls.json: %v\n%s", err, b)
	}
}

func versions(res *proto.TLSCheckResult) map[string]string {
	m := map[string]string{}
	for _, v := range res.Versions {
		m[v.Version] = v.Support
	}
	return m
}

// The main handshake gets TLS 1.3 with the server's chain, stapled OCSP
// response and SCTs (raw, for the center); each other version is offered on
// its own connection: TLS 1.2 is accepted, 1.1 and 1.0 refused with an alert.
func TestRun(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "tls.test")
	cert.OCSPStaple = []byte("ocsp-response")
	cert.SignedCertificateTimestamps = [][]byte{[]byte("sct-1"), []byte("sct-2")}
	srv := startServer(t, serverOpts{cfg: tlsCfg(cert, tls.VersionTLS12, tls.VersionTLS13)})
	res, err := run(t, testEnv(t, ca.Pool), params(srv.port))
	if err != nil {
		t.Fatal(err)
	}
	if res.Server != (proto.TLSCheckServer{Host: "tls.test", IP: "127.0.0.1", Port: int(srv.port), SNI: "tls.test"}) {
		t.Errorf("server %+v", res.Server)
	}
	tl := res.TLS
	if tl == nil || tl.Version != "TLS 1.3" || tl.ALPN != "h2" || tl.Verified == nil || !*tl.Verified || tl.LeafSPKI == "" ||
		len(tl.Certs) != len(cert.Certificate) || res.VerifyError != "" || res.Group == "" {
		t.Fatalf("session %+v verify_error %q group %q", tl, res.VerifyError, res.Group)
	}
	var want []string // the chain as sent: the leaf and the CA testcert adds
	for _, der := range cert.Certificate {
		want = append(want, base64.StdEncoding.EncodeToString(der))
	}
	if !slices.Equal(res.Chain, want) {
		t.Errorf("chain %v", res.Chain)
	}
	if res.OCSP != base64.StdEncoding.EncodeToString([]byte("ocsp-response")) {
		t.Errorf("ocsp %q", res.OCSP)
	}
	if want := []string{base64.StdEncoding.EncodeToString([]byte("sct-1")), base64.StdEncoding.EncodeToString([]byte("sct-2"))}; !slices.Equal(res.SCTs, want) {
		t.Errorf("scts %v", res.SCTs)
	}
	if got := versions(res); got["TLS 1.3"] != "yes" || got["TLS 1.2"] != "yes" || got["TLS 1.1"] != "no" || got["TLS 1.0"] != "no" || len(res.Versions) != 4 {
		t.Errorf("versions %+v", res.Versions)
	}
	for i, v := range res.Versions {
		if v.Version != proto.TLSVersions()[i] {
			t.Errorf("versions out of order: %+v", res.Versions)
		}
		if v.Support == "yes" && v.Cipher == "" || v.Support == "no" && v.Reason != proto.ReasonTLSHandshakeFailed {
			t.Errorf("version %+v", v)
		}
	}
	tm := res.Timing
	if tm.DNSMs < 0 || tm.ConnectMs <= 0 || tm.TLSMs <= 0 || tm.StartTLSMs != 0 || tm.TotalMs < tm.TLSMs {
		t.Errorf("timing %+v", tm)
	}
	offered, agreed, _, _ := srv.snapshot()
	// Main (1.0-1.3), then 1.2, 1.1, 1.0 alone: four handshakes, two completed.
	if len(offered) != 4 || len(offered[0]) != 4 || !slices.Equal(offered[1], []uint16{tls.VersionTLS12}) ||
		!slices.Equal(offered[3], []uint16{tls.VersionTLS10}) || len(agreed) != 2 {
		t.Errorf("server saw offers %v, agreed %v", offered, agreed)
	}
}

// A chain that does not verify is a finding: the task is ok, the session and
// chain are reported, verified false with the reason.
func TestRunUnverified(t *testing.T) {
	ca, other := testcert.NewCA(t), testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "tls.test")
	srv := startServer(t, serverOpts{cfg: tlsCfg(cert, tls.VersionTLS12, tls.VersionTLS13)})
	res, err := run(t, testEnv(t, other.Pool), params(srv.port))
	if err != nil {
		t.Fatal(err)
	}
	if res.TLS == nil || res.TLS.Verified == nil || *res.TLS.Verified || res.VerifyError != proto.VerifyUnknownAuthority || len(res.Chain) != len(cert.Certificate) {
		t.Fatalf("session %+v verify_error %q chain %d", res.TLS, res.VerifyError, len(res.Chain))
	}
	// A name the certificate is not for.
	p := params(srv.port)
	p.TLSName = "other.example.com"
	res, err = run(t, testEnv(t, ca.Pool), p)
	if err != nil || res.VerifyError != proto.VerifyNameMismatch || res.Server.SNI != "other.example.com" {
		t.Fatalf("%v %+v", err, res)
	}
}

// A server on TLS 1.2 only: the main session is 1.2, and 1.3 offered alone is
// refused (no extra check for the main's own version).
func TestRunTLS12Server(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "tls.test")
	srv := startServer(t, serverOpts{cfg: tlsCfg(cert, tls.VersionTLS10, tls.VersionTLS12)})
	res, err := run(t, testEnv(t, ca.Pool), params(srv.port))
	if err != nil {
		t.Fatal(err)
	}
	if res.TLS.Version != "TLS 1.2" {
		t.Fatalf("version %s", res.TLS.Version)
	}
	if got := versions(res); got["TLS 1.3"] != "no" || got["TLS 1.2"] != "yes" || got["TLS 1.1"] != "yes" || got["TLS 1.0"] != "yes" {
		t.Errorf("versions %+v", res.Versions)
	}
}

// A connection the network (or the server) drops when an old version is
// offered says nothing about the server: unknown, with the reason.
func TestRunDroppedVersion(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "tls.test")
	srv := startServer(t, serverOpts{cfg: tlsCfg(cert, tls.VersionTLS10, tls.VersionTLS13),
		onHello: func(h *tls.ClientHelloInfo, c net.Conn) error {
			if slices.Equal(h.SupportedVersions, []uint16{tls.VersionTLS10}) {
				c.Close()
			}
			return nil
		}})
	res, err := run(t, testEnv(t, ca.Pool), params(srv.port))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range res.Versions {
		if v.Version == "TLS 1.0" && (v.Support != proto.TLSSupportUnknown || v.Reason == "") {
			t.Errorf("dropped TLS 1.0: %+v", v)
		}
		if v.Version == "TLS 1.1" && v.Support != proto.TLSSupportYes {
			t.Errorf("TLS 1.1: %+v", v)
		}
	}
}

// A server with ALPN that speaks neither h2 nor http/1.1 (mail over
// implicit TLS) refuses the offer: the probe tries once more without it.
func TestRunStrictALPN(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "tls.test")
	cfg := tlsCfg(cert, tls.VersionTLS12, tls.VersionTLS13)
	cfg.NextProtos = []string{"imap"}
	srv := startServer(t, serverOpts{cfg: cfg})
	res, err := run(t, testEnv(t, ca.Pool), params(srv.port))
	if err != nil {
		t.Fatal(err)
	}
	if res.TLS.ALPN != "" || versions(res)["TLS 1.2"] != "yes" {
		t.Errorf("session %+v versions %+v", res.TLS, res.Versions)
	}
	offered, _, _, _ := srv.snapshot()
	if len(offered) != 5 { // the refused offer, the main without ALPN, three versions
		t.Errorf("%d handshakes, want 5", len(offered))
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if len(srv.alpns) < 3 || len(srv.alpns[0]) != 2 || len(srv.alpns[1]) != 0 || len(srv.alpns[2]) != 0 {
		t.Errorf("ALPN offers %v, want h2/http1.1 once and none after the refusal", srv.alpns)
	}
}

// A port with nothing on it fails the task in the connect phase, with the
// server and timing reported.
func TestRunConnectRefused(t *testing.T) {
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	port := uint16(l.Addr().(*net.TCPAddr).Port)
	l.Close()
	res, err := run(t, testEnv(t, nil), params(port))
	st, code, reason := core.Explain(context.Background(), err, proto.CodeTLSFailed)
	if st != proto.StatusFailed || code != proto.CodeConnectRefused || reason != proto.ReasonConnectRefused {
		t.Fatalf("%v: %s %s %s", err, st, code, reason)
	}
	if res == nil || res.Server.IP != "127.0.0.1" || res.TLS != nil || len(res.Versions) != 0 {
		t.Fatalf("result %+v", res)
	}
}

// A name that does not resolve and an address the guard refuses end the
// task before anything is sent, without data.
func TestRunResolveAndGuard(t *testing.T) {
	p := params(443)
	p.Host = "missing.test"
	res, err := run(t, testEnv(t, nil), p)
	if res != nil || core.PhaseOf(err) != core.PhaseDNS {
		t.Errorf("unresolved: %+v %v", res, err)
	}
	p.Host = "10.0.0.1"
	res, err = run(t, testEnv(t, nil), p)
	if res != nil || !netguard.IsBlocked(err) {
		t.Errorf("private address: %+v %v", res, err)
	}
}

// --- STARTTLS ---

func smtpServer(offer bool) func(c net.Conn, r *bufio.Reader, s *server) bool {
	return func(c net.Conn, r *bufio.Reader, s *server) bool {
		io.WriteString(c, "220-mx.test ESMTP\r\n220 ready\r\n")
		for {
			l, err := r.ReadString('\n')
			if err != nil {
				return false
			}
			l = strings.TrimSpace(l)
			s.said(l)
			switch {
			case strings.HasPrefix(l, "EHLO "):
				if offer {
					io.WriteString(c, "250-mx.test\r\n250-PIPELINING\r\n250-STARTTLS\r\n250 8BITMIME\r\n")
				} else {
					io.WriteString(c, "250-mx.test\r\n250 8BITMIME\r\n")
				}
			case l == "STARTTLS" && offer:
				io.WriteString(c, "220 go ahead\r\n")
				return true
			default:
				io.WriteString(c, "502 no\r\n")
			}
		}
	}
}

func imapServer(c net.Conn, r *bufio.Reader, s *server) bool {
	io.WriteString(c, "* OK [CAPABILITY IMAP4rev1 STARTTLS] ready\r\n")
	for {
		l, err := r.ReadString('\n')
		if err != nil {
			return false
		}
		l = strings.TrimSpace(l)
		s.said(l)
		f := strings.Fields(l)
		if len(f) < 2 {
			return false
		}
		switch strings.ToUpper(f[1]) {
		case "CAPABILITY":
			io.WriteString(c, "* CAPABILITY IMAP4rev1 STARTTLS LOGINDISABLED\r\n"+f[0]+" OK done\r\n")
		case "STARTTLS":
			io.WriteString(c, f[0]+" OK begin TLS\r\n")
			return true
		default:
			io.WriteString(c, f[0]+" BAD\r\n")
		}
	}
}

func pop3Server(c net.Conn, r *bufio.Reader, s *server) bool {
	io.WriteString(c, "+OK POP3 ready\r\n")
	for {
		l, err := r.ReadString('\n')
		if err != nil {
			return false
		}
		l = strings.TrimSpace(l)
		s.said(l)
		switch l {
		case "CAPA":
			io.WriteString(c, "+OK\r\nUSER\r\nSTLS\r\n.\r\n")
		case "STLS":
			io.WriteString(c, "+OK begin TLS\r\n")
			return true
		default:
			io.WriteString(c, "-ERR\r\n")
		}
	}
}

// Each protocol upgrades every connection (the main one and the version
// checks), says goodbye after the handshake, and never sends anything else.
func TestStartTLS(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "tls.test")
	for _, c := range []struct {
		proto   string
		plain   func(net.Conn, *bufio.Reader, *server) bool
		session []string
		bye     string
	}{
		{proto.StartTLSSMTP, smtpServer(true), []string{"EHLO www.cloud.me", "STARTTLS"}, "QUIT"},
		{proto.StartTLSIMAP, imapServer, []string{"a1 CAPABILITY", "a2 STARTTLS"}, "a3 LOGOUT"},
		{proto.StartTLSPOP3, pop3Server, []string{"CAPA", "STLS"}, "QUIT"},
	} {
		t.Run(c.proto, func(t *testing.T) {
			cfg := tlsCfg(cert, tls.VersionTLS12, tls.VersionTLS13)
			cfg.NextProtos = nil
			srv := startServer(t, serverOpts{cfg: cfg, plain: c.plain})
			p := params(srv.port)
			p.StartTLS = c.proto
			res, err := run(t, testEnv(t, ca.Pool), p)
			if err != nil {
				t.Fatal(err)
			}
			if res.StartTLS != c.proto || res.Timing.StartTLSMs <= 0 || res.TLS == nil || res.TLS.ALPN != "" || !*res.TLS.Verified {
				t.Fatalf("result %+v timing %+v", res.TLS, res.Timing)
			}
			if got := versions(res); got["TLS 1.3"] != "yes" || got["TLS 1.2"] != "yes" || got["TLS 1.1"] != "no" {
				t.Errorf("versions %+v", res.Versions)
			}
			offered, _, commands, after := srv.snapshot()
			for end := time.Now().Add(5 * time.Second); len(after) < 2 && time.Now().Before(end); _, _, _, after = srv.snapshot() {
				time.Sleep(5 * time.Millisecond) // the server writes the last goodbye down after the client has gone
			}
			if len(offered) != 4 {
				t.Errorf("%d handshakes", len(offered))
			}
			var want []string
			for range 4 {
				want = append(want, c.session...)
			}
			if !slices.Equal(commands, want) {
				t.Errorf("client said %q, want %q", commands, want)
			}
			if len(after) != 2 || after[0] != c.bye { // the two completed handshakes
				t.Errorf("after TLS %q, want %q twice", after, c.bye)
			}
		})
	}
}

// A server that does not offer STARTTLS, refuses the session or speaks
// another protocol fails the task before any handshake: starttls_refused or
// starttls_failed, with the timing so far.
func TestStartTLSFailures(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "tls.test")
	for _, c := range []struct {
		name, proto string
		plain       func(net.Conn, *bufio.Reader, *server) bool
		reason      proto.FailReason
	}{
		{"smtp not offered", proto.StartTLSSMTP, smtpServer(false), proto.ReasonStartTLSRefused},
		{"smtp greeting 554", proto.StartTLSSMTP, func(c net.Conn, _ *bufio.Reader, _ *server) bool {
			io.WriteString(c, "554 no service\r\n")
			return false
		}, proto.ReasonStartTLSRefused},
		{"smtp http server", proto.StartTLSSMTP, func(c net.Conn, _ *bufio.Reader, _ *server) bool {
			io.WriteString(c, "HTTP/1.1 400 Bad Request\r\n\r\n")
			return false
		}, proto.ReasonStartTLSFailed},
		{"smtp closed", proto.StartTLSSMTP, func(net.Conn, *bufio.Reader, *server) bool { return false }, proto.ReasonStartTLSFailed},
		{"imap bye", proto.StartTLSIMAP, func(c net.Conn, _ *bufio.Reader, _ *server) bool {
			io.WriteString(c, "* BYE too many connections\r\n")
			return false
		}, proto.ReasonStartTLSRefused},
		{"imap no starttls", proto.StartTLSIMAP, func(c net.Conn, r *bufio.Reader, _ *server) bool {
			io.WriteString(c, "* OK ready\r\n")
			r.ReadString('\n')
			io.WriteString(c, "* CAPABILITY IMAP4rev1\r\na1 OK\r\n")
			r.ReadString('\n')
			return false
		}, proto.ReasonStartTLSRefused},
		{"pop3 stls refused", proto.StartTLSPOP3, func(c net.Conn, r *bufio.Reader, _ *server) bool {
			io.WriteString(c, "+OK\r\n")
			r.ReadString('\n')
			io.WriteString(c, "-ERR no CAPA\r\n")
			r.ReadString('\n')
			io.WriteString(c, "-ERR no TLS\r\n")
			return false
		}, proto.ReasonStartTLSRefused},
		{"long line", proto.StartTLSPOP3, func(c net.Conn, _ *bufio.Reader, _ *server) bool {
			io.WriteString(c, "+OK "+strings.Repeat("x", 2000)+"\r\n")
			return false
		}, proto.ReasonStartTLSFailed},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := startServer(t, serverOpts{cfg: tlsCfg(cert, tls.VersionTLS12, tls.VersionTLS13), plain: c.plain})
			p := params(srv.port)
			p.StartTLS = c.proto
			res, err := run(t, testEnv(t, ca.Pool), p)
			st, code, reason := core.Explain(context.Background(), err, proto.CodeTLSFailed)
			if st != proto.StatusFailed || code != proto.CodeTLSFailed || reason != c.reason {
				t.Fatalf("%v: %s %s %s, want failed tls_failed %s", err, st, code, reason, c.reason)
			}
			if res == nil || res.TLS != nil || res.StartTLS != c.proto || res.Timing.TotalMs <= 0 {
				t.Errorf("result %+v", res)
			}
			if offered, _, _, _ := srv.snapshot(); len(offered) != 0 {
				t.Errorf("a handshake after a failed STARTTLS")
			}
		})
	}
}

// A server that never answers the greeting: the probe gives up a little
// before the task's deadline, so the task is a failure of its own
// (starttls_failed) with the timing, not a timeout without data.
func TestStartTLSSilentServer(t *testing.T) {
	srv := startServer(t, serverOpts{cfg: &tls.Config{}, plain: func(_ net.Conn, r *bufio.Reader, _ *server) bool {
		r.ReadString('\n')
		return false
	}})
	p := params(srv.port)
	p.StartTLS, p.TimeoutMs = proto.StartTLSSMTP, 2000
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	prev := softMarginOf
	t.Cleanup(func() { softMarginOf = prev })
	softMarginOf = func(start, dl time.Time) time.Duration { return dl.Sub(start) / 2 } // room a busy host cannot miss
	res, err := Run(ctx, testEnv(t, nil), p)
	if ctx.Err() != nil {
		t.Fatal("the probe ran into the task's deadline")
	}
	if err == nil || res == nil || res.Timing.StartTLSMs <= 0 {
		t.Fatalf("%v %+v", err, res)
	}
	if _, _, reason := core.Explain(ctx, err, proto.CodeTLSFailed); reason != proto.ReasonStartTLSFailed {
		t.Errorf("reason %s", reason)
	}
}
