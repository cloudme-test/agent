package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/caps"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/dnsprobe"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/proto/schemacheck"
)

var lo = netip.MustParseAddr("127.0.0.1")

var allCaps = []proto.Capability{proto.CapDNSTCP, proto.CapDoH, proto.CapDoT, proto.CapICMP4, proto.CapICMP6, proto.CapIPv4, proto.CapIPv6, proto.CapRawSocket, proto.CapTLS, proto.CapAPI}

var cfg = proto.NodeConfig{HeartbeatSec: 25, MaxConcurrency: 16, MemLimitMB: 256,
	AllowedKinds: proto.AllKinds(), PolicyVersion: 1, BlockedCIDRs: []string{}, UserAgent: "CloudMeTest/1.0 (+https://www.cloud.me/bot)"}

// valid fails the test unless v, marshalled to JSON, matches the protocol
// schema file (proto/schemacheck).
func valid(t *testing.T, schema string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := schemacheck.ValidateFile(schema, b); err != nil {
		t.Fatalf("%s: %v", schema, err)
	}
}

func noLocal() (netguard.LocalNets, error) { return netguard.LocalNets{}, nil }

func allowLo(c netguard.Checker) netguard.Checker { return netguardtest.Allow(c, lo) }

// loExec allows the local test servers on 127.0.0.1.
func loExec() *Executor {
	return New(Options{
		Caps:             allCaps,
		LocalNets:        noLocal,
		WrapGuardForTest: allowLo,
		StreamInterval:   10 * time.Millisecond,
		RoundInterval:    20 * time.Millisecond,
	})
}

func task(kind proto.Kind, params string) proto.Task {
	return proto.Task{TaskID: "task-1", TestID: "test-1", Kind: kind, Ref: "target-0",
		Params: json.RawMessage(params), DeadlineUnixMs: time.Now().Add(time.Minute).UnixMilli()}
}

func isStream(k proto.Kind) bool { return k == proto.KindPingStream || k == proto.KindTCPingStream }

// trapListener accepts TCP on addr and counts connections: a must-block test
// proves no packet reached it.
func trapListener(t *testing.T, addr string) (int, *atomic.Int32) {
	netguardtest.NeedLoopback(t, netip.MustParseAddrPort(addr).Addr().String())
	l, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	return l.Addr().(*net.TCPAddr).Port, trapOn(t, l)
}

// trapOn accepts and counts every connection to l until the test ends.
func trapOn(t *testing.T, l net.Listener) *atomic.Int32 {
	t.Cleanup(func() { l.Close() })
	var hits atomic.Int32
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			hits.Add(1)
			c.Close()
		}
	}()
	return &hits
}

type recorder struct {
	mu    sync.Mutex
	steps []int
	data  []any
}

func (r *recorder) emit(step int, data any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.steps = append(r.steps, step)
	r.data = append(r.data, data)
}

func startDNS(t *testing.T) netip.AddrPort {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return serveDNS(t, pc)
}

// startDNSWithTCPTrap starts the DNS server of startDNS and a TCP trap
// (trapOn) on the same address and port. The port comes from the TCP bind and
// UDP binds it next; another test or CI slot may hold the UDP side of a free
// TCP port, so a port where UDP fails is given up and another one is tried.
// (Binding UDP first and TCP on its port failed with "address already in use"
// when parallel CI slots ran.)
func startDNSWithTCPTrap(t *testing.T) (netip.AddrPort, *atomic.Int32) {
	for range 100 {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		pc, err := net.ListenPacket("udp4", l.Addr().String())
		if err != nil {
			l.Close()
			continue
		}
		hits := trapOn(t, l)
		return serveDNS(t, pc), hits
	}
	t.Fatal("no port on 127.0.0.1 was free for both UDP and TCP in 100 tries")
	return netip.AddrPort{}, nil
}

// serveDNS answers every query on pc with an A record until the test ends.
func serveDNS(t *testing.T, pc net.PacketConn) netip.AddrPort {
	srv := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		rr, _ := dns.NewRR(r.Question[0].Name + " 60 IN A 93.184.215.14")
		m.Answer = append(m.Answer, rr)
		w.WriteMsg(m)
	})}
	started := make(chan struct{})
	srv.NotifyStartedFunc = func() { close(started) }
	go srv.ActivateAndServe()
	<-started
	t.Cleanup(func() { srv.Shutdown() })
	return netip.MustParseAddrPort(pc.LocalAddr().String())
}

func listener(t *testing.T) int {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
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
			c.Close()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

var resultSchema = map[proto.Kind]string{
	proto.KindHTTP: "result-http.json", proto.KindPing: "result-ping.json", proto.KindTCPing: "result-tcping.json",
	proto.KindPingStream: "result-stream.json", proto.KindTCPingStream: "result-stream.json", proto.KindDNS: "result-dns.json",
	proto.KindTrace: "result-trace.json", proto.KindMTR: "result-mtr.json", proto.KindPollution: "result-pollution.json", proto.KindAPI: "result-api.json",
}

var progressSchema = map[proto.Kind]string{
	proto.KindTrace: "progress-trace.json", proto.KindMTR: "progress-mtr.json",
	proto.KindPingStream: "progress-stream.json", proto.KindTCPingStream: "progress-stream.json",
}

// TestRunEveryKindMatchesSchemas runs every kind it can aim at local servers
// and validates the result frame, its data and every progress payload
// against the protocol JSON Schemas (no null arrays, no unknown fields).
// pollution_probe is covered by TestPollutionDataMatchesSchema.
func TestRunEveryKindMatchesSchemas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<title>ok</title>") }))
	defer srv.Close()
	port := listener(t)
	dnsAddr := startDNS(t)
	cases := []struct {
		kind   proto.Kind
		params string
		steps  int
	}{
		{proto.KindHTTP, fmt.Sprintf(`{"url":%q}`, srv.URL), 0},
		{proto.KindPing, `{"host":"127.0.0.1","count":2,"interval_ms":200}`, 0},
		{proto.KindTCPing, fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"count":2}`, port), 0},
		{proto.KindPingStream, `{"host":"127.0.0.1","duration_sec":60}`, 60},
		{proto.KindTCPingStream, fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"duration_sec":60}`, port), 60},
		{proto.KindDNS, fmt.Sprintf(`{"name":"example.com","resolver":%q}`, dnsAddr), 0},
		{proto.KindTrace, `{"host":"127.0.0.1","queries":2}`, 1},
		{proto.KindMTR, `{"host":"127.0.0.1","rounds":2}`, 2},
	}
	if caps.HTTP3 { // the builds that have the API check
		cases = append(cases, struct {
			kind   proto.Kind
			params string
			steps  int
		}{proto.KindAPI, fmt.Sprintf(`{"url":%q,"method":"OPTIONS","capture":true}`, srv.URL), 0})
	}
	e := loExec()
	for _, c := range cases {
		rec := &recorder{}
		tk := task(c.kind, c.params)
		if code, msg := e.Check(tk, cfg); code != "" {
			t.Fatalf("%s: Check = %s %s", c.kind, code, msg)
		}
		res := e.Run(context.Background(), tk, cfg, rec.emit)
		if res.Status != proto.StatusOK || res.Code != "" {
			t.Fatalf("%s: %s/%s %s", c.kind, res.Status, res.Code, res.Message)
		}
		if res.TaskID != tk.TaskID || res.TestID != tk.TestID || res.Kind != c.kind || res.Ref != tk.Ref ||
			res.StartedUnixMs == 0 || res.FinishedUnixMs < res.StartedUnixMs || res.Load1 != 0 {
			t.Fatalf("%s: envelope %+v", c.kind, res)
		}
		valid(t, "result.json", res)
		if err := schemacheck.ValidateFile(resultSchema[c.kind], res.Data); err != nil {
			t.Fatalf("%s data: %v", c.kind, err)
		}
		if len(rec.steps) != c.steps {
			t.Fatalf("%s: %d progress payloads, want %d", c.kind, len(rec.steps), c.steps)
		}
		for i, d := range rec.data {
			if rec.steps[i] != i+1 {
				t.Fatalf("%s: steps %v", c.kind, rec.steps)
			}
			valid(t, progressSchema[c.kind], d)
		}
	}
}

