package probe

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/proto/schemacheck"
)

// startTLSServer serves TLS 1.2-1.3 on 127.0.0.1 (certificate for the
// address) and closes every connection after the handshake.
func startTLSServer(t *testing.T, ca *testcert.CA) int {
	l, err := tls.Listen("tcp4", "127.0.0.1:0", &tls.Config{MinVersion: tls.VersionTLS12,
		Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(5 * time.Second))
				_ = c.(*tls.Conn).Handshake()
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

// TestTLSRun: the executor accepts and runs a TLS inspection; the result and
// its data match the schemas, and the traffic estimate counts the handshakes.
// A refused port fails with the server in the data.
func TestTLSRun(t *testing.T) {
	ca := testcert.NewCA(t)
	e := encExec(ca)
	port := startTLSServer(t, ca)
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	closed := l.Addr().(*net.TCPAddr).Port
	l.Close()
	for _, c := range []struct {
		name   string
		tk     proto.Task
		status proto.Status
		code   proto.ErrorCode
		reason proto.FailReason
	}{
		{"ok", task(proto.KindTLS, fmt.Sprintf(`{"host":"127.0.0.1","port":%d}`, port)), proto.StatusOK, "", ""},
		{"refused", task(proto.KindTLS, fmt.Sprintf(`{"host":"127.0.0.1","port":%d}`, closed)), proto.StatusFailed, proto.CodeConnectRefused, proto.ReasonConnectRefused},
	} {
		if code, msg := e.Check(c.tk, cfg); code != "" {
			t.Fatalf("%s: Check = %s %s", c.name, code, msg)
		}
		res := e.Run(context.Background(), c.tk, cfg, nil)
		if res.Status != c.status || res.Code != c.code || res.Reason != c.reason {
			t.Errorf("%s: %s/%s/%q %q, want %s/%s/%q", c.name, res.Status, res.Code, res.Reason, res.Message, c.status, c.code, c.reason)
		}
		valid(t, "result.json", res)
		if err := schemacheck.ValidateFile(schemacheck.ResultSchemaFile(proto.KindTLS), res.Data); err != nil {
			t.Fatalf("%s data: %v\n%s", c.name, err, res.Data)
		}
		var v proto.TLSCheckResult
		if json.Unmarshal(res.Data, &v) != nil || v.Server.IP != "127.0.0.1" {
			t.Fatalf("%s: data %s", c.name, res.Data)
		}
		n := EstimateBytes(c.tk, res)
		if c.status == proto.StatusOK {
			if v.TLS == nil || !*v.TLS.Verified || len(v.Versions) != 4 || len(v.Chain) == 0 {
				t.Errorf("ok: data %s", res.Data)
			}
			if n != 4*tlsHandshake { // the main handshake and three version checks
				t.Errorf("ok: traffic estimate %d", n)
			}
		} else if n != 0 { // refused at connecting: nothing sent
			t.Errorf("%s: traffic estimate %d", c.name, n)
		}
	}
	if fallbackCode(proto.KindTLS) != proto.CodeTLSFailed {
		t.Error("fallback code of tls: tls_failed")
	}
}

// TestTLSCheck: Check refuses a blocked IP literal, a node without the tls
// capability (an agent built without the probe) and a node that does not
// allow the kind; tls runs on the default kinds.
func TestTLSCheck(t *testing.T) {
	e := New(Options{Caps: allCaps, LocalNets: noLocal})
	noTLS := New(Options{Caps: slices.DeleteFunc(slices.Clone(allCaps), func(c proto.Capability) bool { return c == proto.CapTLS }), LocalNets: noLocal})
	only := cfg
	only.AllowedKinds = []proto.Kind{proto.KindHTTP}
	defaults := cfg
	defaults.AllowedKinds = proto.DefaultKinds()
	for _, c := range []struct {
		name string
		e    *Executor
		tk   proto.Task
		cfg  proto.NodeConfig
		code proto.ErrorCode
	}{
		{"private", e, task(proto.KindTLS, `{"host":"192.168.1.1"}`), cfg, proto.CodeBlockedByPolicy},
		{"loopback v6", e, task(proto.KindTLS, `{"host":"::1","port":993}`), cfg, proto.CodeBlockedByPolicy},
		{"no capability", noTLS, task(proto.KindTLS, `{"host":"example.com"}`), cfg, proto.CodeUnsupported},
		{"not allowed", e, task(proto.KindTLS, `{"host":"example.com"}`), only, proto.CodeUnsupported},
		{"bad starttls", e, task(proto.KindTLS, `{"host":"example.com","starttls":"ftp"}`), cfg, proto.CodeInvalidParams},
		{"default kinds", e, task(proto.KindTLS, `{"host":"example.com","starttls":"smtp"}`), defaults, ""},
		{"public", e, task(proto.KindTLS, `{"host":"1.1.1.1","port":443,"tls_name":"one.one.one.one"}`), cfg, ""},
	} {
		code, msg := c.e.Check(c.tk, c.cfg)
		if code != c.code {
			t.Errorf("%s: Check = %q %q, want %q", c.name, code, msg, c.code)
		}
	}
}
