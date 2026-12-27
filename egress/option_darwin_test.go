package egress

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/testcert"
)

// system stands for the kernel: what find gives and what was bound.
type system struct {
	line  Line
	err   error
	bound []string
	fail  error
}

func (s *system) on(t *testing.T, want string) {
	t.Helper()
	use(want, func(string) (Line, error) { return s.line, s.err }, func(_ int, v6 bool, index int) error {
		fam := "v4"
		if v6 {
			fam = "v6"
		}
		s.bound = append(s.bound, fam)
		if index != s.line.Index {
			t.Errorf("bound to interface %d, want %d", index, s.line.Index)
		}
		return s.fail
	})
	t.Cleanup(func() { current.Store(nil) })
}

var home = Line{Name: "en0", Index: 15, Addrs: addrs("192.0.2.10", "2001:db8:1::10"), V4: true, V6: true, Resolver: netip.MustParseAddrPort("127.0.0.1:9")}

// rawConn is a socket that is none.
type rawConn struct{ closed error }

func (r rawConn) Control(f func(uintptr)) error {
	if r.closed == nil {
		f(3)
	}
	return r.closed
}
func (rawConn) Read(func(uintptr) bool) error  { return nil }
func (rawConn) Write(func(uintptr) bool) error { return nil }

// TestControl: the check comes first, then the binding, and whatever keeps a
// socket from being bound refuses it.
func TestControl(t *testing.T) {
	refused, broken := errors.New("refused"), errors.New("broken")
	for _, c := range []struct {
		name, network, address string
		next                   error
		sys                    system
		raw                    rawConn
		bound                  string
		want                   error
	}{
		{"IPv4", "tcp4", "203.0.113.5:443", nil, system{line: home}, rawConn{}, "v4", nil},
		{"IPv6", "tcp6", "[2001:db8::5]:443", nil, system{line: home}, rawConn{}, "v6", nil},
		{"a UDP socket for both families", "udp6", ":0", nil, system{line: home}, rawConn{}, "v6", nil},
		{"loopback stays inside", "tcp4", "127.0.0.1:443", nil, system{line: home}, rawConn{}, "", nil},
		{"the check refuses", "tcp4", "203.0.113.5:443", refused, system{line: home}, rawConn{}, "", refused},
		{"no line", "tcp4", "203.0.113.5:443", nil, system{err: broken}, rawConn{}, "", broken},
		{"the kernel refuses", "tcp4", "203.0.113.5:443", nil, system{line: home, fail: broken}, rawConn{}, "v4", broken},
		{"the socket is closed", "tcp4", "203.0.113.5:443", nil, system{line: home}, rawConn{closed: broken}, "", broken},
	} {
		c.sys.on(t, "")
		asked := false
		err := bound(func(string, string, syscall.RawConn) error { asked = true; return c.next })(c.network, c.address, c.raw)
		if !errors.Is(err, c.want) || !asked || strings.Join(c.sys.bound, " ") != c.bound {
			t.Errorf("%s: %v (check asked: %v), bound %v; want %v and %q", c.name, err, asked, c.sys.bound, c.want, c.bound)
		}
	}
	(&system{line: home}).on(t, "")
	if err := bound(nil)("unix", "/tmp/x", rawConn{}); err == nil {
		t.Error("a socket of an unknown kind is let through")
	}
	(&system{err: broken}).on(t, "")
	var none *NoLineError
	if _, err := Current(); !errors.As(err, &none) {
		t.Errorf("Current without a line: %v", err)
	}
	if _, err := Dialer(nil).DialContext(context.Background(), "tcp", "203.0.113.5:443"); !errors.As(err, &none) {
		t.Errorf("a connection without a line: %v, want a NoLineError at once", err)
	}
	if _, err := ListenUDP(context.Background(), "udp4"); !errors.As(err, &none) {
		t.Errorf("a UDP socket without a line: %v", err)
	}
}

