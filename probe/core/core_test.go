package core

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/proto"
)

func TestMs(t *testing.T) {
	if got := Ms(1234567 * time.Nanosecond); got != 1.234 {
		t.Fatalf("Ms = %v, want 1.234", got)
	}
}

func TestStats(t *testing.T) {
	s := Stats([]float64{10, Lost, 12, 11, Lost}, true)
	if s.Sent != 5 || s.Received != 3 || s.LossPct != 40 || s.MinMs != 10 || s.MaxMs != 12 || s.AvgMs != 11 {
		t.Fatalf("stats = %+v", s)
	}
	// consecutive received: |12-10| and |11-12| → mean 1.5
	if s.JitterMs != 1.5 {
		t.Fatalf("jitter = %v, want 1.5", s.JitterMs)
	}
	if len(s.RTTs) != 5 || s.RTTs[1] != Lost {
		t.Fatalf("RTTs = %v", s.RTTs)
	}
	none := Stats([]float64{Lost, Lost}, false)
	if none.Received != 0 || none.LossPct != 100 || none.MinMs != Lost || none.AvgMs != Lost ||
		none.MaxMs != Lost || none.JitterMs != Lost || none.RTTs != nil {
		t.Fatalf("all lost = %+v", none)
	}
	one := Stats([]float64{5.5}, false)
	if one.JitterMs != 0 || one.MinMs != 5.5 || one.MaxMs != 5.5 || one.LossPct != 0 {
		t.Fatalf("single = %+v", one)
	}
	if empty := Stats(nil, true); empty.Sent != 0 || empty.LossPct != 0 || empty.RTTs == nil {
		t.Fatalf("empty = %+v (RTTs must be [] not nil when kept)", empty)
	}
}

func TestClassify(t *testing.T) {
	bg := context.Background()
	cancelled, cancel := context.WithCancel(bg)
	cancel()
	expired, cancel2 := context.WithDeadline(bg, time.Now().Add(-time.Second))
	defer cancel2()
	blocked := &netguard.BlockedError{IP: netip.MustParseAddr("10.0.0.1"), Reason: netguard.ReasonPrivate}
	cases := []struct {
		name   string
		ctx    context.Context
		err    error
		status proto.Status
		code   proto.ErrorCode
	}{
		{"cancel wins", cancelled, Fail(proto.StatusFailed, proto.CodeTimeout, nil), proto.StatusCancelled, ""},
		{"deadline wins", expired, errors.New("x"), proto.StatusTimeout, proto.CodeTimeout},
		{"failure", bg, Fail(proto.StatusFailed, proto.CodeTLSFailed, errors.New("x")), proto.StatusFailed, proto.CodeTLSFailed},
		// An accepted task never ends rejected.
		{"blocked", bg, fmt.Errorf("dial: %w", blocked), proto.StatusFailed, proto.CodeBlockedByPolicy},
		{"resolve", bg, &netguard.ResolveError{Host: "x", Err: errors.New("nx")}, proto.StatusFailed, proto.CodeDNSFailed},
		{"dns", bg, &net.DNSError{Err: "no such host"}, proto.StatusFailed, proto.CodeDNSFailed},
		{"refused", bg, &net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}, proto.StatusFailed, proto.CodeConnectRefused},
		{"x509", bg, x509.UnknownAuthorityError{}, proto.StatusFailed, proto.CodeTLSFailed},
		{"tls text", bg, errors.New("remote error: tls: handshake failure"), proto.StatusFailed, proto.CodeTLSFailed},
		{"io timeout", bg, &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}, proto.StatusFailed, proto.CodeTimeout},
		{"dial other", bg, &net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.EHOSTUNREACH)}, proto.StatusFailed, proto.CodeConnectFailed},
		{"fallback", bg, errors.New("weird"), proto.StatusFailed, proto.CodeHTTPFailed},
	}
	for _, c := range cases {
		st, code := Classify(c.ctx, c.err, proto.CodeHTTPFailed)
		if st != c.status || code != c.code {
			t.Errorf("%s: got %s/%s, want %s/%s", c.name, st, code, c.status, c.code)
		}
	}
}