// TestPollutionDataMatchesSchema: Run cannot aim a pollution probe at a local
// server (ParamsFor demands a public probe_ip), so dispatch is driven
// directly with the loopback address and the test DNS port.
func TestPollutionDataMatchesSchema(t *testing.T) {
	dnsAddr := startDNS(t)
	e := New(Options{Caps: allCaps, LocalNets: noLocal, WrapGuardForTest: allowLo, DNSPortForTest: dnsAddr.Port()})
	guard, err := e.guardFor(cfg)
	if err != nil {
		t.Fatal(err)
	}
	p := &proto.PollutionParams{ProbeIP: "127.0.0.1", Name: "www.example.com", Type: "A"}
	data, err := e.dispatch(context.Background(), task(proto.KindPollution, `{}`), cfg, p, guard, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	if err := schemacheck.ValidateFile(resultSchema[proto.KindPollution], data); err != nil {
		t.Fatal(err)
	}
	var pr proto.PollutionResult
	if json.Unmarshal(data, &pr) != nil || !pr.GotAnswer || len(pr.Answers) != 1 {
		t.Fatalf("pollution data = %s", data)
	}
}

func TestRefusals(t *testing.T) {
	e := New(Options{Caps: []proto.Capability{proto.CapIPv4, proto.CapICMP4}, LocalNets: noLocal})
	only := cfg
	only.AllowedKinds = []proto.Kind{proto.KindPing, proto.KindTrace}
	bad := cfg
	bad.BlockedCIDRs = []string{"300.0.0.0/8"}
	noTestID := task(proto.KindPing, `{"host":"example.com"}`)
	noTestID.TestID = ""
	v5 := task(proto.KindPing, `{"host":"example.com"}`)
	v5.IPVersion = 5
	cases := []struct {
		name string
		tk   proto.Task
		cfg  proto.NodeConfig
		code proto.ErrorCode
	}{
		{"envelope", noTestID, cfg, proto.CodeInvalidParams},
		{"ip version", v5, cfg, proto.CodeInvalidParams},
		{"bad json", task(proto.KindPing, `{"host":`), cfg, proto.CodeInvalidParams},
		{"unknown field", task(proto.KindPing, `{"host":"example.com","x":1}`), cfg, proto.CodeInvalidParams},
		{"count 21", task(proto.KindPing, `{"host":"example.com","count":21}`), cfg, proto.CodeInvalidParams},
		{"POST", task(proto.KindHTTP, `{"url":"https://example.com","method":"POST"}`), cfg, proto.CodeInvalidParams},
		{"kind not allowed", task(proto.KindDNS, `{"name":"example.com"}`), only, proto.CodeUnsupported},
		{"no raw socket", task(proto.KindTrace, `{"host":"example.com"}`), only, proto.CodeUnsupported},
		{"no http3", task(proto.KindHTTP, `{"url":"https://example.com","http_version":"3"}`), cfg, proto.CodeUnsupported},
		{"doh without the doh capability", task(proto.KindDoH, `{"url":"https://dns.example.com/dns-query","name":"example.com"}`), cfg, proto.CodeUnsupported},
		{"dot without the dot capability", task(proto.KindDoT, `{"host":"dns.example.com","name":"example.com"}`), cfg, proto.CodeUnsupported},
		{"api without the api capability", task(proto.KindAPI, `{"url":"https://api.example.com/"}`), cfg, proto.CodeUnsupported},
		{"api, a write without once", task(proto.KindAPI, `{"url":"https://api.example.com/","method":"POST"}`), cfg, proto.CodeInvalidParams},
		{"doh http url", task(proto.KindDoH, `{"url":"http://dns.example.com/dns-query","name":"example.com"}`), cfg, proto.CodeInvalidParams},
		{"dot local name", task(proto.KindDoT, `{"host":"dns.example.com","name":"router.lan"}`), cfg, proto.CodeInvalidParams},
		// The family comes from the IP literal in the params.
		{"no ipv6", task(proto.KindPing, `{"host":"2606:4700::1111"}`), cfg, proto.CodeUnsupported},
		{"blocked literal", task(proto.KindPing, `{"host":"10.0.0.1"}`), cfg, proto.CodeBlockedByPolicy},
		{"blocked stream literal", task(proto.KindPingStream, `{"host":"10.0.0.1"}`), cfg, proto.CodeBlockedByPolicy},
		{"bad blocklist", task(proto.KindPing, `{"host":"example.com"}`), bad, proto.CodeInternal},
	}
	for _, c := range cases {
		code, msg := e.Check(c.tk, c.cfg)
		if code != c.code || msg == "" {
			t.Errorf("%s: Check = %q %q, want %q", c.name, code, msg, c.code)
			continue
		}
		// What the runtime sends after ack{accepted:false, code}.
		rej := Rejected(c.tk, code, msg)
		if rej.Status != proto.StatusRejected || rej.Code != c.code || rej.Data != nil || rej.TaskID != c.tk.TaskID {
			t.Errorf("%s: Rejected = %+v", c.name, rej)
		}
		valid(t, "result.json", rej)
		// Run on a task Check refuses (the runtime never does this, but the
		// config may change between ack and run): an accepted task never ends
		// rejected. It fails with the same code; a stream still carries
		// Samples = [], other kinds carry no data.
		res := e.Run(context.Background(), c.tk, c.cfg, nil)
		if res.Status != proto.StatusFailed || res.Code != c.code || res.TaskID != c.tk.TaskID {
			t.Errorf("%s: Run = %+v", c.name, res)
		}
		if isStream(c.tk.Kind) {
			var sr proto.StreamResult
			if json.Unmarshal(res.Data, &sr) != nil || sr.Samples == nil || len(sr.Samples) != 0 {
				t.Errorf("%s: stream data = %s, want samples []", c.name, res.Data)
			} else if err := schemacheck.ValidateFile("result-stream.json", res.Data); err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
		} else if res.Data != nil {
			t.Errorf("%s: data = %s, want none", c.name, res.Data)
		}
		valid(t, "result.json", res)
	}
	r := Rejected(task(proto.KindPing, `{}`), proto.CodeNodeBusy, "busy")
	if r.Status != proto.StatusRejected || r.Code != proto.CodeNodeBusy || r.TestID != "test-1" || r.Ref != "target-0" || r.StartedUnixMs == 0 {
		t.Fatalf("Rejected = %+v", r)
	}
	valid(t, "result.json", r)
}

// TestLocalNetsUnavailableRefusesEverything: without the node's own networks
// the guard cannot tell the hoster's LAN from the Internet.
func TestLocalNetsUnavailableRefusesEverything(t *testing.T) {
	e := New(Options{Caps: allCaps, LocalNets: func() (netguard.LocalNets, error) {
		return netguard.LocalNets{}, errors.New("netguard: read /proc/net/route: no such file or directory")
	}})
	for _, tk := range []proto.Task{task(proto.KindPing, `{"host":"example.com"}`), task(proto.KindDNS, `{"name":"example.com"}`)} {
		if code, msg := e.Check(tk, cfg); code != proto.CodeInternal || !strings.Contains(msg, "local networks") {
			t.Errorf("%s: Check = %q %q, want internal", tk.Kind, code, msg)
		}
	}
}

type fakeResolver map[string]string

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	host = strings.TrimSuffix(host, ".") // probes look names up rooted (netguard.PublicNames)
	if a, ok := f[host]; ok {
		return []netip.Addr{netip.MustParseAddr(a)}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

// TestMustBlockEveryKind is the executor-level part of the "must block" suite:
// with the real guard, every kind refuses private, loopback, metadata, mapped,
// unspecified and numeric targets, names that resolve to them, the node's
// own subnet and its gateway, the center blocklist — before sending
// anything. IP literals and malformed hosts are refused by Check (rejected);
// names are accepted and then fail with blocked_by_policy.
func TestMustBlockEveryKind(t *testing.T) {
	trapPort, trapped := trapListener(t, "127.0.0.2:0")
	e := New(Options{
		Caps: allCaps,
		LocalNets: func() (netguard.LocalNets, error) {
			return netguard.LocalNets{
				Prefixes: []netip.Prefix{netip.MustParsePrefix("45.76.10.0/24")},
				Gateways: []netip.Addr{netip.MustParseAddr("61.140.1.1")},
			}, nil
		},
		Resolver: fakeResolver{"lan.test": "192.168.1.1", "meta.test": "169.254.169.254", "rebind.test": "10.0.0.5",
			"neighbour.test": "45.76.10.20", "gw.test": "61.140.1.1", "trap.test": "127.0.0.2",
			"nat64.test": "64:ff9b::a00:1", "bl.test": "93.184.215.14"},
	})
	bl := cfg
	bl.PolicyVersion, bl.BlockedCIDRs = 2, []string{"93.184.215.0/24", "2a01:4f8:1:2::/64"} // incl. the node's own IPs
	hosts := []string{"127.0.0.1", "127.0.0.2", "10.0.0.1", "172.16.5.4", "192.168.1.1", "100.64.0.1", "169.254.169.254",
		"100.100.100.200", "168.63.129.16", "0.0.0.0", "::", "::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1",
		"fd00:ec2::254", "fe80::1", "224.0.0.1", "255.255.255.255", "45.76.10.20", "61.140.1.1",
		"64:ff9b::a00:1", "2002:a00:1::1", "93.184.215.14", "2a01:4f8:1:2::99",
		"2130706433", "0x7f000001", "0177.0.0.1", "127.1",
		"lan.test", "meta.test", "rebind.test", "neighbour.test", "gw.test", "trap.test", "nat64.test", "bl.test"}
	for _, h := range hosts {
		bracket := h
		if strings.Contains(h, ":") {
			bracket = "[" + h + "]"
		}
		_, litErr := netip.ParseAddr(h)
		var api []proto.Task
		if caps.HTTP3 { // the builds that have the API check
			api = []proto.Task{
				task(proto.KindAPI, fmt.Sprintf(`{"url":"http://%s:%d/"}`, bracket, trapPort)),
				task(proto.KindAPI, fmt.Sprintf(`{"url":"https://%s:%d/","method":"POST","body":"x","once":true,"issued_at_ms":1}`, bracket, trapPort)),
				task(proto.KindAPI, fmt.Sprintf(`{"url":"https://api.example.com:%d/","resolve_ip":%q}`, trapPort, h)),
			}
		}
		for _, tk := range append(api,
			task(proto.KindHTTP, fmt.Sprintf(`{"url":"http://%s:%d/"}`, bracket, trapPort)),
			task(proto.KindPing, fmt.Sprintf(`{"host":%q}`, h)),
			task(proto.KindTCPing, fmt.Sprintf(`{"host":%q,"port":%d}`, h, trapPort)),
			task(proto.KindPingStream, fmt.Sprintf(`{"host":%q}`, h)),
			task(proto.KindTCPingStream, fmt.Sprintf(`{"host":%q,"port":%d}`, h, trapPort)),
			task(proto.KindTrace, fmt.Sprintf(`{"host":%q}`, h)),
			task(proto.KindMTR, fmt.Sprintf(`{"host":%q}`, h)),
			task(proto.KindDNS, fmt.Sprintf(`{"name":"example.com","resolver":%q}`, h)),
			task(proto.KindPollution, fmt.Sprintf(`{"name":"example.com","probe_ip":%q}`, h)),
			task(proto.KindDoH, fmt.Sprintf(`{"url":"https://%s:%d/dns-query","name":"example.com"}`, bracket, trapPort)),
			task(proto.KindDoH, fmt.Sprintf(`{"url":"https://dns.example.com:%d/dns-query","resolve_ip":%q,"name":"example.com"}`, trapPort, h)),
			task(proto.KindDoT, fmt.Sprintf(`{"host":%q,"port":%d,"name":"example.com"}`, h, trapPort)),
		) {
			code, msg := e.Check(tk, bl)
			if code != "" {
				if code != proto.CodeBlockedByPolicy && code != proto.CodeInvalidParams {
					t.Errorf("%s %s: Check = %s %s", tk.Kind, h, code, msg)
				}
				continue
			}
			if litErr == nil {
				t.Errorf("%s %s: an IP literal must be refused by Check", tk.Kind, h)
				continue
			}
			res := e.Run(context.Background(), tk, bl, nil)
			if res.Status != proto.StatusFailed || res.Code != proto.CodeBlockedByPolicy {
				t.Errorf("%s %s: %s/%s %s, want failed/blocked_by_policy", tk.Kind, h, res.Status, res.Code, res.Message)
			}
			if isStream(tk.Kind) {
				var sr proto.StreamResult
				if json.Unmarshal(res.Data, &sr) != nil || sr.Samples == nil {
					t.Errorf("%s %s: stream data = %s, want samples []", tk.Kind, h, res.Data)
				}
			}
		}
	}
	if n := trapped.Load(); n != 0 {
		t.Fatalf("the trap listener on 127.0.0.2 accepted %d connections", n)
	}
}

// TestSystemResolverExceptionIsNarrow: the node's own resolver answers a DNS
// task without a resolver, and nothing else can use that exception — not
// TCPing or HTTP to its address and port (by name or literal), nor a DNS task
// that names it.
func TestSystemResolverExceptionIsNarrow(t *testing.T) {
	sys, hits := startDNSWithTCPTrap(t) // a TCP trap on the resolver's own address and port
	e := New(Options{Caps: allCaps, LocalNets: noLocal, Resolver: fakeResolver{"sysdns.test": "127.0.0.1"},
		SystemDNS: func() (netip.AddrPort, error) { return sys, nil }})
	if res := e.Run(context.Background(), task(proto.KindDNS, `{"name":"example.com"}`), cfg, nil); res.Status != proto.StatusOK {
		t.Fatalf("system resolver: %s/%s %s", res.Status, res.Code, res.Message)
	}
	port := sys.Port()
	for _, c := range []struct {
		tk        proto.Task
		checkCode proto.ErrorCode
	}{
		{task(proto.KindTCPing, fmt.Sprintf(`{"host":"sysdns.test","port":%d,"count":1}`, port)), ""},
		{task(proto.KindHTTP, fmt.Sprintf(`{"url":"http://sysdns.test:%d/"}`, port)), ""},
		{task(proto.KindTCPing, fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"count":1}`, port)), proto.CodeBlockedByPolicy},
		{task(proto.KindHTTP, fmt.Sprintf(`{"url":"http://127.0.0.1:%d/"}`, port)), proto.CodeBlockedByPolicy},
		{task(proto.KindDNS, fmt.Sprintf(`{"name":"example.com","resolver":"127.0.0.1:%d"}`, port)), proto.CodeBlockedByPolicy},
	} {
		code, msg := e.Check(c.tk, cfg)
		if code != c.checkCode {
			t.Errorf("%s: Check = %q %q, want %q", c.tk.Kind, code, msg, c.checkCode)
			continue
		}
		if code != "" {
			continue
		}
		res := e.Run(context.Background(), c.tk, cfg, nil)
		if res.Status != proto.StatusFailed || res.Code != proto.CodeBlockedByPolicy {
			t.Errorf("%s: %s/%s %s, want failed/blocked_by_policy", c.tk.Kind, res.Status, res.Code, res.Message)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the resolver's TCP port accepted %d connections", n)
	}
}

// TestCancelAndTimeoutKeepPartialData: a stream cancelled, or whose deadline
// passes, in the middle of its run ends cancelled (timeout) and its result
// still carries every sample taken, the ones emitted live. The run is ended
// on its third sample, not at a set time: a cancel 100 ms after the start
// found no sample yet under -race on a busy CI host (its CPU quota spent),
// and the probe drops a probe still in flight at the cancel.
func TestCancelAndTimeoutKeepPartialData(t *testing.T) {
	const taken = 3 // samples taken before the run is ended
	e := New(Options{Caps: allCaps, LocalNets: noLocal, WrapGuardForTest: allowLo, StreamInterval: 20 * time.Millisecond})
	run := func(ctx context.Context, name string, end func(), tk proto.Task, status proto.Status, code proto.ErrorCode) {
		t.Helper()
		rec := &recorder{}
		res := e.Run(ctx, tk, cfg, func(step int, data any) {
			rec.emit(step, data)
			if step == taken {
				end() // Run's context is done when end returns: no further sample is taken
			}
		})
		var sr proto.StreamResult
		if res.Status != status || res.Code != code || json.Unmarshal(res.Data, &sr) != nil || len(sr.Samples) != taken || len(rec.data) != taken {
			t.Fatalf("%s: %s/%s %q, %d samples (%d emitted), want %s/%s with %d", name, res.Status, res.Code, res.Message,
				len(sr.Samples), len(rec.data), status, code, taken)
		}
		for i, s := range sr.Samples {
			if s != rec.data[i] {
				t.Errorf("%s: sample %d = %+v, emitted %+v", name, i+1, s, rec.data[i])
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	run(ctx, "cancel", cancel, task(proto.KindPingStream, `{"host":"127.0.0.1","duration_sec":60}`), proto.StatusCancelled, "")
	dl := newDeadlineCtx()
	run(dl, "deadline", dl.pass, task(proto.KindTCPingStream, fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"duration_sec":60}`, listener(t))),
		proto.StatusTimeout, proto.CodeTimeout)
}

// deadlineCtx is a context whose deadline passes when the test calls pass,
// not at a time set in advance (Err is then context.DeadlineExceeded). The
// contexts derived from it, Run's own included, end inside pass: since Go 1.21
// the context package hands their cancellation to the parent's AfterFunc
// method, as context.AfterFunc does.
type deadlineCtx struct {
	context.Context // context.Background(): no deadline, no values
	done            chan struct{}
	mu              sync.Mutex
	passed          bool
	after           map[*func()]bool
}

func newDeadlineCtx() *deadlineCtx {
	return &deadlineCtx{Context: context.Background(), done: make(chan struct{}), after: map[*func()]bool{}}
}

func (c *deadlineCtx) Done() <-chan struct{} { return c.done }

func (c *deadlineCtx) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// AfterFunc runs f once the deadline has passed; stop reports whether it
// kept f from running.
func (c *deadlineCtx) AfterFunc(f func()) (stop func() bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.passed {
		go f()
		return func() bool { return false }
	}
	key := &f
	c.after[key] = true
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		ok := c.after[key]
		delete(c.after, key)
		return ok
	}
}

