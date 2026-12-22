//go:build http3

package encdnsprobe

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go/http3"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/proto"
)

// h3DoH serves DoH over HTTP/3 on a loopback UDP port with cert.
func h3DoH(t *testing.T, cert tls.Certificate, reqs *atomic.Int32) uint16 {
	t.Helper()
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	srv := &http3.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqs.Add(1)
			body, _ := io.ReadAll(r.Body)
			answerDoH(w, r, body)
		}),
		TLSConfig: http3.ConfigureTLSConfig(&tls.Config{Certificates: []tls.Certificate{cert}}),
	}
	go srv.Serve(udp)
	t.Cleanup(func() { srv.Close() })
	return netip.MustParseAddrPort(udp.LocalAddr().String()).Port()
}

// TestDoHHTTP3: the queries share one QUIC connection; the QUIC handshake is
// the connect phase (TLSMs 0).
func TestDoHHTTP3(t *testing.T) {
	ca := testcert.NewCA(t)
	var reqs atomic.Int32
	port := h3DoH(t, dohCert(t, ca), &reqs)
	r := newResolver(map[string][]string{"doh.test": {"127.0.0.1"}})
	for _, method := range []string{"post", "get"} {
		res, err := DoH(context.Background(), testEnv(t, r, ca.Pool), dohParams(fmt.Sprintf("https://doh.test:%d/dns-query", port), method, "3", 3))
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		if res.HTTP.Proto != "HTTP/3.0" || res.TLS == nil || res.TLS.ALPN != "h3" || !res.TLS.Verified || res.DNS.Rcode != "NOERROR" {
			t.Fatalf("%s: http %+v tls %+v dns %+v", method, res.HTTP, res.TLS, res.DNS)
		}
		if len(res.Queries) != 3 || res.Queries[0].Reused || !res.Queries[1].Reused || !res.Queries[2].Reused {
			t.Errorf("%s: queries = %+v", method, res.Queries)
		}
		if tm := res.Timing; tm.TLSMs != 0 || tm.ConnectMs <= 0 || tm.ColdMs != res.Queries[0].Ms || tm.FirstQueryMs <= 0 {
			t.Errorf("%s: timing = %+v", method, tm)
		}
		valid(t, "result-doh.json", res)
	}
}

// lateReuse is an HTTP/3 transport that calls every connection reused, as quic-go's does for a new one when the handshake
// is over before it looks.
type lateReuse struct{ http.RoundTripper }

func (l lateReuse) RoundTrip(req *http.Request) (*http.Response, error) {
	outer := httptrace.ContextClientTrace(req.Context())
	return l.RoundTripper.RoundTrip(req.WithContext(httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
		GotConn: func(ci httptrace.GotConnInfo) { ci.Reused = true; outer.GotConn(ci) },
	})))
}

// TestDoHHTTP3FirstQueryIsNeverReused: the connection opened for a query is reported as new, whatever the transport says.
func TestDoHHTTP3FirstQueryIsNeverReused(t *testing.T) {
	dial := newH3
	t.Cleanup(func() { newH3 = dial })
	newH3 = func(env Env, s *session, ap netip.AddrPort, cfg *tls.Config) (http.RoundTripper, func()) {
		rt, done := dial(env, s, ap, cfg)
		return lateReuse{rt}, done
	}
	ca := testcert.NewCA(t)
	var reqs atomic.Int32
	port := h3DoH(t, dohCert(t, ca), &reqs)
	r := newResolver(map[string][]string{"doh.test": {"127.0.0.1"}})
	res, err := DoH(context.Background(), testEnv(t, r, ca.Pool), dohParams(fmt.Sprintf("https://doh.test:%d/dns-query", port), "post", "3", 3))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Queries) != 3 || res.Queries[0].Reused || !res.Queries[1].Reused || !res.Queries[2].Reused {
		t.Errorf("queries = %+v, want the first on a new connection and the others on the same one", res.Queries)
	}
}

// TestDoHHTTP3Failures: a bad certificate, a refused address and a silent
// port fail as over TCP (no query listed before the QUIC handshake is done).
func TestDoHHTTP3Failures(t *testing.T) {
	ca, other := testcert.NewCA(t), testcert.NewCA(t)
	var reqs atomic.Int32
	port := h3DoH(t, dohCert(t, ca), &reqs)
	r := newResolver(map[string][]string{"doh.test": {"127.0.0.1"}})
	url := fmt.Sprintf("https://doh.test:%d/dns-query", port)

	res, err := DoH(context.Background(), testEnv(t, r, other.Pool), dohParams(url, "post", "3", 1))
	if !isFailure(err, proto.CodeTLSFailed, proto.ReasonTLSCertInvalid) || res == nil || res.TLS == nil || res.TLS.VerifyError != proto.VerifyUnknownAuthority ||
		len(res.Queries) != 0 {
		t.Fatalf("certificate: %+v, %v", res, err)
	}

	env := testEnv(t, r, ca.Pool)
	env.Guard = &flipGuard{inner: netguardtest.Loopback(t, lo)}
	res, err = DoH(context.Background(), env, dohParams(url, "post", "3", 1))
	if !netguard.IsBlocked(err) || res == nil || res.Server.IP != "" || len(res.Queries) != 0 {
		t.Fatalf("refused: %+v, %v", res, err)
	}
	if n := reqs.Load(); n != 0 {
		t.Errorf("%d requests reached the server", n)
	}

	silent, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	_, err = DoH(ctx, testEnv(t, r, ca.Pool), dohParams(fmt.Sprintf("https://doh.test:%d/", netip.MustParseAddrPort(silent.LocalAddr().String()).Port()), "post", "3", 1))
	<-ctx.Done()
	wantReason(t, "silent", ctx, err, proto.CodeHTTPFailed, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonConnectTimeout)
}

// TestDoHHTTP3ReceiveWindows: the QUIC receive windows are as small as
// HTTP/2's buffers.
func TestDoHHTTP3ReceiveWindows(t *testing.T) {
	rt, closeRT := dialH3(Env{}, &session{}, netip.MustParseAddrPort("127.0.0.1:443"), &tls.Config{})
	defer closeRT()
	qc := rt.(*h3RoundTripper).tr.QUICConfig
	if qc == nil || qc.InitialStreamReceiveWindow != streamWindow || qc.MaxStreamReceiveWindow != streamWindow ||
		qc.InitialConnectionReceiveWindow != connWindow || qc.MaxConnectionReceiveWindow != connWindow {
		t.Fatalf("quic config = %+v", qc)
	}
}
