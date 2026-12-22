package upgrade

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/proto"
)

var loopback = netip.MustParseAddr("127.0.0.1")

// tableResolver answers from a table and records every lookup.
type tableResolver struct {
	mu      sync.Mutex
	answers map[string][]netip.Addr
	lookups []string
}

func (r *tableResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lookups = append(r.lookups, host)
	if a, ok := r.answers[host]; ok {
		return a, nil
	}
	return nil, errors.New("no such host: " + host)
}

func (r *tableResolver) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.lookups)
}

// failedWith applies up and checks that it failed as reason, that nothing was
// installed or left behind, and that the version is blocked for an hour like
// every failed version. It returns the error of Apply.
func failedWith(t *testing.T, f *fixture, u *Upgrader, up proto.Upgrade, reason string) error {
	t.Helper()
	restart, err := u.Apply(context.Background(), up)
	if restart || err == nil {
		t.Fatalf("restart=%v err=%v, want a failed download", restart, err)
	}
	if r := u.Report(); r == nil || r.Outcome != proto.UpgradeFailed || r.Reason != reason {
		t.Fatalf("report = %+v, want failed/%s", r, reason)
	}
	st, _ := LoadState(f.bin)
	if st.Current != nil || st.Pending != nil || !st.IsBlockedFrom(up.Version, up.URL, f.now.Add(59*time.Minute)) {
		t.Fatalf("state = %+v: a failed download blocks the version for an hour and installs nothing", st)
	}
	if s := strays(t, f.bin, st); len(s) != 0 {
		t.Fatalf("leftover files: %v", s)
	}
	return err
}

// With a Checker the download dials the address netguard.Resolve returned.
func TestGuardedDownloadReachesAnAllowedAddress(t *testing.T) {
	f := newFixture(t)
	up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
	o := f.options(f.self, proto.ChannelStable)
	o.Checker = netguardtest.Loopback(t, loopback)
	restart, err := New(o).Apply(context.Background(), up)
	if err != nil || !restart {
		t.Fatalf("Apply = %v, %v", restart, err)
	}
	if n := f.dl.count("/dl/a"); n != 1 {
		t.Fatalf("%d downloads, want 1", n)
	}
}

// A plain guard refuses loopback: the download fails as download_failed
// (blocked for an hour) and the server never sees a request.
func TestGuardedDownloadRefusesABlockedAddress(t *testing.T) {
	f := newFixture(t)
	up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
	o := f.options(f.self, proto.ChannelStable)
	o.Checker = netguardtest.Guard(t, netguard.LocalNets{})
	err := failedWith(t, f, New(o), up, "download_failed")
	if !netguard.IsBlocked(err) {
		t.Fatalf("err = %v, want a netguard.BlockedError", err)
	}
	if n := f.dl.count("/dl/a"); n != 0 {
		t.Fatalf("the blocked address was contacted %d times", n)
	}
}

// Without a Checker nothing changes: the client dials the host as before.
func TestDownloadWithoutCheckerIsUnguarded(t *testing.T) {
	f := newFixture(t)
	up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
	if restart, err := f.upgrader(f.self).Apply(context.Background(), up); err != nil || !restart {
		t.Fatalf("Apply = %v, %v", restart, err)
	}
}

// dlName is the host name of the by-name download tests. Its certificate names
// it and nothing else: no IP address, so verifying the connection against the
// IP that was dialed (instead of the name in the URL) fails.
const dlName = "dl.example.test"

// namedDL starts the fixture's download server with a certificate for dlName
// only, listening on listen ("" = 127.0.0.1; a skip if the host cannot listen
// there), and returns the options and the upgrade for a download from
// https://dl.example.test:<port>/dl/a, with the resolver answering answers.
func namedDL(t *testing.T, listen string, answers ...netip.Addr) (*fixture, Options, proto.Upgrade, *tableResolver) {
	t.Helper()
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, dlName)
	f := newFixture(t)
	f.dl = newDLWith(t, func(h http.Handler) *httptest.Server {
		srv := httptest.NewUnstartedServer(h)
		if listen != "" {
			l, err := net.Listen("tcp", listen)
			if err != nil {
				t.Fatalf("cannot listen on %s (the CI containers have ::1 on their loopback): %v", listen, err)
			}
			srv.Listener.Close()
			srv.Listener = l
		}
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
		srv.StartTLS()
		return srv
	})
	u, err := url.Parse(f.dl.URL)
	if err != nil {
		t.Fatal(err)
	}
	origin := "https://" + net.JoinHostPort(dlName, u.Port())
	up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
	up.URL = origin + "/dl/a" // the signature does not cover the URL
	res := &tableResolver{answers: map[string][]netip.Addr{dlName: answers}}
	o := f.options(f.self, proto.ChannelStable)
	o.HTTP = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: ca.Pool}}}
	o.AllowedOrigin = origin
	o.Resolver = res
	return f, o, up, res
}