func (c *deadlineCtx) pass() {
	c.mu.Lock()
	if c.passed {
		c.mu.Unlock()
		return
	}
	c.passed = true
	close(c.done)
	after := c.after
	c.after = map[*func()]bool{}
	c.mu.Unlock()
	for f := range after {
		(*f)()
	}
}

func TestStreamFailureStillCarriesSamples(t *testing.T) {
	e := New(Options{Caps: allCaps, LocalNets: noLocal, Resolver: fakeResolver{}})
	res := e.Run(context.Background(), task(proto.KindTCPingStream, `{"host":"gone.example.com","port":80}`), cfg, nil)
	var sr proto.StreamResult
	if res.Status != proto.StatusFailed || res.Code != proto.CodeDNSFailed || json.Unmarshal(res.Data, &sr) != nil || sr.Samples == nil {
		t.Fatalf("%s/%s data=%s", res.Status, res.Code, res.Data)
	}
	if err := schemacheck.ValidateFile("result-stream.json", res.Data); err != nil {
		t.Fatal(err)
	}
}

func TestGuardCache(t *testing.T) {
	e := New(Options{Caps: allCaps, LocalNets: noLocal})
	g1, err := e.guardFor(cfg)
	if err != nil {
		t.Fatal(err)
	}
	g2, _ := e.guardFor(cfg)
	if g1 != g2 {
		t.Fatal("same config must reuse the guard")
	}
	c2 := cfg
	c2.BlockedCIDRs = []string{"1.1.1.1"}
	g3, _ := e.guardFor(c2)
	if g3 == g1 || g3.Check(netip.MustParseAddr("1.1.1.1")) == nil {
		t.Fatal("changed blocklist must rebuild the guard")
	}
}