func TestSafeMessageDropsLocalAddress(t *testing.T) {
	err := &net.OpError{Op: "read", Net: "tcp",
		Source: &net.TCPAddr{IP: net.ParseIP("192.168.1.23"), Port: 40000},
		Addr:   &net.TCPAddr{IP: net.ParseIP("1.1.1.1"), Port: 443},
		Err:    errors.New("connection reset by peer")}
	msg := SafeMessage(Fail(proto.StatusFailed, proto.CodeHTTPFailed, fmt.Errorf("get: %w", err)))
	if strings.Contains(msg, "192.168.1.23") || !strings.Contains(msg, "1.1.1.1") {
		t.Fatalf("message %q must drop the local address and keep the remote one", msg)
	}
	long := SafeMessage(errors.New(strings.Repeat("界", 200)))
	if len(long) > MaxMessageBytes || !strings.HasPrefix(long, "界") {
		t.Fatalf("long message not cut to valid UTF-8: %d bytes", len(long))
	}
	if SafeMessage(nil) != "" {
		t.Fatal("nil error must give empty message")
	}
}

// TestSafeMessageDropsResolverAddress: a failed lookup names the resolver the
// node used (net.DNSError.Server, usually the LAN router); that must not reach
// Result.Message, however the error is wrapped.
func TestSafeMessageDropsResolverAddress(t *testing.T) {
	newDNS := func(server string) *net.DNSError {
		return &net.DNSError{Err: "no such host", Name: "x.example", Server: server}
	}
	cases := []struct {
		name string
		err  func(d *net.DNSError) error
	}{
		{"bare", func(d *net.DNSError) error { return d }},
		{"resolve error", func(d *net.DNSError) error { return &netguard.ResolveError{Host: "x.example", Err: d} }},
		{"wrapped resolve error", func(d *net.DNSError) error {
			return fmt.Errorf("probe: %w", &netguard.ResolveError{Host: "x.example", Err: d})
		}},
		{"failure around resolve error", func(d *net.DNSError) error {
			return Fail(proto.StatusFailed, proto.CodeDNSFailed, &netguard.ResolveError{Host: "x.example", Err: d})
		}},
		{"joined", func(d *net.DNSError) error { return errors.Join(errors.New("first"), d) }},
	}
	for _, server := range []string{"192.168.1.1:53", "[fe80::1%en0]:53"} {
		for _, c := range cases {
			d := newDNS(server)
			msg := SafeMessage(c.err(d))
			if strings.Contains(msg, "192.168.1.1") || strings.Contains(msg, "fe80") || strings.Contains(msg, ":53") {
				t.Errorf("%s/%s: message %q leaks the resolver address", c.name, server, msg)
			}
			if !strings.Contains(msg, "x.example") || !strings.Contains(msg, "no such host") {
				t.Errorf("%s/%s: message %q lost the host name or the reason", c.name, server, msg)
			}
			if d.Server != server {
				t.Errorf("%s/%s: SafeMessage modified the caller's error (Server = %q)", c.name, server, d.Server)
			}
		}
	}
	if msg := SafeMessage(fmt.Errorf("probe: %w", &netguard.ResolveError{Host: "x.example", Err: newDNS("192.168.1.1:53")})); !strings.HasPrefix(msg, "probe: ") {
		t.Errorf("wrapper text lost: %q", msg)
	}
	// Nothing to scrub: the text is left alone.
	plain := &net.DNSError{Err: "no such host", Name: "x.example"}
	if msg := SafeMessage(plain); msg != plain.Error() {
		t.Errorf("message %q changed although it holds no resolver address", msg)
	}
	// Both leaks in one error, the DNS error nested inside an OpError's chain.
	op := &net.OpError{Op: "dial", Net: "udp",
		Source: &net.UDPAddr{IP: net.ParseIP("192.168.1.23"), Port: 5353},
		Addr:   &net.UDPAddr{IP: net.ParseIP("1.1.1.1"), Port: 53},
		Err:    newDNS("192.168.1.1:53")}
	if msg := SafeMessage(op); strings.Contains(msg, "192.168.1") || !strings.Contains(msg, "1.1.1.1") {
		t.Errorf("nested leaks: %q", msg)
	}
	long := SafeMessage(&netguard.ResolveError{Host: "x", Err: &net.DNSError{Err: strings.Repeat("界", 200), Name: "x", Server: "192.168.1.1:53"}})
	if len(long) > MaxMessageBytes || strings.Contains(long, "192.168.1.1") {
		t.Errorf("long message: %d bytes, %q", len(long), long)
	}
}