// TestResolver: with the option on no lookup asks the system or the servers of
// resolv.conf, and a line without a server of its own fails it.
func TestResolver(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	line := home
	line.Resolver = pc.LocalAddr().(*net.UDPAddr).AddrPort()
	s := &system{line: line}
	s.on(t, "")
	c, err := Resolver().Dial(context.Background(), "udp", "198.51.100.53:53")
	if err != nil || c.RemoteAddr().String() != line.Resolver.String() {
		t.Fatalf("the resolver's connection: %v, %v; want one to %v", c, err, line.Resolver)
	}
	c.Close()
	if d := Dialer(nil); d.Resolver != Resolver() || !Resolver().PreferGo {
		t.Error("a dialer looks names up another way")
	}
	s.line.Resolver, s.line.ResolverNote = netip.AddrPort{}, "the note"
	Refresh()
	if _, err := Resolver().Dial(context.Background(), "udp", "198.51.100.53:53"); !errors.Is(err, ErrNoResolver) || !strings.Contains(err.Error(), "the note") {
		t.Errorf("without a server of the line: %v", err)
	}
}

// TestChanged: connections have to be made anew when the line is another one, has
// other addresses, goes or comes back, and not for an IPv6 address that changes
// within its network or for another resolver.
func TestChanged(t *testing.T) {
	s := &system{line: home}
	s.on(t, "")
	step := func(name string, want bool, change func()) {
		t.Helper()
		before := Changed()
		change()
		Refresh()
		got := false
		select {
		case <-before:
			got = true
		default:
		}
		if got != want {
			t.Errorf("%s: changed %v, want %v", name, got, want)
		}
	}
	step("nothing", false, func() {})
	step("a new IPv6 address in the same network", false, func() { s.line.Addrs = addrs("192.0.2.10", "2001:db8:1::77", "2001:db8:1::78") })
	step("another resolver", false, func() { s.line.Resolver = netip.MustParseAddrPort("192.0.2.2:53") })
	if l, _ := Current(); l.Resolver.String() != "192.0.2.2:53" {
		t.Errorf("the new resolver is not used: %v", l.Resolver)
	}
	step("no resolver, by which no name can be looked up", true, func() { s.line.Resolver = netip.AddrPort{} })
	step("a resolver again", true, func() { s.line.Resolver = netip.MustParseAddrPort("192.0.2.2:53") })
	step("another IPv4 address", true, func() { s.line.Addrs = addrs("192.0.2.11", "2001:db8:1::77") })
	step("another IPv6 network", true, func() { s.line.Addrs = addrs("192.0.2.11", "2001:db8:2::77") })
	step("IPv6 gone", true, func() { s.line.V6 = false })
	step("another interface", true, func() { s.line.Name, s.line.Index = "en1", 16 })
	step("no line", true, func() { s.err = errors.New("gone") })
	step("still none", false, func() { s.err = errors.New("gone") })
	step("still none, for another reason, which the owner is to see", true, func() { s.err = errors.New("covered") })
	step("back", true, func() { s.err = nil })
}

// TestReady: a line without a name server is of no use, and every reason has its word
// for the center.
func TestReady(t *testing.T) {
	s := &system{line: home}
	s.on(t, "")
	if err := Ready(); err != nil || Reason(err) != "" {
		t.Errorf("a good line: %v", err)
	}
	s.line.Resolver, s.line.ResolverNote = netip.AddrPort{}, "the note"
	for _, c := range []struct {
		err  error
		word string
	}{
		{nil, "no_resolver"},
		{errors.New("no Ethernet or Wi-Fi"), "no_line"},
		{fmt.Errorf("en0 %w", errCovered), "covered"},
		{fmt.Errorf("en0 %w", errTaken), "covered"},
		{ErrManaged, "managed"},
		{fmt.Errorf("%w (exit status 1)", ErrUnchecked), "unchecked"},
		{ErrOldProgram, "old_program"},
		{ErrBlocked, "blocked"},
	} {
		s.err = c.err
		Refresh()
		err := Ready()
		var none *NoLineError
		if !errors.As(err, &none) || Reason(err) != c.word {
			t.Errorf("%v: %v, %q; want a NoLineError, %q", c.err, err, Reason(err), c.word)
		}
	}
}