func TestEstimateBytes(t *testing.T) {
	mk := func(kind proto.Kind, params string, v any) (proto.Task, proto.Result) {
		b, _ := json.Marshal(v)
		return task(kind, params), proto.Result{Status: proto.StatusOK, Data: b}
	}
	tk, r := mk(proto.KindHTTP, `{"url":"https://example.com/"}`, proto.HTTPResult{URL: "https://example.com/b", BodyBytes: 100000,
		Hops: []proto.HTTPHop{{URL: "https://example.com/"}}})
	if got := EstimateBytes(tk, r); got != 100000+2*(httpExchange+tlsHandshake) {
		t.Errorf("http = %d", got)
	}
	tk, r = mk(proto.KindPing, `{"host":"example.com","size_bytes":100}`, proto.PingResult{Stats: proto.RTTStats{Sent: 4, Received: 3}})
	if got := EstimateBytes(tk, r); got != 7*(100+packetOverhead) {
		t.Errorf("ping = %d", got)
	}
	tk, r = mk(proto.KindMTR, `{"host":"example.com"}`, proto.MTRResult{Hops: []proto.MTRHop{{Sent: 10}, {Sent: 10}}})
	if got := EstimateBytes(tk, r); got != 20*2*packetOverhead {
		t.Errorf("mtr = %d", got)
	}
	if got := EstimateBytes(tk, Rejected(tk, proto.CodeNodeBusy, "")); got != 0 {
		t.Errorf("rejected = %d", got)
	}
	// Encrypted DNS: a handshake for the first connection and for every
	// query on a new one, a query each, the answer for every answered one.
	tk, r = mk(proto.KindDoH, `{"url":"https://dns.example.com/","name":"example.com","count":3}`, proto.EncDNSResult{
		Queries: []proto.EncDNSQuery{{Ms: 9}, {Ms: 2, Reused: true}, {Ms: 8}},
		TLS:     &proto.EncDNSTLS{}, HTTP: &proto.EncDNSHTTP{BodyBytes: 100}, DNS: &proto.EncDNSAnswer{Bytes: 100}})
	if got := EstimateBytes(tk, r); got != 2*tlsHandshake+3*(encQuery+100) {
		t.Errorf("doh = %d", got)
	}
	tk, r = mk(proto.KindDoT, `{"host":"dns.example.com","name":"example.com","count":3}`, proto.EncDNSResult{
		Queries: []proto.EncDNSQuery{{Ms: 9}, {Ms: -1, Reused: true}}, TLS: &proto.EncDNSTLS{}, DNS: &proto.EncDNSAnswer{Bytes: 60}})
	if got := EstimateBytes(tk, r); got != tlsHandshake+2*encQuery+60 {
		t.Errorf("dot = %d", got)
	}
	tk, r = mk(proto.KindDoT, `{"host":"dns.example.com","name":"example.com"}`, proto.EncDNSResult{
		Queries: []proto.EncDNSQuery{}, TLS: &proto.EncDNSTLS{Verified: false}})
	if got := EstimateBytes(tk, r); got != tlsHandshake {
		t.Errorf("dot, certificate refused = %d", got)
	}
	tk, r = mk(proto.KindDoT, `{"host":"dns.example.com","name":"example.com"}`, proto.EncDNSResult{Queries: []proto.EncDNSQuery{}})
	if got := EstimateBytes(tk, r); got != 0 {
		t.Errorf("dot, connect refused = %d", got)
	}
	// The DoH response of a failed first query was read: its body counts.
	tk, r = mk(proto.KindDoH, `{"url":"https://dns.example.com/","name":"example.com"}`, proto.EncDNSResult{
		Queries: []proto.EncDNSQuery{{Ms: -1}}, TLS: &proto.EncDNSTLS{}, HTTP: &proto.EncDNSHTTP{Status: 200, BodyBytes: 65536}})
	if got := EstimateBytes(tk, r); got != tlsHandshake+encQuery+65536 {
		t.Errorf("doh, answer too large = %d", got)
	}
	// An API check: what the http kind counts, and the caller's headers and body
	// once they were sent.
	const post = `{"url":"https://example.com/","method":"POST","headers":[{"name":"X-A","value":"12345"}],"body":"0123456789","once":true,"issued_at_ms":1}`
	tk, r = mk(proto.KindAPI, post, proto.APIResult{HTTP: proto.HTTPResult{URL: "https://example.com/", BodyBytes: 100}, Sent: true})
	if got := EstimateBytes(tk, r); got != 100+httpExchange+tlsHandshake+3+5+4+10 {
		t.Errorf("api = %d", got)
	}
	tk, r = mk(proto.KindAPI, post, proto.APIResult{HTTP: proto.HTTPResult{URL: "https://example.com/"}})
	if got := EstimateBytes(tk, r); got != httpExchange+tlsHandshake {
		t.Errorf("api, not sent = %d", got)
	}
	tk, r = mk(proto.KindAPI, post, proto.APIResult{})
	r.Status, r.Code = proto.StatusFailed, proto.CodeDNSFailed
	if got := EstimateBytes(tk, r); got != dnsExchange {
		t.Errorf("api, no such name = %d", got)
	}
	r.Code = proto.CodeBlockedByPolicy
	if got := EstimateBytes(tk, r); got != 0 {
		t.Errorf("api, blocked = %d", got)
	}
	r.Status, r.Code, r.Data = proto.StatusFailed, proto.CodeInternal, nil
	if got := EstimateBytes(tk, r); got != httpExchange+tlsHandshake+3+5+4+10 {
		t.Errorf("api, no data = %d", got)
	}
	// No TLS session: nothing was sent, whatever the queries say.
	tk, r = mk(proto.KindDoH, `{"url":"https://dns.example.com/","name":"example.com"}`, proto.EncDNSResult{
		Queries: []proto.EncDNSQuery{{Ms: -1}}})
	if got := EstimateBytes(tk, r); got != 0 {
		t.Errorf("doh, no connection = %d", got)
	}
}

