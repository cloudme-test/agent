package probe

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/proto/schemacheck"
)

// encExec runs the encrypted DNS kinds against local servers whose
// certificates ca signed.
func encExec(ca *testcert.CA) *Executor {
	return New(Options{Caps: allCaps, LocalNets: noLocal, WrapGuardForTest: allowLo, RootCAs: ca.Pool})
}

func dnsReply(q *dns.Msg) []byte {
	m := new(dns.Msg)
	m.SetReply(q)
	rr, _ := dns.NewRR(q.Question[0].Name + " 60 IN A 93.184.215.14")
	m.Answer = append(m.Answer, rr)
	b, _ := m.Pack()
	return b
}

// startDoTServer serves DNS over TLS on 127.0.0.1 (certificate for the
// address).
func startDoTServer(t *testing.T, ca *testcert.CA) uint16 {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tl := tls.NewListener(l, &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")}})
	srv := &dns.Server{Listener: tl, Net: "tcp-tls", Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		_ = m.Unpack(dnsReply(r))
		w.WriteMsg(m)
	})}
	started := make(chan struct{})
	srv.NotifyStartedFunc = func() { close(started) }
	go srv.ActivateAndServe()
	<-started
	t.Cleanup(func() { srv.Shutdown() })
	return netip.MustParseAddrPort(l.Addr().String()).Port()
}

