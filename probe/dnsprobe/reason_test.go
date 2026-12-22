package dnsprobe

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

func explainQuery(ctx context.Context, e Env, p proto.DNSParams) (proto.Status, proto.ErrorCode, proto.FailReason, error) {
	_, err := Query(ctx, e, p)
	st, code, reason := core.Explain(ctx, err, proto.CodeDNSFailed)
	return st, code, reason, err
}

// The failures of a DNS test's own query: the codes are those of before, the
// reasons tell a silent resolver from a closed port and from a TCP connection
// that was reset or closed.
func TestQueryFailureReasons(t *testing.T) {
	ctx := context.Background()
	silent := startDNS(t, "127.0.0.1:0", func(dns.ResponseWriter, *dns.Msg) {})
	st, code, reason, err := explainQuery(ctx, env(t, loAddr), proto.DNSParams{Name: "example.com", Type: "A", Resolver: silent.addr.String(), Transport: "udp"})
	if st != proto.StatusFailed || code != proto.CodeTimeout || reason != proto.ReasonDNSTimeout {
		t.Errorf("silent resolver: %v → %s/%s/%q", err, st, code, reason)
	}

	// A UDP port nobody listens on: the ICMP port unreachable comes back as a refusal.
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := pc.LocalAddr().String()
	pc.Close()
	st, code, reason, err = explainQuery(ctx, env(t, loAddr), proto.DNSParams{Name: "example.com", Type: "A", Resolver: closed, Transport: "udp"})
	if st != proto.StatusFailed || code != proto.CodeConnectRefused || reason != proto.ReasonConnectRefused {
		t.Errorf("closed UDP port: %v → %s/%s/%q", err, st, code, reason)
	}

	for _, c := range []struct {
		name   string
		reset  bool
		reason proto.FailReason
	}{{"TCP reset", true, proto.ReasonConnReset}, {"TCP closed", false, proto.ReasonConnClosed}} {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		go func(reset bool) {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				tc := conn.(*net.TCPConn)
				// Read the length-prefixed query, then reset or close without answering.
				var n [2]byte
				if _, err := io.ReadFull(tc, n[:]); err == nil {
					_, _ = io.CopyN(io.Discard, tc, int64(n[0])<<8|int64(n[1]))
				}
				if reset {
					_ = tc.SetLinger(0)
				}
				tc.Close()
			}
		}(c.reset)
		st, code, reason, err := explainQuery(ctx, env(t, loAddr), proto.DNSParams{Name: "example.com", Type: "A", Resolver: ln.Addr().String(), Transport: "tcp"})
		if st != proto.StatusFailed || code != proto.CodeDNSFailed || reason != c.reason {
			t.Errorf("%s: %v → %s/%s/%q, want failed/dns_failed/%q", c.name, err, st, code, reason, c.reason)
		}
	}

	// The task's deadline cuts the query: timeout/timeout as before, reason dns_timeout.
	dctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	long := env(t, loAddr)
	long.QueryTimeout = 5 * time.Second
	st, code, reason, err = explainQuery(dctx, long, proto.DNSParams{Name: "example.com", Type: "A", Resolver: silent.addr.String(), Transport: "udp"})
	if st != proto.StatusTimeout || code != proto.CodeTimeout || reason != proto.ReasonDNSTimeout {
		t.Errorf("deadline: %v → %s/%s/%q", err, st, code, reason)
	}
}

// A lookup that answers, NXDOMAIN included, is ok: no failure, so no reason
// (dns_not_found is for names a probe could not resolve, never an answer).
func TestQueryAnswerHasNoReason(t *testing.T) {
	srv := startDNS(t, "127.0.0.1:0", answerWith(t, map[string]string{}))
	ctx := context.Background()
	res, err := Query(ctx, env(t, loAddr), proto.DNSParams{Name: "nx.example.com", Type: "A", Resolver: srv.addr.String(), Transport: "udp"})
	if err != nil || res.Rcode != "NXDOMAIN" {
		t.Fatalf("%+v, %v", res, err)
	}
}

// A trace whose delegation names a name server without an address: the
// failure is about the name server's name, so dns_failed, never the tested
// name "not found". The steps so far are kept.
func TestTraceNameServerLookupReason(t *testing.T) {
	h := startHierarchyWith(t, "", func(m *dns.Msg) {
		m.Authoritative = true
		m.Rcode = dns.RcodeNameError // ns1.other.test does not exist
	})
	ctx := context.Background()
	res, err := Query(ctx, traceEnv(t, h), wwwTrace)
	st, code, reason := core.Explain(ctx, err, proto.CodeDNSFailed)
	if st != proto.StatusFailed || code != proto.CodeDNSFailed || reason != proto.ReasonDNSFailed {
		t.Fatalf("%v → %s/%s/%q, want failed/dns_failed/dns_failed", err, st, code, reason)
	}
	if res == nil || len(res.Trace) != 2 {
		t.Fatalf("partial trace %+v", res)
	}
}