// TestEstimateBytesCountsWhatTheResultDoesNotShow: the hoster's traffic caps
// rest on EstimateBytes, so traffic must not go uncounted because the result
// does not list it, nor be charged for a task that sent nothing. A task refused
// before it sent anything (blocked_by_policy, invalid_params, unsupported,
// without data) costs nothing, a DNS trace included. A DNS trace also asks
// servers that are not among its steps (name servers of a delegation without
// glue are looked up from the root, silent servers are skipped): it counts its
// steps plus traceUnseenQueries, at most MaxTraceQueries. A task that failed
// without data still sent what its parameters allow.
func TestEstimateBytesCountsWhatTheResultDoesNotShow(t *testing.T) {
	steps := func(n int) json.RawMessage {
		b, _ := json.Marshal(proto.DNSResult{Trace: make([]proto.DNSTraceStep, n)})
		return b
	}
	dnsTrace := task(proto.KindDNS, `{"name":"example.com","trace":true}`)
	failed := func(code proto.ErrorCode) proto.Result { return proto.Result{Status: proto.StatusFailed, Code: code} }
	for _, c := range []struct {
		name string
		tk   proto.Task
		r    proto.Result
		want int64
	}{
		{"dns trace ok", dnsTrace, proto.Result{Status: proto.StatusOK, Data: steps(3)}, (3 + traceUnseenQueries) * dnsExchange},
		{"dns trace, long", dnsTrace, proto.Result{Status: proto.StatusOK, Data: steps(38)}, dnsprobe.MaxTraceQueries * dnsExchange},
		{"dns trace, partial", dnsTrace, proto.Result{Status: proto.StatusFailed, Code: proto.CodeDNSFailed, Data: steps(3)}, (3 + traceUnseenQueries) * dnsExchange},
		{"dns trace, no data", dnsTrace, failed(proto.CodeTimeout), traceUnseenQueries * dnsExchange},
		{"dns trace, blocked root", dnsTrace, failed(proto.CodeBlockedByPolicy), 0},
		{"dns trace, invalid", dnsTrace, failed(proto.CodeInvalidParams), 0},
		{"dns trace, blocked after steps", dnsTrace, proto.Result{Status: proto.StatusFailed, Code: proto.CodeBlockedByPolicy, Data: steps(2)}, (2 + traceUnseenQueries) * dnsExchange},
		{"dns, timeout", task(proto.KindDNS, `{"name":"example.com"}`), failed(proto.CodeTimeout), 3 * dnsExchange},
		{"dns, cancelled", task(proto.KindDNS, `{"name":"example.com"}`), proto.Result{Status: proto.StatusCancelled}, 3 * dnsExchange},
		{"pollution, timeout", task(proto.KindPollution, `{"name":"example.com","probe_ip":"8.8.8.8"}`), proto.Result{Status: proto.StatusTimeout, Code: proto.CodeTimeout}, dnsExchange},
		{"http, connect failed", task(proto.KindHTTP, `{"url":"https://example.com/"}`), failed(proto.CodeConnectFailed), httpExchange + tlsHandshake},
		{"ping, internal", task(proto.KindPing, `{"host":"example.com","count":4,"size_bytes":100}`), failed(proto.CodeInternal), 8 * (100 + packetOverhead)},
		{"tcping, timeout", task(proto.KindTCPing, `{"host":"example.com","port":443,"count":3}`), failed(proto.CodeTimeout), 3 * 5 * packetOverhead},
		{"trace, internal", task(proto.KindTrace, `{"host":"example.com","max_hops":20,"queries":3}`), failed(proto.CodeInternal), 20 * 3 * 2 * packetOverhead},
		{"mtr, internal", task(proto.KindMTR, `{"host":"example.com","max_hops":20,"rounds":10}`), failed(proto.CodeInternal), 20 * 10 * 2 * packetOverhead},
		// Refused before a packet was sent.
		{"blocked", task(proto.KindPing, `{"host":"example.com"}`), failed(proto.CodeBlockedByPolicy), 0},
		{"invalid", task(proto.KindPing, `{"host":"example.com"}`), failed(proto.CodeInvalidParams), 0},
		{"unsupported", task(proto.KindTrace, `{"host":"example.com"}`), failed(proto.CodeUnsupported), 0},
		{"name not found", task(proto.KindPing, `{"host":"example.com"}`), failed(proto.CodeDNSFailed), dnsExchange},
		{"doh, resolver name not found", task(proto.KindDoH, `{"url":"https://dns.example.com/","name":"example.com"}`), failed(proto.CodeDNSFailed), dnsExchange},
		{"doh, timeout", task(proto.KindDoH, `{"url":"https://dns.example.com/","name":"example.com","count":3}`), failed(proto.CodeTimeout), tlsHandshake + 3*encQuery},
		{"dot, blocked", task(proto.KindDoT, `{"host":"dns.example.com","name":"example.com"}`), failed(proto.CodeBlockedByPolicy), 0},
		{"dot, cancelled", task(proto.KindDoT, `{"host":"dns.example.com","name":"example.com"}`), proto.Result{Status: proto.StatusCancelled}, tlsHandshake + 2*encQuery},
	} {
		if got := EstimateBytes(c.tk, c.r); got != c.want {
			t.Errorf("%s = %d, want %d", c.name, got, c.want)
		}
	}
}

// blockAfter lets the first n checks through (the real guard plus 127.0.0.1)
// and refuses every later one, as a guard does when the node's networks change
// in the middle of a task. calls counts every check, let through or refused.
type blockAfter struct {
	inner netguard.Checker
	left  atomic.Int32
	calls atomic.Int32
}

func (b *blockAfter) Check(a netip.Addr) error {
	b.calls.Add(1)
	if b.left.Add(-1) < 0 {
		return &netguard.BlockedError{IP: a, Reason: netguard.ReasonLocalSubnet}
	}
	return b.inner.Check(a)
}

