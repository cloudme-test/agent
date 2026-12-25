package encdnsprobe

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/proto"
)

// seen is what a DoH server received.
type seen struct {
	method, rawQuery, accept, ua, contentType string
	body                                      []byte
}

// dohServer is a DNS over HTTPS server on 127.0.0.1 for doh.test and
// 127.0.0.1.
type dohServer struct {
	port  uint16
	conns atomic.Int32 // TCP connections accepted
	reqs  atomic.Int32

	mu  sync.Mutex
	got []seen
}

func (s *dohServer) requests() []seen {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]seen(nil), s.got...)
}

// startDoH serves handle (the n-th request from 1, its body read) over TLS
// with cert; protos are the server's ALPN protocols (nil: none at all).
func startDoH(t *testing.T, cert tls.Certificate, protos []string, handle func(n int, w http.ResponseWriter, r *http.Request, body []byte)) *dohServer {
	t.Helper()
	s := &dohServer{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.got = append(s.got, seen{r.Method, r.URL.RawQuery, r.Header.Get("Accept"), r.UserAgent(), r.Header.Get("Content-Type"), body})
		s.mu.Unlock()
		handle(int(s.reqs.Add(1)), w, r, body)
	}))
	srv.Config.ConnState = func(_ net.Conn, st http.ConnState) {
		if st == http.StateNew {
			s.conns.Add(1)
		}
	}
	// A listener of our own: httptest's StartTLS always offers h2 and http/1.1.
	srv.Listener = tls.NewListener(srv.Listener, &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: protos})
	srv.Config.Protocols = new(http.Protocols)
	srv.Config.Protocols.SetHTTP1(true)
	srv.Config.Protocols.SetHTTP2(true)
	srv.Start()
	t.Cleanup(srv.Close)
	s.port = netip.MustParseAddrPort(srv.Listener.Addr().String()).Port()
	return s
}

// answerDoH answers like a resolver: the query from the body (POST) or from
// ?dns= (GET), or for a JSON API request (Accept) the answer for ?name=.
func answerDoH(w http.ResponseWriter, r *http.Request, body []byte, opts ...dns.EDNS0) {
	if r.Header.Get("Accept") == "application/dns-json" {
		name := r.URL.Query().Get("name")
		w.Header().Set("Content-Type", "application/dns-json")
		fmt.Fprintf(w, `{"Status":0,"TC":false,"RD":true,"RA":true,"AD":true,"CD":%v,"Question":[{"name":%q,"type":1}],`+
			`"Answer":[{"name":%q,"type":1,"TTL":60,"data":"93.184.215.14"},{"name":%q,"type":65280,"TTL":5,"data":"x"}]}`,
			r.URL.Query().Get("cd") == "1", name, name+".", name+".")
		return
	}
	wire := body
	if r.Method == http.MethodGet {
		wire, _ = base64.RawURLEncoding.DecodeString(r.URL.Query().Get("dns"))
	}
	q := new(dns.Msg)
	if q.Unpack(wire) != nil {
		http.Error(w, "bad query", http.StatusBadRequest)
		return
	}
	b, _ := reply(q, opts...).Pack()
	w.Header().Set("Content-Type", "application/dns-message")
	w.Header().Set("Alt-Svc", `h3=":443"; ma=86400, h3-29=":443"`)
	w.Write(b)
}

func okDoH(_ int, w http.ResponseWriter, r *http.Request, body []byte) { answerDoH(w, r, body) }

func dohParams(url, method, version string, count int) proto.DoHParams {
	return proto.DoHParams{URL: url, Method: method, HTTPVersion: version, EncQuery: encQuery(count)}
}

func dohCert(t *testing.T, ca *testcert.CA) tls.Certificate {
	return ca.Leaf(t, time.Time{}, time.Time{}, "doh.test", "127.0.0.1")
}

var bothProtos = []string{"h2", "http/1.1"}