// shortDeadlineConn is a real UDP connection whose read deadline is capped, so
// a silent server fails a lookup after 150 ms instead of the resolver's 5 s.
type shortDeadlineConn struct{ *net.UDPConn }

func (c shortDeadlineConn) SetDeadline(t time.Time) error {
	if limit := time.Now().Add(150 * time.Millisecond); t.After(limit) {
		t = limit
	}
	return c.UDPConn.SetDeadline(t)
}

// TestSafeMessageRealResolverTimeout uses the error Go's own resolver returns
// when the resolver does not answer. net.DNSError.Err holds the underlying
// error already flattened into text, `read udp <local>-><resolver>: i/o
// timeout`, so the node's local address and the resolver's address sit in a
// string field and not in a typed error; both must stay out of Result.Message.
func TestSafeMessageRealResolverTimeout(t *testing.T) {
	silent, err := net.ListenPacket("udp", "127.0.0.1:0") // reads nothing, answers nothing
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	var mu sync.Mutex
	var locals []string
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, "udp", silent.LocalAddr().String())
		if err != nil {
			return nil, err
		}
		mu.Lock()
		locals = append(locals, c.LocalAddr().String())
		mu.Unlock()
		return shortDeadlineConn{c.(*net.UDPConn)}, nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// A rooted name: no search-domain retries.
	_, err = netguard.Resolve(ctx, netguardtest.Guard(t, netguard.LocalNets{}), r, "printer.example.com.", 0)
	if err == nil {
		t.Fatal("lookup against a silent resolver succeeded")
	}
	raw := err.Error()
	t.Logf("raw error: %s", raw)
	mu.Lock()
	defer mu.Unlock()
	if len(locals) == 0 {
		t.Fatal("the resolver never dialed")
	}
	leaks := append([]string{silent.LocalAddr().String()}, locals...)
	// Several lanes and attempts dialed; the error shows the socket of one.
	shown := false
	for _, l := range locals {
		shown = shown || strings.Contains(raw, l+"->")
	}
	if !shown {
		t.Fatalf("precondition: the resolver error %q no longer carries a local address; revisit SafeMessage", raw)
	}
	msg := SafeMessage(err)
	t.Logf("safe message: %s", msg)
	for _, l := range leaks {
		if strings.Contains(msg, l) {
			t.Errorf("message %q leaks %s", msg, l)
		}
	}
	if strings.Contains(msg, "127.0.0.1") || strings.Contains(msg, "->") {
		t.Errorf("message %q still shows an address", msg)
	}
	if !strings.HasPrefix(msg, "netguard: resolve printer.example.com.: lookup printer.example.com.") || !strings.Contains(msg, "i/o timeout") {
		t.Errorf("message %q lost the wrapper wording or the reason", msg)
	}
	if len(msg) > MaxMessageBytes || !utf8.ValidString(msg) {
		t.Errorf("message not capped to valid UTF-8: %d bytes", len(msg))
	}
	if st, code := Classify(context.Background(), err, proto.CodeHTTPFailed); st != proto.StatusFailed || code != proto.CodeDNSFailed {
		t.Errorf("Classify = %s/%s, want failed/dns_failed", st, code)
	}
}

// TestSafeMessageDNSErrorText: the flattened text of a DNSError in the forms
// other address families and errors take.
func TestSafeMessageDNSErrorText(t *testing.T) {
	for _, c := range []struct{ name, text string }{
		{"v4 read", "read udp 192.168.1.23:40000->192.168.1.1:53: i/o timeout"},
		{"v6 read", "read udp [fd00::23]:40000->[fd00::1]:53: i/o timeout"},
		{"zone", "read udp [fe80::23%en0]:40000->[fe80::1%en0]:53: i/o timeout"},
		{"dial", "dial udp 192.168.1.1:53: connect: network is unreachable"},
		{"write", "write tcp 10.1.2.3:50000->10.1.2.1:53: write: broken pipe"},
	} {
		d := &net.DNSError{Err: c.text, Name: "x.example", Server: "192.168.1.1:53"}
		msg := SafeMessage(&netguard.ResolveError{Host: "x.example", Err: d})
		for _, leak := range []string{"->", "192.168", "10.1.2", "fd00", "fe80", ":53", "40000", "["} {
			if strings.Contains(msg, leak) {
				t.Errorf("%s: message %q leaks %q", c.name, msg, leak)
			}
		}
		if !strings.HasPrefix(msg, "netguard: resolve x.example: lookup x.example") {
			t.Errorf("%s: wrapper wording lost: %q", c.name, msg)
		}
	}
	// A `local->remote` fragment that no typed error accounts for is cut too.
	if msg := SafeMessage(fmt.Errorf("proxy: read tcp 192.168.1.23:40000->203.0.113.7:3128: reset")); strings.Contains(msg, "192.168.1.23") ||
		!strings.Contains(msg, "203.0.113.7:3128") {
		t.Errorf("stray fragment: %q", msg)
	}
	if msg := SafeMessage(errors.New("a->b is not an address")); msg != "a->b is not an address" {
		t.Errorf("unrelated arrow changed: %q", msg)
	}
}