// TestAsked: the system is asked again only when its answer is old, and soon when it
// gave none.
func TestAsked(t *testing.T) {
	n := 0
	answer := func() error { return fmt.Errorf("answer %d", n) }
	ask := asked(func() error { n++; return answer() }, 200*time.Millisecond, 20*time.Millisecond)
	step := func(name string, after time.Duration, want int) {
		t.Helper()
		time.Sleep(after)
		_ = ask()
		if n != want {
			t.Errorf("%s: asked %d times, want %d", name, n, want)
		}
	}
	step("the first time", 0, 1)
	step("at once again", 0, 1)
	step("an answer counts longer than none", 40*time.Millisecond, 1)
	answer = func() error { return fmt.Errorf("%w (exit status 1)", ErrUnchecked) }
	step("an old answer", 200*time.Millisecond, 2)
	step("no answer, at once", 0, 2)
	step("no answer, soon", 30*time.Millisecond, 3)
	answer = func() error { return nil }
	step("no answer, soon again", 30*time.Millisecond, 4)
	step("an answer at last", 40*time.Millisecond, 4)
	if err := ask(); err != nil {
		t.Errorf("the answer: %v", err)
	}
}

// TestExits asks one page by the two ways; what it says is what counts, and an answer
// that says nothing is an error, not two equal addresses.
func TestExits(t *testing.T) {
	var says atomic.Value
	var asked atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != "the agent" || r.URL.Path != "/where" {
			t.Errorf("%s asks for %s", r.UserAgent(), r.URL)
		}
		n := asked.Add(1)
		_, _ = fmt.Fprint(w, strings.Split(says.Load().(string), " ")[(n-1)%2])
	}))
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	read := func(b []byte) (netip.Addr, bool) { a, err := netip.ParseAddr(string(b)); return a, err == nil }
	(&system{line: home}).on(t, "")
	ask := func() (netip.Addr, netip.Addr, error) {
		return Exits(t.Context(), srv.URL+"/where", &tls.Config{RootCAs: pool}, "the agent", read)
	}
	says.Store("192.0.2.1 198.51.100.7")
	if a, b, err := ask(); err != nil || a.String() != "192.0.2.1" || b.String() != "198.51.100.7" {
		t.Errorf("%v, %v, %v", a, b, err)
	}
	says.Store("nothing nothing")
	if _, _, err := ask(); err == nil {
		t.Error("a page that says nothing counts")
	}
	current.Store(nil)
	if _, _, err := ask(); err == nil {
		t.Error("asked without the option")
	}
}

// TestReach: only our own service, by its certificate, is an answer. What a VPN program
// does with a connection says nothing, and a line that works is never blocked.
func TestReach(t *testing.T) {
	ca, other := testcert.NewCA(t), testcert.NewCA(t)
	serve := func(ca *testcert.CA, name string) string {
		srv := httptest.NewUnstartedServer(http.NotFoundHandler())
		srv.Config.ErrorLog = log.New(io.Discard, "", 0)
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, name)}}
		srv.StartTLS()
		t.Cleanup(srv.Close)
		return srv.Listener.Addr().String()
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0") // as sing-box: it takes the connection, and then nothing comes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			if _, err := l.Accept(); err != nil {
				return
			}
		}
	}()
	timeout := reachTimeout
	reachTimeout = 300 * time.Millisecond
	t.Cleanup(func() { reachTimeout = timeout })
	ours := serve(ca, "127.0.0.1")
	cfg := &tls.Config{RootCAs: ca.Pool}
	for _, c := range []struct {
		name, at      string
		lineWorks     bool
		blocked, fail bool
	}{
		{"the line works", ours, true, false, false},
		{"only the usual way gets there", ours, false, true, true},
		{"neither: a VPN program accepts, nobody answers", l.Addr().String(), false, false, true},
		{"neither: nobody accepts", "127.0.0.1:1", false, false, true},
		{"somebody else answers by the usual way", serve(other, "127.0.0.1"), false, false, true},
	} {
		s := &system{line: home}
		if !c.lineWorks {
			s.err = errors.New("nothing gets out")
		}
		s.on(t, "")
		o := current.Load()
		o.loopback = true // these servers are on this computer
		blocked, err := Reach(t.Context(), c.at, cfg)
		if blocked != c.blocked || (err != nil) != c.fail {
			t.Errorf("%s: blocked %v, %v", c.name, blocked, err)
		}
	}
	if cfg.ServerName != "" {
		t.Error("the caller's TLS config is changed")
	}
	current.Store(nil)
	if blocked, err := Reach(t.Context(), "127.0.0.1:1", cfg); blocked || err == nil {
		t.Errorf("without the option: blocked %v, %v", blocked, err)
	}
}
