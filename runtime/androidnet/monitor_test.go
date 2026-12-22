//go:build cmt_android

package androidnet

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// fakeDumpsys returns the queued outputs in turn (the last one again).
type fakeDumpsys struct {
	mu   sync.Mutex
	outs [][]byte
	errs []error
	n    int
}

func (f *fakeDumpsys) run(context.Context) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := min(f.n, len(f.outs)-1)
	f.n++
	return f.outs[i], f.errs[i]
}

func newTestMonitor(t *testing.T, log *bytes.Buffer, exists map[string]bool, steps ...any) (*Monitor, *fakeDumpsys) {
	t.Helper()
	f := &fakeDumpsys{}
	for _, s := range steps {
		switch v := s.(type) {
		case string:
			f.outs, f.errs = append(f.outs, readSample(t, v)), append(f.errs, nil)
		case error:
			f.outs, f.errs = append(f.outs, nil), append(f.errs, v)
		case []byte:
			f.outs, f.errs = append(f.outs, v), append(f.errs, nil)
		}
	}
	m := New(Options{Dumpsys: f.run, Log: slog.New(slog.NewTextHandler(log, nil)),
		Exists: func(name string) bool { return exists[name] }, Fingerprint: func() string { return "" }})
	return m, f
}

func TestMonitorRefresh(t *testing.T) {
	var log bytes.Buffer
	m, _ := newTestMonitor(t, &log, map[string]bool{"rmnet_data3": true}, "api31", "api32")
	if _, ok := m.Current(); ok {
		t.Fatal("a network before the first refresh")
	}
	if _, err := m.SystemDNS(); !errors.Is(err, ErrNoResolver) {
		t.Fatalf("SystemDNS before the first refresh: %v", err)
	}
	if err := m.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	n, ok := m.Current()
	if !ok || n.Interface != "rmnet_data3" || n.Transport != TransportCellular {
		t.Fatalf("got %+v %v", n, ok)
	}
	if ap, err := m.SystemDNS(); err != nil || ap != netip.MustParseAddrPort("[2001:db8:31::53]:53") {
		t.Fatalf("SystemDNS: %v %v", ap, err)
	}
	// Airplane mode: no network, no resolver; not a failure worth a warning.
	if err := m.Refresh(context.Background()); !errors.Is(err, ErrNoDefault) {
		t.Fatalf("got %v", err)
	}
	if _, ok := m.Current(); ok {
		t.Fatal("a network after 'none'")
	}
	if _, err := m.SystemDNS(); !errors.Is(err, ErrNoResolver) {
		t.Fatalf("SystemDNS without a network: %v", err)
	}
	if s := m.Stats(); s.Refreshes != 2 || s.NoDefault != 1 || s.ParseFailures != 0 {
		t.Fatalf("stats %+v", s)
	}
	if strings.Contains(log.String(), "level=WARN") {
		t.Fatalf("warned:\n%s", log.String())
	}
}

// An output that cannot be read keeps the previous network while its interface
// exists, is logged once as a warning however often it repeats, and counted;
// the recovery is logged.
func TestMonitorFormatFailure(t *testing.T) {
	var log bytes.Buffer
	exists := map[string]bool{"rmnet_data3": true}
	garbage := []byte("Active default network: 110\nsomething else\n")
	m, _ := newTestMonitor(t, &log, exists, "api31", garbage, garbage, errors.New("exit status 1"), "api31")
	ctx := context.Background()
	_ = m.Refresh(ctx)
	for range 2 {
		if err := m.Refresh(ctx); !errors.Is(err, ErrFormat) {
			t.Fatalf("got %v", err)
		}
		if n, ok := m.Current(); !ok || n.Interface != "rmnet_data3" {
			t.Fatal("previous network dropped while its interface exists")
		}
	}
	if got := strings.Count(log.String(), "level=WARN"); got != 1 {
		t.Fatalf("%d warnings for one repeated failure:\n%s", got, log.String())
	}
	if !strings.Contains(log.String(), "kind=format") {
		t.Fatalf("the warning does not say what failed:\n%s", log.String())
	}
	// dumpsys fails, and meanwhile the interface went away: no network.
	exists["rmnet_data3"] = false
	if err := m.Refresh(ctx); err == nil || errors.Is(err, ErrFormat) {
		t.Fatalf("got %v", err)
	}
	if _, ok := m.Current(); ok {
		t.Fatal("kept a network whose interface is gone")
	}
	if got := strings.Count(log.String(), "level=WARN"); got != 2 {
		t.Fatalf("a new kind of failure must be logged:\n%s", log.String())
	}
	if s := m.Stats(); s.ParseFailures != 2 || s.ExecFailures != 1 || s.LastError == "" {
		t.Fatalf("stats %+v", s)
	}
	if err := m.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "readable again") {
		t.Fatalf("recovery not logged:\n%s", log.String())
	}
	if s := m.Stats(); s.LastError != "" || s.LastOK.IsZero() {
		t.Fatalf("stats after recovery %+v", s)
	}
}