// TestRedact: the named addresses are replaced wherever they appear, the
// error still unwraps to the real one, and the OpError's own local address is
// dropped as well.
func TestRedact(t *testing.T) {
	op := &net.OpError{Op: "read", Net: "udp",
		Source: &net.UDPAddr{IP: net.ParseIP("192.168.1.23"), Port: 40000},
		Addr:   &net.UDPAddr{IP: net.ParseIP("192.168.1.1"), Port: 53},
		Err:    os.ErrDeadlineExceeded}
	red := &Redact{Err: op, Addrs: []string{"192.168.1.1", "192.168.1.1:53"}, With: "system resolver"}
	err := fmt.Errorf("query: %w", red)
	msg := SafeMessage(err)
	if want := "query: read udp system resolver: i/o timeout"; msg != want {
		t.Errorf("message %q, want %q", msg, want)
	}
	var got *net.OpError
	if !errors.As(err, &got) || got != op || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Error("Redact must keep the chain")
	}
	if st, code := Classify(context.Background(), err, proto.CodeDNSFailed); st != proto.StatusFailed || code != proto.CodeTimeout {
		t.Errorf("Classify = %s/%s, want failed/timeout", st, code)
	}
	if red.Error() != op.Error() {
		t.Error("Error() must stay the unredacted text; SafeMessage does the replacing")
	}
	// No replacement given, and a nil error inside.
	if msg := SafeMessage(&Redact{Err: errors.New("dial 10.0.0.1:53 failed"), Addrs: []string{"10.0.0.1:53"}}); strings.Contains(msg, "10.0.0.1") {
		t.Errorf("default replacement: %q", msg)
	}
	if (&Redact{}).Error() != "" || SafeMessage(&Redact{Addrs: []string{"192.0.2.4"}}) != "" {
		t.Error("Redact without an error must be empty")
	}
}

// TestAddrScanner: what counts as a socket address in an error text, and what
// does not (the hand-written scanner replaces a regexp, to keep regexp out of
// the router builds).
func TestAddrScanner(t *testing.T) {
	for _, c := range []struct{ in, cut, repl string }{
		{"read udp 10.1.2.3:4000->10.1.2.1:53: i/o timeout", "read udp 10.1.2.1:53: i/o timeout", "read udp R: i/o timeout"},
		{"read udp [fd00::2]:4000->[fd00::1]:53: x", "read udp [fd00::1]:53: x", "read udp R: x"},
		{"dial udp [fe80::1%en0]:53: x", "dial udp [fe80::1%en0]:53: x", "dial udp R: x"},
		{"dial udp 192.0.2.4:53 and 198.51.100.8:80", "dial udp 192.0.2.4:53 and 198.51.100.8:80", "dial udp R and R"},
		{"a->b is not an address", "a->b is not an address", "a->b is not an address"},
		{"1.2.3:53->x", "1.2.3:53->x", "1.2.3:53->x"},                // three groups
		{"192.0.2.4->x", "192.0.2.4->x", "192.0.2.4->x"},             // no port
		{"192.0.2.4:->x", "192.0.2.4:->x", "192.0.2.4:->x"},          // empty port
		{"[::1:53->x", "[::1:53->x", "[::1:53->x"},                   // no closing bracket
		{"[a b]:53->x", "[a b]:53->x", "[a b]:53->x"},                // not an address in the brackets
		{"192.0.2.4:53->not-an-addr", "not-an-addr", "Rnot-an-addr"}, // the arrow after an address goes with it
		{"", "", ""},
	} {
		if got := cutLocalFragments(c.in); got != c.cut {
			t.Errorf("cutLocalFragments(%q) = %q, want %q", c.in, got, c.cut)
		}
		if got := replaceSocketAddrs(c.in, "R"); got != c.repl {
			t.Errorf("replaceSocketAddrs(%q) = %q, want %q", c.in, got, c.repl)
		}
	}
}