// TestDoHMethodsAndVersions: post, get and json over auto, 1.1 and 2; count
// queries on one connection (Reused after the first), the request as the
// method wants it (headers, ?dns= of the ID-0 message, the JSON parameters,
// the URL's own parameters kept and the probe's replaced), and the result.
func TestDoHMethodsAndVersions(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := dohCert(t, ca)
	for _, method := range []string{"post", "get", "json"} {
		for _, c := range []struct{ version, proto, alpn string }{
			{"auto", "HTTP/2.0", "h2"}, {"2", "HTTP/2.0", "h2"}, {"1.1", "HTTP/1.1", "http/1.1"},
		} {
			name := method + " " + c.version
			srv := startDoH(t, cert, bothProtos, okDoH)
			r := newResolver(map[string][]string{"doh.test": {"127.0.0.1"}})
			p := dohParams(fmt.Sprintf("https://doh.test:%d/dns-query?x=1&dns=old&name=old", srv.port), method, c.version, 3)
			p.CD = true
			res, err := DoH(context.Background(), testEnv(t, r, ca.Pool), p)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if len(res.Queries) != 3 || res.Queries[0].Reused || !res.Queries[1].Reused || !res.Queries[2].Reused {
				t.Fatalf("%s: queries = %+v", name, res.Queries)
			}
			for i, q := range res.Queries {
				if q.Ms <= 0 || q.Rcode != "NOERROR" {
					t.Errorf("%s: query %d = %+v", name, i, q)
				}
			}
			if srv.conns.Load() != 1 || srv.reqs.Load() != 3 || r.count("doh.test") != 1 {
				t.Errorf("%s: %d connections, %d requests, %d lookups; want 1, 3, 1", name, srv.conns.Load(), srv.reqs.Load(), r.count("doh.test"))
			}
			h := res.HTTP
			wantCT := "application/dns-message"
			if method == "json" {
				wantCT = "application/dns-json"
			}
			if h == nil || h.Status != 200 || h.Proto != c.proto || h.ContentType != wantCT || h.BodyBytes <= 0 || h.AltSvcH3 != (method != "json") {
				t.Errorf("%s: http = %+v", name, h)
			}
			if res.TLS == nil || !res.TLS.Verified || res.TLS.ALPN != c.alpn || res.TLS.LeafSPKI != spki(t, cert) {
				t.Errorf("%s: tls = %+v", name, res.TLS)
			}
			if res.Server != (proto.EncDNSServer{Host: "doh.test", IP: "127.0.0.1", Port: int(srv.port), SNI: "doh.test"}) {
				t.Errorf("%s: server = %+v", name, res.Server)
			}
			d := res.DNS
			if d == nil || d.Rcode != "NOERROR" || len(d.Answers) == 0 || d.Answers[0].Data != "93.184.215.14" || d.Bytes != int(h.BodyBytes) {
				t.Fatalf("%s: dns = %+v", name, d)
			}
			if tm := res.Timing; tm.ColdMs != res.Queries[0].Ms || tm.ConnectMs <= 0 || tm.TLSMs <= 0 ||
				tm.FirstQueryMs <= 0 || tm.FirstQueryMs >= tm.ColdMs || tm.TotalMs < tm.ColdMs {
				t.Errorf("%s: timing = %+v", name, tm)
			}
			for i, s := range srv.requests() {
				if s.ua != testUA {
					t.Errorf("%s: request %d User-Agent %q", name, i, s.ua)
				}
				q, _ := url.ParseQuery(s.rawQuery)
				switch method {
				case "post":
					if s.method != "POST" || s.contentType != "application/dns-message" || s.accept != "application/dns-message" ||
						s.rawQuery != "x=1&dns=old&name=old" || len(s.body) == 0 {
						t.Errorf("%s: request %d = %+v", name, i, s)
					}
				case "get":
					wire, err := base64.RawURLEncoding.DecodeString(q.Get("dns"))
					m := new(dns.Msg)
					if s.method != "GET" || s.accept != "application/dns-message" || err != nil || m.Unpack(wire) != nil || m.Id != 0 ||
						len(q["dns"]) != 1 || !strings.HasPrefix(s.rawQuery, "x=1&name=old&dns=") || strings.Contains(q.Get("dns"), "=") {
						t.Errorf("%s: request %d = %+v", name, i, s)
					}
				case "json":
					if s.method != "GET" || s.accept != "application/dns-json" ||
						s.rawQuery != "x=1&dns=old&name=example.com&type=A&cd=1" {
						t.Errorf("%s: request %d = %+v", name, i, s)
					}
				}
			}
			valid(t, "result-doh.json", res)
		}
	}
}