// blockingExec passes the first passes checks of every task. Run asks the
// guard once for the target literal (prepare), once in netguard.Resolve and
// once per connect (the dialer's Control re-check). checks returns how many
// times the guard of the latest task was asked. StreamInterval stays at its
// default of 1 s: in a synctest bubble the interval costs no real time, and it
// caps the stream's timeout per connect, which the net package turns into a
// deadline on the real clock: 1 s for a real loopback connect, not 10 ms.
func blockingExec(passes int32) (e *Executor, checks func() int32) {
	var latest atomic.Pointer[blockAfter]
	e = New(Options{Caps: allCaps, LocalNets: noLocal,
		WrapGuardForTest: func(c netguard.Checker) netguard.Checker {
			b := &blockAfter{inner: allowLo(c)}
			b.left.Store(passes)
			latest.Store(b)
			return b
		}})
	return e, func() int32 {
		if b := latest.Load(); b != nil {
			return b.calls.Load()
		}
		return 0
	}
}

// TestBlockedMidRunKeepsPartialData: a target found blocked after some probes
// succeeded ends failed/blocked_by_policy and still carries what was measured
// — TCPing's stats, the stream's samples, the hops of an HTTP redirect chain.
// The block ends the run.
//
// The guard lets the first two connects through and refuses the third. The
// TCPing cases run in a synctest bubble, so the result does not depend on how
// busy the host is: the bubble's clock moves only when every goroutine of the
// run is durably blocked (on a timer or a channel of the bubble), so probe n+1
// goes out only once probe n has finished, and the block at probe 3 cancels
// the run before the clock can reach probe 4. Under the real clock, with
// probes 10 ms apart (the interval this test used then), a busy host sent
// probes 4 and 5 before probe 3's connect reached the guard (sent 5, rtts
// [x y -1 -1 -1]). The connects are real (loopback); a goroutine waiting on the
// network is not durably blocked, so the bubble's clock stands still while a
// connect is in flight and the RTTs measured here read 0 ms.
func TestBlockedMidRunKeepsPartialData(t *testing.T) {
	// The listener must stay outside the bubbles below: its Accept goroutine
	// waits on the network, so it is never durably blocked, and inside a
	// bubble the clock would never move again and the test would hang until
	// go test's -timeout instead of failing (Run's task timeout is on the
	// bubble's clock too and could not end it either).
	port := listener(t)
	// The guard checks of a run blocked at its third connect: the target
	// literal (prepare), netguard.Resolve and three connects. One more would
	// be a connect that reached the guard after the block.
	const checksToBlock = 5
	t.Run("tcping", func(t *testing.T) {
		var res proto.Result
		var checks int32
		synctest.Test(t, func(t *testing.T) {
			e, n := blockingExec(4)
			// timeout_ms at its maximum: a connect is real I/O, the one thing
			// here on the real clock.
			res = e.Run(context.Background(), task(proto.KindTCPing,
				fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"count":5,"timeout_ms":%d}`, port, proto.MaxTCPingTimeoutMs)), cfg, nil)
			checks = n()
		})
		var tr proto.TCPingResult
		if res.Status != proto.StatusFailed || res.Code != proto.CodeBlockedByPolicy || json.Unmarshal(res.Data, &tr) != nil {
			t.Fatalf("%s/%s %q data=%s", res.Status, res.Code, res.Message, res.Data)
		}
		// Probes 1 and 2 connected, probe 3 was blocked and is the lost one,
		// and the block ended the run: probes 4 and 5 were never sent, so they
		// are not in the stats, and no connect reached the guard after the
		// block.
		s := tr.Stats
		if s.Sent != 3 || len(s.RTTs) != s.Sent || s.Received != 2 ||
			s.RTTs[0] == core.Lost || s.RTTs[1] == core.Lost || s.RTTs[2] != core.Lost {
			t.Fatalf("stats %+v, want sent 3, received 2, rtts [x y %v]; data=%s", s, core.Lost, res.Data)
		}
		if checks != checksToBlock {
			t.Errorf("the guard was asked %d times, want %d: a connect reached it after the block", checks, checksToBlock)
		}
		// No kernel round trips in the bubble: the agent's time for a connect
		// (took) is 0 on its clock, and a kernel round trip longer than the
		// agent's own time is not this connect's (rxstamp/tcprtt.go,
		// connectSample), so every sample is dropped. That tcp_rtt_us lines up
		// with the RTTs of a run ended early (the same kernelRTTs(len(rtts))) is
		// guarded by pingprobe's TestTCPingCancelCountsOnlyProbesSent.
		if tr.TCPRTTMicros != nil {
			t.Errorf("tcp_rtt_us = %v, want none in the bubble (took is 0 there)", tr.TCPRTTMicros)
		}
		if res.Message != blockedMsg {
			t.Errorf("message = %q", res.Message)
		}
		if err := schemacheck.ValidateFile("result-tcping.json", res.Data); err != nil {
			t.Error(err)
		}
		valid(t, "result.json", res)
	})
	t.Run("tcping_stream", func(t *testing.T) {
		rec := &recorder{}
		var res proto.Result
		var checks int32
		synctest.Test(t, func(t *testing.T) {
			e, n := blockingExec(4)
			res = e.Run(context.Background(),
				task(proto.KindTCPingStream, fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"duration_sec":60}`, port)), cfg, rec.emit)
			checks = n()
		})
		var sr proto.StreamResult
		if res.Status != proto.StatusFailed || res.Code != proto.CodeBlockedByPolicy || json.Unmarshal(res.Data, &sr) != nil {
			t.Fatalf("%s/%s %q data=%s", res.Status, res.Code, res.Message, res.Data)
		}
		// Samples 1 and 2 were taken and emitted; the blocked third connect
		// ended the stream and is no sample.
		if len(sr.Samples) != 2 || len(rec.data) != 2 || sr.Samples[0].Seq != 1 || sr.Samples[1].Seq != 2 {
			t.Fatalf("%d samples (%d emitted), want seq 1 and 2; data=%s", len(sr.Samples), len(rec.data), res.Data)
		}
		for i, s := range sr.Samples {
			if s != rec.data[i] {
				t.Errorf("sample %d = %+v, emitted %+v", i+1, s, rec.data[i])
			}
		}
		if checks != checksToBlock {
			t.Errorf("the guard was asked %d times, want %d: a connect reached it after the block", checks, checksToBlock)
		}
		if res.Message != blockedMsg {
			t.Errorf("message = %q", res.Message)
		}
		if err := schemacheck.ValidateFile("result-stream.json", res.Data); err != nil {
			t.Error(err)
		}
	})
	t.Run("http_redirect", func(t *testing.T) {
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, fmt.Sprintf("http://lan.test:%d/", srv.Listener.Addr().(*net.TCPAddr).Port), http.StatusFound)
		}))
		defer srv.Close()
		e := New(Options{Caps: allCaps, LocalNets: noLocal, WrapGuardForTest: allowLo, Resolver: fakeResolver{"lan.test": "192.168.1.1"}})
		res := e.Run(context.Background(), task(proto.KindHTTP, fmt.Sprintf(`{"url":%q,"max_redirects":3}`, srv.URL)), cfg, nil)
		var hr proto.HTTPResult
		if res.Status != proto.StatusFailed || res.Code != proto.CodeBlockedByPolicy || json.Unmarshal(res.Data, &hr) != nil ||
			len(hr.Hops) != 1 || hr.Hops[0].Status != http.StatusFound {
			t.Fatalf("%s/%s %q data=%s", res.Status, res.Code, res.Message, res.Data)
		}
		if err := schemacheck.ValidateFile("result-http.json", res.Data); err != nil {
			t.Error(err)
		}
		if res.Message != blockedMsg {
			t.Errorf("message = %q", res.Message)
		}
	})
}

// blockedMsg is the one message of every refused target: no address, no
// name, and no reason (which would tell a node's subnet or gateway from a
// private address, or a name on the hoster's network from one that does not
// exist).
const blockedMsg = "target blocked by policy"