// TestSafeMessageHugeTextIsFast: the text of an error can be the server's (an
// HTTP/2 GOAWAY's debug data reaches about 1 MB), and SafeMessage must not
// take longer than linear time on it: the scanner looks at the first 4 KiB
// only, and a '[' looks for its ']' in a short window.
func TestSafeMessageHugeTextIsFast(t *testing.T) {
	const mib = 1 << 20
	const limit = 250 * time.Millisecond // generous: linear work takes a few ms
	cases := map[string]error{
		"brackets":          errors.New(strings.Repeat("[", mib)),
		"brackets, digits":  errors.New(strings.Repeat("[1:", mib/3)),
		"brackets, colons":  errors.New(strings.Repeat("[::", mib/3)),
		"quoted":            fmt.Errorf("goaway: %w", errors.New(strings.Repeat("[192.0.2.4:5]", mib/13))),
		"ipv4 digits":       errors.New("192.0.2.4:" + strings.Repeat("9", mib)),
		"dns error":         &net.DNSError{Err: strings.Repeat("[", mib), Name: "x.example", Server: "192.168.1.1:53"},
		"op error":          &net.OpError{Op: "read", Net: "tcp", Source: &net.TCPAddr{IP: net.ParseIP("192.168.1.23"), Port: 40000}, Addr: &net.TCPAddr{IP: net.ParseIP("1.1.1.1"), Port: 443}, Err: errors.New(strings.Repeat("[", mib))},
		"redact":            &Redact{Err: errors.New(strings.Repeat("[", mib)), Addrs: []string{"192.168.1.1:53"}},
		"multibyte at 4KiB": errors.New(strings.Repeat("a", 4095) + strings.Repeat("界", mib/3)),
	}
	for name, err := range cases {
		start := time.Now()
		msg := SafeMessage(err)
		if d := time.Since(start); d > limit {
			t.Errorf("%s: SafeMessage took %v, want under %v", name, d, limit)
		}
		if len(msg) > MaxMessageBytes || !utf8.ValidString(msg) {
			t.Errorf("%s: message of %d bytes, valid UTF-8 %v", name, len(msg), utf8.ValidString(msg))
		}
	}
	// What comes first is still cleaned (the local half of a socket pair), and
	// an address beyond the scanned prefix does not reach the message.
	msg := SafeMessage(errors.New("read udp 192.168.1.23:40000->192.168.1.1:53: " + strings.Repeat("[", mib)))
	if strings.Contains(msg, "192.168.1.23") || !strings.HasPrefix(msg, "read udp 192.168.1.1:53: [[[") {
		t.Errorf("leading fragment: %q", msg)
	}
	far := SafeMessage(errors.New(strings.Repeat("x", 5000) + " 192.168.1.23:40000->192.168.1.1:53"))
	if strings.Contains(far, "192.168") || far != strings.Repeat("x", MaxMessageBytes) {
		t.Errorf("address beyond the first 4 KiB: %q", far)
	}
	// The window for ']' is short but long enough for the longest address.
	zone := "[fe80::1234:5678:9abc:def0%enp0s31f6]:65535"
	if got := replaceSocketAddrs("dial "+zone+" x", "R"); got != "dial R x" {
		t.Errorf("long zoned address: %q", got)
	}
}

// TestPanicsRethrowOnCaller: a panic on a helper goroutine is caught there
// and raised again on the goroutine that waits for the helpers.
func TestPanicsRethrowOnCaller(t *testing.T) {
	var quiet Panics
	quiet.Do(func() {})
	quiet.Rethrow() // nothing caught: returns normally

	var p Panics
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p.Do(func() {
				if i == 1 {
					panic("helper")
				}
			})
		}(i)
	}
	wg.Wait()
	defer func() {
		if r := recover(); r != "helper" {
			t.Fatalf("Rethrow raised %v, want the helper's panic", r)
		}
	}()
	p.Rethrow()
	t.Fatal("Rethrow returned normally")
}