// TestDoHJSONAnswer: the JSON API's status, flags and record types.
func TestDoHJSONAnswer(t *testing.T) {
	ca := testcert.NewCA(t)
	srv := startDoH(t, dohCert(t, ca), bothProtos, func(_ int, w http.ResponseWriter, r *http.Request, body []byte) {
		if r.URL.Query().Get("do") != "1" {
			http.Error(w, "do missing", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		fmt.Fprint(w, `{"Status":3,"TC":true,"RD":true,"RA":true,"AD":false,"CD":false,"Answer":[{"name":"x.example.com.","type":5,"TTL":7,"data":"y.example.com."}]}`)
	})
	p := dohParams(fmt.Sprintf("https://127.0.0.1:%d/resolve", srv.port), "json", "auto", 1)
	p.DO = true
	res, err := DoH(context.Background(), testEnv(t, newResolver(nil), ca.Pool), p)
	if err != nil {
		t.Fatal(err)
	}
	d := res.DNS
	if d.Rcode != "NXDOMAIN" || strings.Join(d.Flags, " ") != "tc rd ra" || len(d.Answers) != 1 ||
		d.Answers[0] != (proto.DNSRecord{Name: "x.example.com.", Type: "CNAME", TTL: 7, Data: "y.example.com."}) || res.Server.SNI != "" {
		t.Fatalf("json answer = %+v server %+v", d, res.Server)
	}
	valid(t, "result-doh.json", res)
}

// TestDoHConnectionClose: a server that closes the connection after every
// answer gets a new connection per query (Reused false), and every
// connection goes to the one address looked up once (no rebinding).
func TestDoHConnectionClose(t *testing.T) {
	ca := testcert.NewCA(t)
	srv := startDoH(t, dohCert(t, ca), []string{"http/1.1"}, func(_ int, w http.ResponseWriter, r *http.Request, body []byte) {
		w.Header().Set("Connection", "close")
		answerDoH(w, r, body)
	})
	r := newResolver(map[string][]string{"doh.test": {"127.0.0.1", "10.0.0.1"}}) // a second lookup would rebind
	res, err := DoH(context.Background(), testEnv(t, r, ca.Pool), dohParams(fmt.Sprintf("https://doh.test:%d/dns-query", srv.port), "post", "auto", 3))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Queries) != 3 || srv.conns.Load() != 3 || r.count("doh.test") != 1 {
		t.Fatalf("queries %+v over %d connections with %d lookups", res.Queries, srv.conns.Load(), r.count("doh.test"))
	}
	for i, q := range res.Queries {
		if q.Reused || q.Ms <= 0 || q.Rcode != "NOERROR" {
			t.Errorf("query %d = %+v, want answered on a new connection", i, q)
		}
	}
	if res.HTTP.Proto != "HTTP/1.1" {
		t.Errorf("proto %q", res.HTTP.Proto)
	}
}

// TestDoHBadCertificates: no request is sent (no query listed, as DoT);
// tls_failed / tls_cert_invalid with the certificate in the result.
func TestDoHBadCertificates(t *testing.T) {
	ca, other := testcert.NewCA(t), testcert.NewCA(t)
	cert := dohCert(t, ca)
	srv := startDoH(t, cert, bothProtos, okDoH)
	r := newResolver(map[string][]string{"doh.test": {"127.0.0.1"}, "other.test": {"127.0.0.1"}})
	for _, c := range []struct {
		name, host string
		roots      *testcert.CA
		want       string
	}{
		{"unknown authority", "doh.test", other, proto.VerifyUnknownAuthority},
		{"name mismatch", "other.test", ca, proto.VerifyNameMismatch},
	} {
		for _, version := range []string{"auto", "1.1", "2"} {
			res, err := DoH(context.Background(), testEnv(t, r, c.roots.Pool), dohParams(fmt.Sprintf("https://%s:%d/dns-query", c.host, srv.port), "post", version, 2))
			if !isFailure(err, proto.CodeTLSFailed, proto.ReasonTLSCertInvalid) {
				t.Fatalf("%s %s: err = %v", c.name, version, err)
			}
			if res == nil || res.TLS == nil || res.TLS.Verified || res.TLS.VerifyError != c.want || res.TLS.LeafSPKI != spki(t, cert) ||
				res.HTTP != nil || res.DNS != nil || len(res.Queries) != 0 || res.Server.IP != "127.0.0.1" {
				t.Fatalf("%s %s: partial result = %+v", c.name, version, res)
			}
			valid(t, "result-doh.json", res)
		}
	}
	if n := srv.reqs.Load(); n != 0 {
		t.Errorf("%d requests reached the server", n)
	}
}

// TestDoHAnswersThatAreNot: a status other than 200 (a redirect too, never
// followed) is doh_status, a 200 that is not a DNS answer doh_not_dns, a DNS
// type with a broken body dns_malformed; each with the HTTP part.
func TestDoHAnswersThatAreNot(t *testing.T) {
	ca := testcert.NewCA(t)
	var redirected atomic.Int32
	target := startDoH(t, dohCert(t, ca), bothProtos, func(_ int, w http.ResponseWriter, r *http.Request, body []byte) {
		redirected.Add(1)
		answerDoH(w, r, body)
	})
	big := strings.Repeat("x", maxBody+10)
	cases := []struct {
		name, method string
		handle       func(w http.ResponseWriter, r *http.Request, body []byte)
		code         proto.ErrorCode
		reason       proto.FailReason
		status       int
	}{
		{"503", "post", func(w http.ResponseWriter, r *http.Request, body []byte) {
			http.Error(w, "busy", http.StatusServiceUnavailable)
		}, proto.CodeHTTPFailed, proto.ReasonDoHStatus, 503},
		{"redirect", "get", func(w http.ResponseWriter, r *http.Request, body []byte) {
			http.Redirect(w, r, fmt.Sprintf("https://127.0.0.1:%d/dns-query?%s", target.port, r.URL.RawQuery), http.StatusFound)
		}, proto.CodeHTTPFailed, proto.ReasonDoHStatus, 302},
		{"block page", "post", func(w http.ResponseWriter, r *http.Request, body []byte) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<html>blocked</html>")
		}, proto.CodeHTTPFailed, proto.ReasonDoHNotDNS, 200},
		{"no content type", "post", func(w http.ResponseWriter, r *http.Request, body []byte) {
			w.Header()["Content-Type"] = nil
			w.Write([]byte{0, 1, 2})
		}, proto.CodeHTTPFailed, proto.ReasonDoHNotDNS, 200},
		{"json for wire", "post", func(w http.ResponseWriter, r *http.Request, body []byte) {
			w.Header().Set("Content-Type", "application/dns-json")
			fmt.Fprint(w, `{"Status":0}`)
		}, proto.CodeHTTPFailed, proto.ReasonDoHNotDNS, 200},
		{"wire for json", "json", func(w http.ResponseWriter, r *http.Request, body []byte) {
			w.Header().Set("Content-Type", "application/dns-message")
			w.Write([]byte{0})
		}, proto.CodeHTTPFailed, proto.ReasonDoHNotDNS, 200},
		{"garbage", "post", func(w http.ResponseWriter, r *http.Request, body []byte) {
			w.Header().Set("Content-Type", "application/dns-message")
			fmt.Fprint(w, "not a dns message")
		}, proto.CodeDNSFailed, proto.ReasonDNSMalformed, 200},
		{"other question", "get", func(w http.ResponseWriter, r *http.Request, body []byte) {
			q := new(dns.Msg)
			wire, _ := base64.RawURLEncoding.DecodeString(r.URL.Query().Get("dns"))
			q.Unpack(wire)
			m := reply(q)
			m.Question[0].Name = "example.net."
			b, _ := m.Pack()
			w.Header().Set("Content-Type", "application/dns-message")
			w.Write(b)
		}, proto.CodeDNSFailed, proto.ReasonDNSMalformed, 200},
		{"json without status", "json", func(w http.ResponseWriter, r *http.Request, body []byte) {
			w.Header().Set("Content-Type", "application/dns-json")
			fmt.Fprint(w, `{"Answer":[]}`)
		}, proto.CodeDNSFailed, proto.ReasonDNSMalformed, 200},
		{"too large", "post", func(w http.ResponseWriter, r *http.Request, body []byte) {
			w.Header().Set("Content-Type", "application/dns-message")
			fmt.Fprint(w, big)
		}, proto.CodeDNSFailed, proto.ReasonDNSMalformed, 200},
	}
	for _, c := range cases {
		srv := startDoH(t, dohCert(t, ca), bothProtos, func(_ int, w http.ResponseWriter, r *http.Request, body []byte) { c.handle(w, r, body) })
		res, err := DoH(context.Background(), testEnv(t, newResolver(nil), ca.Pool), dohParams(fmt.Sprintf("https://127.0.0.1:%d/dns-query", srv.port), c.method, "auto", 3))
		wantReason(t, c.name, context.Background(), err, proto.CodeHTTPFailed, proto.StatusFailed, c.code, c.reason)
		if res == nil || res.HTTP == nil || res.HTTP.Status != c.status || res.DNS != nil || res.TLS == nil ||
			len(res.Queries) != 1 || res.Queries[0].Ms != -1 {
			t.Fatalf("%s: partial result = %+v (http %+v)", c.name, res, res.HTTP)
		}
		if n := srv.reqs.Load(); n != 1 {
			t.Errorf("%s: %d requests, want 1 (none after a failed one)", c.name, n)
		}
		valid(t, "result-doh.json", res)
	}
	if n := redirected.Load(); n != 0 {
		t.Errorf("the redirect was followed %d times", n)
	}
	// The size cap and the content type of the HTTP part.
	srv := startDoH(t, dohCert(t, ca), bothProtos, func(_ int, w http.ResponseWriter, r *http.Request, body []byte) {
		w.Header().Set("Content-Type", "application/dns-message; x="+strings.Repeat("y", 300))
		fmt.Fprint(w, big)
	})
	res, _ := DoH(context.Background(), testEnv(t, newResolver(nil), ca.Pool), dohParams(fmt.Sprintf("https://127.0.0.1:%d/", srv.port), "post", "auto", 1))
	if res.HTTP.BodyBytes != maxBody || len(res.HTTP.ContentType) != maxContentType {
		t.Errorf("http part = body %d, content type of %d bytes", res.HTTP.BodyBytes, len(res.HTTP.ContentType))
	}
	// Parameters and case of the media type do not matter.
	srv = startDoH(t, dohCert(t, ca), bothProtos, func(_ int, w http.ResponseWriter, r *http.Request, body []byte) {
		q := new(dns.Msg)
		q.Unpack(body)
		b, _ := reply(q).Pack()
		w.Header().Set("Content-Type", " Application/DNS-Message ; charset=binary")
		w.Write(b)
	})
	if _, err := DoH(context.Background(), testEnv(t, newResolver(nil), ca.Pool), dohParams(fmt.Sprintf("https://127.0.0.1:%d/", srv.port), "post", "auto", 1)); err != nil {
		t.Errorf("media type with parameters: %v", err)
	}
}