// TestBlockedMessageHasNoReason: whatever refused the target (a private
// address, the node's own subnet or gateway, the center blocklist with the
// node's own public address), the message is the same, before ack (Check) and
// after (Run), so a test cannot map the node's network by comparing them.
func TestBlockedMessageHasNoReason(t *testing.T) {
	e := New(Options{Caps: allCaps,
		LocalNets: func() (netguard.LocalNets, error) {
			return netguard.LocalNets{Prefixes: []netip.Prefix{netip.MustParsePrefix("45.76.10.0/24")},
				Gateways: []netip.Addr{netip.MustParseAddr("61.140.1.1")}}, nil
		},
		Resolver: fakeResolver{"sub.test": "45.76.10.20", "gw.test": "61.140.1.1", "own.test": "93.184.215.14", "lan.test": "10.1.1.1"}})
	bl := cfg
	bl.PolicyVersion, bl.BlockedCIDRs = 2, []string{"93.184.215.14/32"}
	for _, h := range []string{"45.76.10.20", "61.140.1.1", "93.184.215.14", "10.1.1.1"} {
		if code, msg := e.Check(task(proto.KindPing, fmt.Sprintf(`{"host":%q}`, h)), bl); code != proto.CodeBlockedByPolicy || msg != blockedMsg {
			t.Errorf("Check %s = %q %q, want %q", h, code, msg, blockedMsg)
		}
	}
	for _, h := range []string{"sub.test", "gw.test", "own.test", "lan.test"} {
		res := e.Run(context.Background(), task(proto.KindTCPing, fmt.Sprintf(`{"host":%q,"port":80,"count":1}`, h)), bl, nil)
		if res.Code != proto.CodeBlockedByPolicy || res.Message != blockedMsg {
			t.Errorf("Run %s = %s %q, want %q", h, res.Code, res.Message, blockedMsg)
		}
	}
}

// TestLocalNamesAreRefusedWithoutLookup: a probe target under a local-use
// suffix, or a single label, is refused as blocked_by_policy before the node's
// resolver is asked, whether or not the name exists on the hoster's network:
// otherwise dns_failed against blocked_by_policy would tell which names exist
// there (its /etc/hosts, dnsmasq leases, a company's internal zone). DNS tasks
// refuse such names in their params already (proto.DNSParams).
func TestLocalNamesAreRefusedWithoutLookup(t *testing.T) {
	var lookups atomic.Int32
	r := resolverFunc(func(_ context.Context, _, host string) ([]netip.Addr, error) {
		lookups.Add(1)
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	})
	e := New(Options{Caps: allCaps, LocalNets: noLocal, Resolver: r})
	for _, h := range []string{"nas", "localhost", "router.lan", "printer.local", "x.home.arpa", "db.internal", "a.b.localhost", "router.lan."} {
		for _, tk := range []proto.Task{
			task(proto.KindHTTP, fmt.Sprintf(`{"url":"http://%s/"}`, h)),
			task(proto.KindPing, fmt.Sprintf(`{"host":%q}`, h)),
			task(proto.KindTCPing, fmt.Sprintf(`{"host":%q,"port":80}`, h)),
			task(proto.KindPingStream, fmt.Sprintf(`{"host":%q}`, h)),
			task(proto.KindTCPingStream, fmt.Sprintf(`{"host":%q,"port":80}`, h)),
			task(proto.KindTrace, fmt.Sprintf(`{"host":%q}`, h)),
			task(proto.KindMTR, fmt.Sprintf(`{"host":%q}`, h)),
		} {
			if code, _ := e.Check(tk, cfg); code != "" {
				if code != proto.CodeInvalidParams && code != proto.CodeBlockedByPolicy {
					t.Errorf("%s %s: Check = %s", tk.Kind, h, code)
				}
				continue
			}
			res := e.Run(context.Background(), tk, cfg, nil)
			if res.Status != proto.StatusFailed || res.Code != proto.CodeBlockedByPolicy || res.Message != blockedMsg {
				t.Errorf("%s %s: %s/%s %q, want failed/blocked_by_policy", tk.Kind, h, res.Status, res.Code, res.Message)
			}
		}
	}
	if n := lookups.Load(); n != 0 {
		t.Fatalf("local names were looked up %d times", n)
	}
}

type resolverFunc func(ctx context.Context, network, host string) ([]netip.Addr, error)

func (f resolverFunc) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return f(ctx, network, host)
}

// TestBlockedMessageHasNoAddress: the message of a blocked name must not tell
// what the node's LAN resolver answered, nor which name was asked.
func TestBlockedMessageHasNoAddress(t *testing.T) {
	e := New(Options{Caps: allCaps, LocalNets: noLocal, Resolver: fakeResolver{"lan.test": "192.168.1.1"}})
	for _, tk := range []proto.Task{
		task(proto.KindHTTP, `{"url":"http://lan.test/"}`),
		task(proto.KindPing, `{"host":"lan.test"}`),
		task(proto.KindTCPing, `{"host":"lan.test","port":80}`),
		task(proto.KindTCPingStream, `{"host":"lan.test","port":80}`),
		task(proto.KindTrace, `{"host":"lan.test"}`),
		task(proto.KindMTR, `{"host":"lan.test"}`),
	} {
		res := e.Run(context.Background(), tk, cfg, nil)
		if res.Status != proto.StatusFailed || res.Code != proto.CodeBlockedByPolicy {
			t.Errorf("%s: %s/%s %s", tk.Kind, res.Status, res.Code, res.Message)
		}
		if res.Message != blockedMsg || strings.Contains(res.Message, "192.168") || strings.Contains(res.Message, "lan.test") {
			t.Errorf("%s: message = %q", tk.Kind, res.Message)
		}
	}
	// Check refuses a literal with the same wording.
	if code, msg := e.Check(task(proto.KindPing, `{"host":"10.0.0.1"}`), cfg); code != proto.CodeBlockedByPolicy || msg != blockedMsg {
		t.Errorf("Check = %q %q", code, msg)
	}
}