// Run refreshes when the interfaces change, and after Invalidate.
func TestMonitorRun(t *testing.T) {
	f := &fakeDumpsys{outs: [][]byte{readSample(t, "api35"), readSample(t, "api31")}, errs: []error{nil, nil}}
	var fpMu sync.Mutex
	fp := "wlan0 192.168.0.42/24"
	m := New(Options{Dumpsys: f.run, Poll: 5 * time.Millisecond, Every: time.Hour, RetryAfter: time.Millisecond,
		Fingerprint: func() string { fpMu.Lock(); defer fpMu.Unlock(); return fp }})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	waitFor(t, func() bool { n, ok := m.Current(); return ok && n.Transport == TransportWiFi })
	time.Sleep(30 * time.Millisecond)
	if s := m.Stats(); s.Refreshes != 1 {
		t.Fatalf("%d refreshes without a change", s.Refreshes)
	}
	fpMu.Lock()
	fp = "rmnet_data3 10.88.1.2/27"
	fpMu.Unlock()
	waitFor(t, func() bool { n, ok := m.Current(); return ok && n.Transport == TransportCellular })
	before := m.Stats().Refreshes
	m.Invalidate()
	waitFor(t, func() bool { return m.Stats().Refreshes > before })
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in 5 s")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// The resolver sends Go's queries to the default network's resolvers: the
// first for 127.0.0.1:53 (and any other address), the second for [::1]:53;
// without them to the fallback (with one warning) or nowhere. (What happens
// when a resolver cannot be dialed: resolver_test.go.)
func TestResolverSteering(t *testing.T) {
	var log bytes.Buffer
	m, _ := newTestMonitor(t, &log, nil, "api31", "api32")
	var got []string
	m.dialForTest = func(_ context.Context, network, address string) (net.Conn, error) {
		got = append(got, network+" "+address)
		return &fakeConn{read: func([]byte) (int, error) { return 0, errors.New("test: nothing to read") }}, nil
	}
	r := m.Resolver(PublicFallback)
	strict := m.Resolver(nil)
	ctx := context.Background()
	_ = m.Refresh(ctx)
	for _, a := range []string{"127.0.0.1:53", "[::1]:53", "192.0.2.1:53"} {
		_, _ = r.Dial(ctx, "udp", a)
	}
	want := []string{"udp [2001:db8:31::53]:53", "udp 10.88.0.53:53", "udp [2001:db8:31::53]:53"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("dialed %q, want %q", got, want)
	}
	_ = m.Refresh(ctx) // no default network
	got = nil
	if _, err := strict.Dial(ctx, "udp", "127.0.0.1:53"); !errors.Is(err, ErrNoResolver) || got != nil {
		t.Fatalf("strict resolver without a network: %v, dialed %q", err, got)
	}
	for range 3 {
		_, _ = r.Dial(ctx, "udp", "127.0.0.1:53")
	}
	if len(got) != 3 || got[0] != "udp 223.5.5.5:53" {
		t.Fatalf("fallback dialed %q", got)
	}
	if n := strings.Count(log.String(), "public fallback"); n != 1 {
		t.Fatalf("%d fallback warnings:\n%s", n, log.String())
	}
	if s := m.Stats(); s.Fallbacks != 3 {
		t.Fatalf("stats %+v", s)
	}
}

// End to end: Go's resolver works through the steered connections, over UDP
// (the connection stays a PacketConn) and TCP.
func TestResolverLookup(t *testing.T) {
	m, _ := newTestMonitor(t, &bytes.Buffer{}, nil, "api27")
	_ = m.Refresh(context.Background())
	answer := func(w dns.ResponseWriter, q *dns.Msg) {
		r := new(dns.Msg)
		r.SetReply(q)
		if q.Question[0].Qtype == dns.TypeA {
			rr, _ := dns.NewRR(q.Question[0].Name + " 60 IN A 192.0.2.77")
			r.Answer = append(r.Answer, rr)
		}
		_ = w.WriteMsg(r)
	}
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	us := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(answer)}
	ts := &dns.Server{Listener: ln, Handler: dns.HandlerFunc(answer)}
	go func() { _ = us.ActivateAndServe() }()
	go func() { _ = ts.ActivateAndServe() }()
	defer func() { _ = us.Shutdown(); _ = ts.Shutdown() }()
	var mu sync.Mutex
	var asked []string
	m.dialForTest = func(ctx context.Context, network, address string) (net.Conn, error) {
		mu.Lock()
		asked = append(asked, address)
		mu.Unlock()
		var d net.Dialer
		if network == "tcp" {
			return d.DialContext(ctx, network, ln.Addr().String())
		}
		return d.DialContext(ctx, network, pc.LocalAddr().String())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	addrs, err := m.Resolver(nil).LookupNetIP(ctx, "ip4", "example.test.")
	if err != nil || len(addrs) != 1 || addrs[0] != netip.MustParseAddr("192.0.2.77") {
		t.Fatalf("lookup: %v %v", addrs, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) == 0 || asked[0] != "202.106.0.20:53" {
		t.Fatalf("asked %q", asked)
	}
}