// TestDoHLaterQueryFails: a failed later query is -1 and ends the queries;
// the task stays ok.
func TestDoHLaterQueryFails(t *testing.T) {
	ca := testcert.NewCA(t)
	srv := startDoH(t, dohCert(t, ca), bothProtos, func(n int, w http.ResponseWriter, r *http.Request, body []byte) {
		if n > 1 {
			http.Error(w, "busy", http.StatusInternalServerError)
			return
		}
		answerDoH(w, r, body)
	})
	res, err := DoH(context.Background(), testEnv(t, newResolver(nil), ca.Pool), dohParams(fmt.Sprintf("https://127.0.0.1:%d/dns-query", srv.port), "get", "2", 4))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Queries) != 2 || res.Queries[1].Ms != -1 || !res.Queries[1].Reused || res.HTTP.Status != 200 || res.DNS == nil {
		t.Fatalf("queries %+v http %+v", res.Queries, res.HTTP)
	}
	if n := srv.reqs.Load(); n != 2 {
		t.Errorf("%d requests, want 2", n)
	}
}

// TestDoHLaterQueryRunsOutOfTime: a later query without an answer ends
// before the task's deadline (laterDeadline; here half the task's time before
// it, wideLaterMargin), so the task is ok when DoH returns (its context has not
// ended: the executor would report timeout otherwise) with the first answer,
// and that query is -1; no query follows it. Over HTTP/1.1 and HTTP/2, and over
// HTTP/1.1 also with a response that is no answer and has no end.
func TestDoHLaterQueryRunsOutOfTime(t *testing.T) {
	wideLaterMargin(t)
	ca := testcert.NewCA(t)
	for _, version := range []string{"1.1", "2", "1.1, 101"} {
		version, switching := strings.CutSuffix(version, ", 101")
		release := make(chan struct{})
		srv := startDoH(t, dohCert(t, ca), bothProtos, func(n int, w http.ResponseWriter, r *http.Request, body []byte) {
			if n > 1 {
				if switching {
					c, _, err := http.NewResponseController(w).Hijack()
					if err != nil {
						t.Errorf("hijack: %v", err)
						return
					}
					defer c.Close()
					_, _ = io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: x\r\n\r\n")
					<-release
					return
				}
				select {
				case <-r.Context().Done():
				case <-release:
				}
				return
			}
			answerDoH(w, r, body)
		})
		t.Cleanup(func() { close(release) }) // before the server's Close, which waits for the handler
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		t.Cleanup(cancel)
		res, err := DoH(ctx, testEnv(t, newResolver(nil), ca.Pool), dohParams(fmt.Sprintf("https://127.0.0.1:%d/dns-query", srv.port), "post", version, 3))
		if err != nil || ctx.Err() != nil {
			t.Fatalf("%s: err %v, context %v; want ok before the task's deadline", version, err, ctx.Err())
		}
		if len(res.Queries) != 2 || res.Queries[0].Ms <= 0 || res.Queries[1].Ms != -1 || !res.Queries[1].Reused ||
			res.DNS == nil || res.DNS.Rcode != "NOERROR" || res.HTTP == nil || res.HTTP.Status != 200 {
			t.Fatalf("%s: queries %+v dns %+v http %+v", version, res.Queries, res.DNS, res.HTTP)
		}
		if n := srv.reqs.Load(); n != 2 {
			t.Errorf("%s: %d requests, want 2 (none after the one that ran out of time)", version, n)
		}
		valid(t, "result-doh.json", res)
	}
}