// TestPanicBecomesInternal: a panic on the task goroutine (here: in the
// runtime's emit callback) ends failed/internal; a stream keeps Samples = [].
func TestPanicBecomesInternal(t *testing.T) {
	res := loExec().Run(context.Background(),
		task(proto.KindTCPingStream, fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"duration_sec":60}`, listener(t))), cfg,
		func(int, any) { panic("boom") })
	var sr proto.StreamResult
	if res.Status != proto.StatusFailed || res.Code != proto.CodeInternal || !strings.Contains(res.Message, "boom") ||
		json.Unmarshal(res.Data, &sr) != nil || sr.Samples == nil || len(sr.Samples) != 0 || res.FinishedUnixMs < res.StartedUnixMs {
		t.Fatalf("%s/%s %q data=%s", res.Status, res.Code, res.Message, res.Data)
	}
	if err := schemacheck.ValidateFile("result-stream.json", res.Data); err != nil {
		t.Fatal(err)
	}
	valid(t, "result.json", res)
	// Check never panics into the runtime either.
	e := New(Options{Caps: allCaps, LocalNets: noLocal,
		WrapGuardForTest: func(netguard.Checker) netguard.Checker { return panicChecker{} }})
	if code, msg := e.Check(task(proto.KindPing, `{"host":"127.0.0.1"}`), cfg); code != proto.CodeInternal || !strings.Contains(msg, "panic") {
		t.Fatalf("Check = %q %q", code, msg)
	}
}

type panicChecker struct{}

func (panicChecker) Check(netip.Addr) error { panic("checker bug") }

// TestHTTPTimeoutMsBoundsTheTask: httpprobe does not apply timeout_ms itself;
// the executor's proto.TaskTimeout does.
func TestHTTPTimeoutMsBoundsTheTask(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	t0 := time.Now()
	res := loExec().Run(context.Background(), task(proto.KindHTTP, fmt.Sprintf(`{"url":%q,"timeout_ms":300}`, srv.URL)), cfg, nil)
	if res.Status != proto.StatusTimeout || res.Code != proto.CodeTimeout || time.Since(t0) > 10*time.Second {
		t.Fatalf("%s/%s %q after %v", res.Status, res.Code, res.Message, time.Since(t0))
	}
	valid(t, "result.json", res)
}

// TestFinish covers what Run does with what a probe returned.
func TestFinish(t *testing.T) {
	stream := task(proto.KindTCPingStream, `{}`)
	httpTask := task(proto.KindHTTP, `{}`)
	pollution := task(proto.KindPollution, `{}`)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancel2 := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel2()
	<-expired.Done()
	partial := json.RawMessage(`{"url":"http://example.com/","status":200}`)
	polData := json.RawMessage(`{"probe_ip":"1.1.1.1","got_answer":false,"time_ms":0}`)

	// Data over the limit: failed/internal; a stream keeps an empty StreamResult.
	big := json.RawMessage(strings.Repeat(" ", MaxDataBytes+1))
	r := finish(context.Background(), stream, base(stream), big, nil)
	var sr proto.StreamResult
	if r.Status != proto.StatusFailed || r.Code != proto.CodeInternal || json.Unmarshal(r.Data, &sr) != nil || sr.Samples == nil || len(sr.Samples) != 0 {
		t.Errorf("oversize stream: %+v", r)
	}
	if err := schemacheck.ValidateFile("result-stream.json", r.Data); err != nil {
		t.Error(err)
	}
	if r = finish(context.Background(), httpTask, base(httpTask), big, nil); r.Status != proto.StatusFailed || r.Code != proto.CodeInternal || r.Data != nil {
		t.Errorf("oversize http: %+v", r)
	}
	if r = finish(context.Background(), httpTask, base(httpTask), big[:MaxDataBytes], nil); r.Status != proto.StatusOK {
		t.Errorf("data of exactly MaxDataBytes: %+v", r)
	}

	// A context that ended wins even over a probe that returned without error.
	if r = finish(ended, httpTask, base(httpTask), partial, nil); r.Status != proto.StatusCancelled || r.Code != "" || string(r.Data) != string(partial) {
		t.Errorf("cancelled, nil error: %+v", r)
	}
	if r = finish(expired, httpTask, base(httpTask), partial, nil); r.Status != proto.StatusTimeout || r.Code != proto.CodeTimeout || string(r.Data) != string(partial) {
		t.Errorf("expired, nil error: %+v", r)
	}
	if r = finish(expired, stream, base(stream), nil, context.DeadlineExceeded); r.Status != proto.StatusTimeout || r.Data == nil {
		t.Errorf("expired stream without data: %+v", r)
	}

	// Pollution: its {got_answer:false} next to a ctx error is not "no
	// pollution", so data stays only on ok.
	if r = finish(ended, pollution, base(pollution), polData, context.Canceled); r.Status != proto.StatusCancelled || r.Data != nil {
		t.Errorf("pollution cancelled: %+v", r)
	}
	if r = finish(ended, pollution, base(pollution), polData, nil); r.Status != proto.StatusCancelled || r.Data != nil {
		t.Errorf("pollution cancelled, nil error: %+v", r)
	}
	if r = finish(expired, pollution, base(pollution), polData, context.DeadlineExceeded); r.Status != proto.StatusTimeout || r.Data != nil {
		t.Errorf("pollution timeout: %+v", r)
	}
	if r = finish(context.Background(), pollution, base(pollution), polData, nil); r.Status != proto.StatusOK || string(r.Data) != string(polData) {
		t.Errorf("pollution ok: %+v", r)
	}

	// An error that is not the context's keeps its data; the status never is rejected.
	if r = finish(context.Background(), httpTask, base(httpTask), partial, &netguard.BlockedError{IP: lo, Reason: netguard.ReasonLoopback}); r.Status != proto.StatusFailed ||
		r.Code != proto.CodeBlockedByPolicy || r.Message != blockedMsg || string(r.Data) != string(partial) {
		t.Errorf("blocked: %+v", r)
	}
}

// TestFinishBlockedRaceHasNoAddress: a task whose target was refused at the
// same moment its context ended is cancelled or timed out, and its message
// must still not show the refused address or the name the node's resolver
// turned into it.
func TestFinishBlockedRaceHasNoAddress(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancel2 := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel2()
	<-expired.Done()
	blocked := &netguard.BlockedError{Host: "printer.lan", IP: netip.MustParseAddr("192.168.1.77"), Reason: netguard.ReasonPrivate}
	errs := map[string]error{
		"bare":    blocked,
		"wrapped": fmt.Errorf("dial tcp: %w", blocked),
		"failure": core.Fail(proto.StatusFailed, proto.CodeConnectFailed, fmt.Errorf("get: %w", blocked)),
		"joined":  errors.Join(context.Canceled, blocked),
	}
	for _, c := range []struct {
		name   string
		ctx    context.Context
		status proto.Status
		code   proto.ErrorCode
	}{
		{"cancelled", ended, proto.StatusCancelled, ""},
		{"timeout", expired, proto.StatusTimeout, proto.CodeTimeout},
		{"blocked", context.Background(), proto.StatusFailed, proto.CodeBlockedByPolicy},
	} {
		for en, err := range errs {
			tk := task(proto.KindHTTP, `{}`)
			r := finish(c.ctx, tk, base(tk), nil, err)
			// A *Failure carries its own status and code unless the context ended.
			own := en == "failure" && c.ctx.Err() == nil
			if !own && (r.Status != c.status || r.Code != c.code) {
				t.Errorf("%s/%s: %s/%s", c.name, en, r.Status, r.Code)
			}
			if strings.Contains(r.Message, "192.168") || strings.Contains(r.Message, "printer.lan") {
				t.Errorf("%s/%s: message %q shows the refused target", c.name, en, r.Message)
			}
			if r.Message != blockedMsg {
				t.Errorf("%s/%s: message %q, want the fixed wording", c.name, en, r.Message)
			}
		}
	}
	// An error without a block keeps its own text.
	tk := task(proto.KindHTTP, `{}`)
	if r := finish(ended, tk, base(tk), nil, errors.New("something else")); r.Message != "something else" {
		t.Errorf("message of an ordinary error = %q", r.Message)
	}
}

func TestFamilyChoice(t *testing.T) {
	for _, c := range []struct {
		caps []proto.Capability
		ipv  int
		want netguard.Family
	}{
		{[]proto.Capability{proto.CapIPv4}, 0, 4},
		{[]proto.Capability{proto.CapIPv6}, 0, 6},
		{[]proto.Capability{proto.CapIPv4, proto.CapIPv6}, 0, 0}, // both: Resolve prefers IPv4
		{[]proto.Capability{proto.CapIPv4, proto.CapIPv6}, 6, 6},
		{[]proto.Capability{proto.CapIPv4, proto.CapIPv6}, 4, 4},
		{[]proto.Capability{proto.CapIPv4}, 6, 6}, // the task asked; Check refuses it when the node cannot
	} {
		if got := New(Options{Caps: c.caps, LocalNets: noLocal}).family(c.ipv); got != c.want {
			t.Errorf("caps %v ip_version %d: family %d, want %d", c.caps, c.ipv, got, c.want)
		}
	}
}

// TestGuardsShareTheLocalNetsCache: a new blocklist rebuilds the Guard, not
// the cache of the node's networks (read once, refreshed in the background).
func TestGuardsShareTheLocalNetsCache(t *testing.T) {
	var reads atomic.Int32
	e := New(Options{Caps: allCaps, LocalNets: func() (netguard.LocalNets, error) {
		reads.Add(1)
		return netguard.LocalNets{}, nil
	}})
	tk := task(proto.KindPing, `{"host":"example.com"}`)
	g1, _ := e.guardFor(cfg)
	c2 := cfg
	c2.PolicyVersion = 2 // same list, new policy version: rebuilt too
	if code, msg := e.Check(tk, c2); code != "" {
		t.Fatalf("Check = %s %s", code, msg)
	}
	g2, _ := e.guardFor(c2)
	if g1 == g2 {
		t.Error("a new policy version must rebuild the guard")
	}
	c3 := cfg
	c3.BlockedCIDRs = []string{"1.1.1.1"}
	if code, msg := e.Check(tk, c3); code != "" {
		t.Fatalf("Check = %s %s", code, msg)
	}
	if n := reads.Load(); n != 1 {
		t.Errorf("local networks read %d times, want 1", n)
	}
}