// The name is resolved once, the answer checked, and the connection made to
// exactly that address; the certificate is verified against the name of the URL
// (it carries no IP address, so a verification against the dialed IP fails).
func TestGuardedDownloadResolvesThenDialsTheCheckedAddress(t *testing.T) {
	f, o, up, res := namedDL(t, "", loopback)
	o.Checker = netguardtest.Loopback(t, loopback)
	restart, err := New(o).Apply(context.Background(), up)
	if err != nil || !restart {
		t.Fatalf("Apply = %v, %v", restart, err)
	}
	if n := res.count(); n != 1 {
		t.Fatalf("%d lookups, want 1", n)
	}
	if n := f.dl.count("/dl/a"); n != 1 {
		t.Fatalf("%d downloads, want 1", n)
	}
}

// One blocked answer refuses the whole name, even when another answer is
// public. The public address is not dialed either.
func TestGuardedDownloadRefusesANameWithABlockedAnswer(t *testing.T) {
	public := netip.MustParseAddr("93.184.215.14")
	f, o, up, res := namedDL(t, "", public, loopback)
	o.Checker = netguardtest.Guard(t, netguard.LocalNets{})
	err := failedWith(t, f, New(o), up, "download_failed")
	if !netguard.IsBlocked(err) {
		t.Fatalf("err = %v, want a netguard.BlockedError", err)
	}
	if res.count() != 1 || f.dl.count("/dl/a") != 0 {
		t.Fatalf("lookups = %d, downloads = %d", res.count(), f.dl.count("/dl/a"))
	}
}

// A fake-ip resolver (OpenClash answers from 198.18.0.0/15) makes the
// production guard refuse the center's host. The download fails as
// download_failed, and the error chain keeps the *netguard.BlockedError with its
// reason, so that the agent can explain it in its status.
func TestGuardedDownloadKeepsTheBlockedErrorOfAReservedAnswer(t *testing.T) {
	fake := netip.MustParseAddr("198.18.0.1")
	f, o, up, res := namedDL(t, "", fake)
	o.Checker = netguardtest.Guard(t, netguard.LocalNets{})
	err := failedWith(t, f, New(o), up, "download_failed")
	var be *netguard.BlockedError
	if !errors.As(err, &be) || be.Reason != netguard.ReasonReserved || be.IP != fake || be.Host != dlName {
		t.Fatalf("err = %v, want a *netguard.BlockedError with ReasonReserved for %s", err, fake)
	}
	if res.count() != 1 || f.dl.count("/dl/a") != 0 {
		t.Fatalf("lookups = %d, downloads = %d", res.count(), f.dl.count("/dl/a"))
	}
}

// A name that does not resolve fails the download like any network error.
func TestGuardedDownloadFailsWhenTheNameDoesNotResolve(t *testing.T) {
	f, o, up, _ := namedDL(t, "")
	o.Resolver = &tableResolver{}
	o.Checker = netguardtest.Loopback(t, loopback)
	err := failedWith(t, f, New(o), up, "download_failed")
	var re *netguard.ResolveError
	if !errors.As(err, &re) {
		t.Fatalf("err = %v, want a netguard.ResolveError", err)
	}
}

// 127.0.0.2 is loopback too, but nothing listens on it: the connection is
// refused at once, which stands for an IPv4 address that cannot be reached.
var (
	deadV4 = netip.MustParseAddr("127.0.0.2")
	loopV6 = netip.MustParseAddr("::1")
)

// An IPv6-only node has an IPv4 answer it cannot reach: the family-0 address is
// tried first, and when that connection fails the IPv6 answer (checked again by
// netguard.Resolve) is dialed. The name is never dialed.
func TestGuardedDownloadFallsBackToIPv6(t *testing.T) {
	f, o, up, res := namedDL(t, "[::1]:0", deadV4, loopV6)
	o.Checker = netguardtest.Loopback(t, deadV4, loopV6)
	restart, err := New(o).Apply(context.Background(), up)
	if err != nil || !restart {
		t.Fatalf("Apply = %v, %v", restart, err)
	}
	if n := res.count(); n != 2 {
		t.Fatalf("%d lookups, want 2 (family 0, then family 6)", n)
	}
	if n := f.dl.count("/dl/a"); n != 1 {
		t.Fatalf("%d downloads, want 1", n)
	}
}