// TestDoHEDNSOptions: NSID and padding as DoT sends them (the ID-0 query
// padded to a multiple of 128 bytes, POST and GET alike), and the answer's
// NSID and padding reported.
func TestDoHEDNSOptions(t *testing.T) {
	ca := testcert.NewCA(t)
	srv := startDoH(t, dohCert(t, ca), bothProtos, func(_ int, w http.ResponseWriter, r *http.Request, body []byte) {
		answerDoH(w, r, body, &dns.EDNS0_NSID{Code: dns.EDNS0NSID, Nsid: hex.EncodeToString([]byte("ns1.fra"))},
			&dns.EDNS0_PADDING{Padding: make([]byte, 40)})
	})
	for _, method := range []string{"post", "get"} {
		p := dohParams(fmt.Sprintf("https://127.0.0.1:%d/dns-query", srv.port), method, "auto", 1)
		p.NSID, p.Padding = true, true
		res, err := DoH(context.Background(), testEnv(t, newResolver(nil), ca.Pool), p)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		if res.DNS == nil || res.DNS.NSID != "ns1.fra" || !res.DNS.Padded {
			t.Errorf("%s: dns = %+v", method, res.DNS)
		}
		valid(t, "result-doh.json", res)
	}
	reqs := srv.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2", len(reqs))
	}
	for _, s := range reqs {
		wire := s.body
		if s.method == http.MethodGet {
			q, _ := url.ParseQuery(s.rawQuery)
			wire, _ = base64.RawURLEncoding.DecodeString(q.Get("dns"))
		}
		m := new(dns.Msg)
		if err := m.Unpack(wire); err != nil || m.IsEdns0() == nil {
			t.Fatalf("%s: query %v, %v", s.method, m, err)
		}
		var nsid, padding bool
		for _, o := range m.IsEdns0().Option {
			switch o.(type) {
			case *dns.EDNS0_NSID:
				nsid = true
			case *dns.EDNS0_PADDING:
				padding = true
			}
		}
		if !nsid || !padding || len(wire)%padBlock != 0 || m.Id != 0 {
			t.Errorf("%s: nsid %v padding %v, %d bytes, id %d", s.method, nsid, padding, len(wire), m.Id)
		}
	}
}