// startDoHServer serves DoH over TLS on 127.0.0.1; status other than 200
// answers every request with that status.
func startDoHServer(t *testing.T, ca *testcert.CA, status int) uint16 {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != http.StatusOK {
			http.Error(w, "no", status)
			return
		}
		body, _ := io.ReadAll(r.Body)
		q := new(dns.Msg)
		if q.Unpack(body) != nil {
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		w.Write(dnsReply(q))
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return netip.MustParseAddrPort(srv.Listener.Addr().String()).Port()
}

// TestEncDNSRun: Check accepts and Run measures DoH and DoT; the result and
// its data match the schemas; failures carry their code, reason and the
// partial data, and a URL never appears in the message. A refused connect
// sent no query: no query listed, no traffic counted.
func TestEncDNSRun(t *testing.T) {
	ca := testcert.NewCA(t)
	e := encExec(ca)
	dot := startDoTServer(t, ca)
	doh := startDoHServer(t, ca, http.StatusOK)
	busy := startDoHServer(t, ca, http.StatusServiceUnavailable)
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	closed := l.Addr().(*net.TCPAddr).Port
	l.Close()
	for _, c := range []struct {
		name   string
		tk     proto.Task
		status proto.Status
		code   proto.ErrorCode
		reason proto.FailReason
		data   bool
		sent   bool // a query was sent: listed, and traffic counted
	}{
		{"dot", task(proto.KindDoT, fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"name":"example.com","count":3}`, dot)), proto.StatusOK, "", "", true, true},
		{"doh", task(proto.KindDoH, fmt.Sprintf(`{"url":"https://127.0.0.1:%d","name":"example.com","count":3}`, doh)), proto.StatusOK, "", "", true, true},
		{"doh 503", task(proto.KindDoH, fmt.Sprintf(`{"url":"https://127.0.0.1:%d/secret-token/dns-query","name":"example.com"}`, busy)),
			proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonDoHStatus, true, true},
		{"doh refused", task(proto.KindDoH, fmt.Sprintf(`{"url":"https://127.0.0.1:%d/secret-token/dns-query","name":"example.com"}`, closed)),
			proto.StatusFailed, proto.CodeConnectRefused, proto.ReasonConnectRefused, true, false},
	} {
		if code, msg := e.Check(c.tk, cfg); code != "" {
			t.Fatalf("%s: Check = %s %s", c.name, code, msg)
		}
		res := e.Run(context.Background(), c.tk, cfg, nil)
		if res.Status != c.status || res.Code != c.code || res.Reason != c.reason {
			t.Errorf("%s: %s/%s/%q %q, want %s/%s/%q", c.name, res.Status, res.Code, res.Reason, res.Message, c.status, c.code, c.reason)
		}
		if strings.Contains(res.Message, "secret-token") || strings.Contains(res.Message, "https://") {
			t.Errorf("%s: message %q shows the URL", c.name, res.Message)
		}
		valid(t, "result.json", res)
		if (len(res.Data) > 0) != c.data {
			t.Fatalf("%s: data %s", c.name, res.Data)
		}
		if err := schemacheck.ValidateFile(schemacheck.ResultSchemaFile(c.tk.Kind), res.Data); err != nil {
			t.Fatalf("%s data: %v", c.name, err)
		}
		var v proto.EncDNSResult
		if json.Unmarshal(res.Data, &v) != nil || v.Server.IP != "127.0.0.1" {
			t.Errorf("%s: data %s", c.name, res.Data)
		}
		if c.status == proto.StatusOK && (len(v.Queries) != 3 || v.DNS == nil || v.TLS == nil || !v.TLS.Verified) {
			t.Errorf("%s: data %s", c.name, res.Data)
		}
		if n := EstimateBytes(c.tk, res); (n > 0) != c.sent || (len(v.Queries) > 0) != c.sent {
			t.Errorf("%s: traffic estimate %d, queries %+v", c.name, n, v.Queries)
		}
	}
}

// TestCheckResolveIPFamily: a task that names a resolve_ip of the other family
// than its ip_version is refused before it is accepted; of the same one it is not.
func TestCheckResolveIPFamily(t *testing.T) {
	e := New(Options{Caps: allCaps, LocalNets: noLocal})
	for kind, params := range map[proto.Kind]string{
		proto.KindHTTP: `{"url":"https://example.com/","resolve_ip":%q}`,
		proto.KindDoH:  `{"url":"https://dns.example.com/dns-query","resolve_ip":%q,"name":"example.com"}`,
		proto.KindAPI:  `{"url":"https://api.example.com/","resolve_ip":%q}`,
	} {
		for ip, version := range map[string]int{"1.1.1.1": 4, "2606:4700:4700::1111": 6} {
			for _, asked := range []int{0, 4, 6} {
				tk := task(kind, fmt.Sprintf(params, ip))
				tk.IPVersion = asked
				want := proto.ErrorCode("")
				if asked != 0 && asked != version {
					want = proto.CodeInvalidParams
				}
				if code, msg := e.Check(tk, cfg); code != want {
					t.Errorf("%s at %s, ip_version %d: Check = %q %q, want %q", kind, ip, asked, code, msg, want)
				}
			}
		}
	}
}

// TestEncDNSCheck: Check refuses the resolver's IP literals the guard blocks
// (the URL's host, resolve_ip, the DoT host), HTTP/3 without the capability,
// and a kind the node does not allow; DoH and DoT run on the default kinds.
func TestEncDNSCheck(t *testing.T) {
	e := New(Options{Caps: allCaps, LocalNets: noLocal})
	only := cfg
	only.AllowedKinds = []proto.Kind{proto.KindDNS, proto.KindDoT}
	defaults := cfg
	defaults.AllowedKinds = proto.DefaultKinds()
	for _, c := range []struct {
		name string
		tk   proto.Task
		cfg  proto.NodeConfig
		code proto.ErrorCode
	}{
		{"doh private host", task(proto.KindDoH, `{"url":"https://10.0.0.1/dns-query","name":"example.com"}`), cfg, proto.CodeBlockedByPolicy},
		{"doh loopback v6", task(proto.KindDoH, `{"url":"https://[::1]:8443/dns-query","name":"example.com"}`), cfg, proto.CodeBlockedByPolicy},
		{"doh private resolve_ip", task(proto.KindDoH, `{"url":"https://dns.example.com/dns-query","resolve_ip":"192.168.1.1","name":"example.com"}`), cfg, proto.CodeBlockedByPolicy},
		{"dot private host", task(proto.KindDoT, `{"host":"172.16.0.53","name":"example.com"}`), cfg, proto.CodeBlockedByPolicy},
		{"dot metadata", task(proto.KindDoT, `{"host":"169.254.169.254","port":853,"name":"example.com"}`), cfg, proto.CodeBlockedByPolicy},
		{"doh h3 without http3", task(proto.KindDoH, `{"url":"https://dns.example.com/dns-query","http_version":"3","name":"example.com"}`), cfg, proto.CodeUnsupported},
		{"doh not allowed", task(proto.KindDoH, `{"url":"https://dns.example.com/dns-query","name":"example.com"}`), only, proto.CodeUnsupported},
		{"doh public", task(proto.KindDoH, `{"url":"https://1.1.1.1/dns-query","name":"example.com"}`), defaults, ""},
		{"dot public", task(proto.KindDoT, `{"host":"dns.example.com","tls_name":"dns.example.com","name":"8.8.8.8","type":"PTR"}`), only, ""},
		// v1.3: DoQ needs the doq capability, which only builds with the http3 tag report.
		{"doq without the capability", task(proto.KindDoQ, `{"host":"dns.example.com","name":"example.com"}`), defaults, proto.CodeUnsupported},
	} {
		code, msg := e.Check(c.tk, c.cfg)
		if code != c.code {
			t.Errorf("%s: Check = %q %q, want %q", c.name, code, msg, c.code)
		}
		if code == proto.CodeBlockedByPolicy && msg != blockedMessage {
			t.Errorf("%s: message %q", c.name, msg)
		}
	}
	// With the capability (a server build) DoQ runs on the default kinds, and its resolver's literal passes the guard.
	withDoQ := New(Options{Caps: append(slices.Clone(allCaps), proto.CapDoQ), LocalNets: noLocal})
	if code, msg := withDoQ.Check(task(proto.KindDoQ, `{"host":"dns.example.com","name":"example.com"}`), defaults); code != "" {
		t.Errorf("doq on the default kinds: Check = %q %q", code, msg)
	}
	if code, _ := withDoQ.Check(task(proto.KindDoQ, `{"host":"10.0.0.53","name":"example.com"}`), cfg); code != proto.CodeBlockedByPolicy {
		t.Errorf("doq private host: Check = %q, want blocked", code)
	}
	if fallbackCode(proto.KindDoH) != proto.CodeHTTPFailed || fallbackCode(proto.KindDoT) != proto.CodeDNSFailed || fallbackCode(proto.KindDoQ) != proto.CodeDNSFailed {
		t.Error("fallback codes: doh http_failed, dot and doq dns_failed")
	}
}