// A name with only an IPv6 answer needs no fallback: family 0 returns it.
func TestGuardedDownloadIPv6OnlyName(t *testing.T) {
	f, o, up, res := namedDL(t, "[::1]:0", loopV6)
	o.Checker = netguardtest.Loopback(t, loopV6)
	restart, err := New(o).Apply(context.Background(), up)
	if err != nil || !restart {
		t.Fatalf("Apply = %v, %v", restart, err)
	}
	if res.count() != 1 || f.dl.count("/dl/a") != 1 {
		t.Fatalf("lookups = %d, downloads = %d", res.count(), f.dl.count("/dl/a"))
	}
}

// Both families fail: the download fails as download_failed (blocked for an
// hour) and the error tells about both attempts.
func TestGuardedDownloadFailsWhenBothFamiliesFail(t *testing.T) {
	f, o, up, res := namedDL(t, "", deadV4, loopV6) // the server is on 127.0.0.1 only
	o.Checker = netguardtest.Loopback(t, deadV4, loopV6)
	err := failedWith(t, f, New(o), up, "download_failed")
	if res.count() != 2 || f.dl.count("/dl/a") != 0 {
		t.Fatalf("lookups = %d, downloads = %d", res.count(), f.dl.count("/dl/a"))
	}
	for _, want := range []string{"127.0.0.2", "::1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention the attempt at %s", err, want)
		}
	}
}

// An unreachable IPv4 address and no IPv6 answer: the first error stands.
func TestGuardedDownloadFallbackNeedsAnIPv6Answer(t *testing.T) {
	f, o, up, _ := namedDL(t, "", deadV4)
	o.Checker = netguardtest.Loopback(t, deadV4)
	err := failedWith(t, f, New(o), up, "download_failed")
	if !strings.Contains(err.Error(), "127.0.0.2") {
		t.Errorf("error %q does not mention the IPv4 attempt", err)
	}
}

// onceChecker accepts each address the first time it is asked (the answer
// check of netguard.Resolve) and blocks it afterwards (the check on the
// socket): a block at connect time.
type onceChecker struct {
	mu   sync.Mutex
	seen map[netip.Addr]bool
}

func (c *onceChecker) Check(ip netip.Addr) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen[ip] {
		return &netguard.BlockedError{IP: ip, Reason: netguard.ReasonBlocklist}
	}
	if c.seen == nil {
		c.seen = map[netip.Addr]bool{}
	}
	c.seen[ip] = true
	return nil
}

// A connection refused by the guard is final: the IPv6 answer is not tried.
func TestGuardedDownloadDoesNotFallBackAfterABlock(t *testing.T) {
	f, o, up, res := namedDL(t, "", deadV4, loopV6)
	o.Checker = &onceChecker{}
	err := failedWith(t, f, New(o), up, "download_failed")
	if !netguard.IsBlocked(err) {
		t.Fatalf("err = %v, want a netguard.BlockedError", err)
	}
	if n := res.count(); n != 1 {
		t.Fatalf("%d lookups, want 1: a blocked connection must not lead to another try", n)
	}
}

// With a Checker, an environment proxy or a Proxy on the supplied transport
// must not take the connection elsewhere: the checked address is dialed.
func TestGuardedDownloadIgnoresProxy(t *testing.T) {
	f := newFixture(t)
	up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
	tr := f.dl.Client().Transport.(*http.Transport).Clone()
	dead, _ := url.Parse("http://127.0.0.1:1") // nothing listens here
	tr.Proxy = http.ProxyURL(dead)
	o := f.options(f.self, proto.ChannelStable)
	o.HTTP = &http.Client{Transport: tr}
	o.Checker = netguardtest.Loopback(t, loopback)
	restart, err := New(o).Apply(context.Background(), up)
	if err != nil || !restart {
		t.Fatalf("Apply = %v, %v", restart, err)
	}
}

type noTransport struct{}

func (noTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("must not be called")
}

// A Checker cannot be applied to a transport that is not an *http.Transport:
// refuse the download rather than download unguarded.
func TestGuardedDownloadFailsClosedOnAForeignTransport(t *testing.T) {
	f := newFixture(t)
	up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
	o := f.options(f.self, proto.ChannelStable)
	o.HTTP = &http.Client{Transport: noTransport{}}
	o.Checker = netguardtest.Loopback(t, loopback)
	failedWith(t, f, New(o), up, "download_failed")
	if n := f.dl.count("/dl/a"); n != 0 {
		t.Fatalf("%d downloads", n)
	}
}

// A Checker with no HTTP client at all: the default client is guarded too.
func TestGuardedDownloadWithDefaultClient(t *testing.T) {
	f := newFixture(t)
	up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
	o := f.options(f.self, proto.ChannelStable)
	o.HTTP = nil
	o.Checker = netguardtest.Guard(t, netguard.LocalNets{})
	err := failedWith(t, f, New(o), up, "download_failed")
	if !netguard.IsBlocked(err) {
		t.Fatalf("err = %v, want a netguard.BlockedError", err)
	}
}