// TestDoHGoAway: an HTTP/2 server that sends GOAWAY after the first answer
// (Go's server does for Connection: close) gets the next query on a new
// connection (Reused false) and the one after it on that connection.
func TestDoHGoAway(t *testing.T) {
	ca := testcert.NewCA(t)
	srv := startDoH(t, dohCert(t, ca), bothProtos, func(n int, w http.ResponseWriter, r *http.Request, body []byte) {
		if n == 1 {
			w.Header().Set("Connection", "close")
		}
		answerDoH(w, r, body)
	})
	res, err := DoH(context.Background(), testEnv(t, newResolver(nil), ca.Pool), dohParams(fmt.Sprintf("https://127.0.0.1:%d/dns-query", srv.port), "get", "2", 3))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Queries) != 3 || res.Queries[0].Reused || res.Queries[1].Reused || !res.Queries[2].Reused {
		t.Fatalf("queries = %+v, want the second on a new connection", res.Queries)
	}
	for i, q := range res.Queries {
		if q.Ms <= 0 || q.Rcode != "NOERROR" {
			t.Errorf("query %d = %+v", i, q)
		}
	}
	if n := srv.conns.Load(); n != 2 || res.HTTP.Proto != "HTTP/2.0" {
		t.Errorf("%d connections over %s, want 2 over HTTP/2.0", n, res.HTTP.Proto)
	}
}

// TestDoHReceiveWindows: the HTTP/2 receive buffers are bounded.
func TestDoHReceiveWindows(t *testing.T) {
	s := &session{}
	rt, closeRT := s.transport(t.Context(), Env{}, "2", netip.MustParseAddrPort("127.0.0.1:443"), &tls.Config{})
	defer closeRT()
	tr, ok := rt.(*http.Transport)
	if !ok {
		t.Fatalf("transport %T", rt)
	}
	if c := tr.HTTP2; c == nil || c.MaxReceiveBufferPerStream != streamWindow || c.MaxReceiveBufferPerConnection != connWindow {
		t.Fatalf("http2 config = %+v", c)
	}
}

// TestDoHErrorWithoutQuestion: an error answer without the question is its
// rcode, the task ok.
func TestDoHErrorWithoutQuestion(t *testing.T) {
	ca := testcert.NewCA(t)
	srv := startDoH(t, dohCert(t, ca), bothProtos, func(_ int, w http.ResponseWriter, r *http.Request, body []byte) {
		q := new(dns.Msg)
		q.Unpack(body)
		m := new(dns.Msg)
		m.Id, m.Response, m.Rcode = q.Id, true, dns.RcodeNotImplemented
		b, _ := m.Pack()
		w.Header().Set("Content-Type", "application/dns-message")
		w.Write(b)
	})
	res, err := DoH(context.Background(), testEnv(t, newResolver(nil), ca.Pool), dohParams(fmt.Sprintf("https://127.0.0.1:%d/", srv.port), "post", "auto", 2))
	if err != nil || res.DNS == nil || res.DNS.Rcode != "NOTIMP" || len(res.Queries) != 2 || res.Queries[1].Rcode != "NOTIMP" {
		t.Fatalf("NOTIMP without question: %+v, %v", res, err)
	}
	valid(t, "result-doh.json", res)
}

// TestDoHGuard: names into private networks and a private resolve_ip are
// refused before anything is dialed; resolve_ip replaces the lookup; an
// address the dialer's re-check refuses is not reported.
func TestDoHGuard(t *testing.T) {
	ca := testcert.NewCA(t)
	srv := startDoH(t, dohCert(t, ca), bothProtos, okDoH)
	r := newResolver(map[string][]string{"private.test": {"10.0.0.1"}, "doh.test": {"127.0.0.1"}})
	env := testEnv(t, r, ca.Pool)
	for _, c := range []struct{ url, pin string }{
		{"https://private.test/dns-query", ""},
		{"https://10.0.0.1/dns-query", ""},
		{"https://[fd00::1]/dns-query", ""},
		{fmt.Sprintf("https://doh.test:%d/dns-query", srv.port), "10.0.0.1"},
	} {
		p := dohParams(c.url, "post", "auto", 1)
		p.ResolveIP = c.pin
		res, err := DoH(context.Background(), env, p)
		lookedUp := strings.Contains(c.url, "private.test") // its bootstrap is reported
		switch {
		case !netguard.IsBlocked(err):
			t.Errorf("%s pin %q: %v, want blocked", c.url, c.pin, err)
		case lookedUp && (res == nil || res.BootstrapClass != proto.BootstrapRefusedPrivate || res.Server.IP != "" || res.BootstrapIPs != nil):
			t.Errorf("%s: %+v, want the bootstrap refused_private without an address", c.url, res)
		case !lookedUp && res != nil:
			t.Errorf("%s pin %q: %+v, want no data", c.url, c.pin, res)
		}
	}
	p := dohParams(fmt.Sprintf("https://unresolvable.test:%d/dns-query", srv.port), "post", "auto", 1)
	p.ResolveIP = "127.0.0.1"
	res, err := DoH(context.Background(), testEnv(t, r, ca.Pool), p)
	if err == nil {
		t.Fatal("certificate for doh.test accepted for unresolvable.test")
	}
	p.URL = fmt.Sprintf("https://doh.test:%d/dns-query", srv.port)
	before := r.count("doh.test")
	res, err = DoH(context.Background(), testEnv(t, r, ca.Pool), p)
	if err != nil || res.Timing.DNSMs != 0 || r.count("doh.test") != before || res.Server.IP != "127.0.0.1" || res.Server.SNI != "doh.test" {
		t.Fatalf("resolve_ip: %+v, %v", res, err)
	}

	conns := srv.conns.Load()
	env.Guard = &flipGuard{inner: netguardtest.Loopback(t, lo)}
	res, err = DoH(context.Background(), env, dohParams(fmt.Sprintf("https://doh.test:%d/dns-query", srv.port), "post", "auto", 1))
	if !netguard.IsBlocked(err) || res == nil || res.Server.IP != "" || len(res.Queries) != 0 {
		t.Fatalf("refused at the dial: %+v, %v", res, err)
	}
	wantReason(t, "refused at the dial", context.Background(), err, proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeBlockedByPolicy, "")
	if n := srv.conns.Load() - conns; n != 0 {
		t.Errorf("%d connections reached the server", n)
	}
	valid(t, "result-doh.json", res)
}

// TestDoHHTTP2Only: http_version 2 against a server without h2 fails
// http_failed without a reason, before any request.
func TestDoHHTTP2Only(t *testing.T) {
	ca := testcert.NewCA(t)
	for _, protos := range [][]string{nil, {"http/1.1"}} {
		srv := startDoH(t, dohCert(t, ca), protos, okDoH)
		res, err := DoH(context.Background(), testEnv(t, newResolver(nil), ca.Pool), dohParams(fmt.Sprintf("https://127.0.0.1:%d/", srv.port), "post", "2", 1))
		wantReason(t, fmt.Sprint(protos), context.Background(), err, proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeHTTPFailed, "")
		if res == nil || srv.reqs.Load() != 0 || len(res.Queries) != 0 {
			t.Errorf("%v: result %+v, %d requests", protos, res, srv.reqs.Load())
		}
		if res, err := DoH(context.Background(), testEnv(t, newResolver(nil), ca.Pool), dohParams(fmt.Sprintf("https://127.0.0.1:%d/", srv.port), "post", "auto", 1)); err != nil || res.HTTP.Proto != "HTTP/1.1" {
			t.Errorf("%v auto: %+v, %v", protos, res, err)
		}
	}
}

// TestDoHReasons: the phases fail with their reasons.
func TestDoHReasons(t *testing.T) {
	ca := testcert.NewCA(t)
	env := testEnv(t, newResolver(nil), ca.Pool)
	deadline := func(t *testing.T) context.Context {
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		t.Cleanup(cancel)
		return ctx
	}
	ctx := deadline(t)
	_, err := DoH(ctx, env, dohParams(fmt.Sprintf("https://127.0.0.1:%d/", silentServer(t)), "post", "auto", 1))
	<-ctx.Done()
	wantReason(t, "silent TLS", ctx, err, proto.CodeHTTPFailed, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonTLSTimeout)

	release := make(chan struct{})
	slow := startDoH(t, dohCert(t, ca), bothProtos, func(int, http.ResponseWriter, *http.Request, []byte) { <-release })
	t.Cleanup(func() { close(release) }) // before the server's Close, which waits for the handler
	ctx = deadline(t)
	res, err := DoH(ctx, env, dohParams(fmt.Sprintf("https://127.0.0.1:%d/", slow.port), "post", "auto", 1))
	<-ctx.Done()
	wantReason(t, "slow answer", ctx, err, proto.CodeHTTPFailed, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonHTTPTimeout)
	if res == nil || res.TLS == nil || res.HTTP != nil || len(res.Queries) != 1 || res.Queries[0].Ms != -1 {
		t.Errorf("slow answer: partial result = %+v", res)
	}

	res, err = DoH(context.Background(), env, dohParams(fmt.Sprintf("https://127.0.0.1:%d/", closedPort(t)), "post", "auto", 1))
	wantReason(t, "refused", context.Background(), err, proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeConnectRefused, proto.ReasonConnectRefused)
	if res == nil || res.Server.IP != "127.0.0.1" || len(res.Queries) != 0 || res.TLS != nil {
		t.Errorf("refused: partial result = %+v, want no query listed", res)
	}
}
