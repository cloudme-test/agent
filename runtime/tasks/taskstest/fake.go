// Package taskstest provides a fake Runner and schema-valid sample results for
// tests of the agent runtime. Tests only: it is never linked into the agent.
package taskstest

import (
	"context"
	"encoding/json"
	"sync"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/tasks"
)

// Fake records the tasks it checks and runs. Check refuses an invalid
// envelope (invalid_params), a kind that cfg does not allow (unsupported) and
// the kinds in Refuse; CheckFn, when set, is consulted last (it may refuse
// with its own code, or panic to test the runtime); Fn, when set, decides the
// result of Run.
//
// Set the exported fields before the first Handle; they are read under the
// Fake's lock but not written under it.
type Fake struct {
	mu      sync.Mutex
	Refuse  map[proto.Kind]proto.ErrorCode
	CheckFn func(t proto.Task, cfg proto.NodeConfig) (proto.ErrorCode, string)
	Fn      func(ctx context.Context, t proto.Task, emit tasks.Emit) proto.Result
	checked []proto.Task
	ran     []proto.Task
}

func (f *Fake) Check(t proto.Task, cfg proto.NodeConfig) (proto.ErrorCode, string) {
	f.mu.Lock()
	f.checked = append(f.checked, t)
	code := f.Refuse[t.Kind]
	checkFn := f.CheckFn
	f.mu.Unlock()
	if err := t.Validate(); err != nil {
		return proto.CodeInvalidParams, err.Error()
	}
	if !cfg.Allows(t.Kind) {
		return proto.CodeUnsupported, "kind not allowed"
	}
	if code != "" {
		return code, "refused by the fake runner"
	}
	if checkFn != nil {
		return checkFn(t, cfg)
	}
	return "", ""
}

func (f *Fake) Run(ctx context.Context, t proto.Task, cfg proto.NodeConfig, emit tasks.Emit) proto.Result {
	f.mu.Lock()
	f.ran = append(f.ran, t)
	fn := f.Fn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, t, emit)
	}
	return OK(t, emit)
}

// Checked returns the tasks passed to Check so far.
func (f *Fake) Checked() []proto.Task {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]proto.Task(nil), f.checked...)
}

// Ran returns the tasks run so far.
func (f *Fake) Ran() []proto.Task {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]proto.Task(nil), f.ran...)
}

// OK emits the sample progress of the task's kind (if it has progress) and
// returns an ok result carrying SampleResult.
func OK(t proto.Task, emit tasks.Emit) proto.Result {
	if p := SampleProgress(t.Kind); p != nil && emit != nil {
		emit(1, p)
	}
	data, _ := json.Marshal(SampleResult(t.Kind))
	return proto.Result{TaskID: t.TaskID, TestID: t.TestID, Kind: t.Kind, Ref: t.Ref,
		Status: proto.StatusOK, Data: data}
}

// Blocking returns a Run function that waits for release (then succeeds) or
// for ctx (then returns a result without status, so the manager decides).
func Blocking(release <-chan struct{}) func(context.Context, proto.Task, tasks.Emit) proto.Result {
	return func(ctx context.Context, t proto.Task, emit tasks.Emit) proto.Result {
		select {
		case <-release:
			return OK(t, emit)
		case <-ctx.Done():
			return proto.Result{}
		}
	}
}

const ip = "93.184.215.14"

var stats = proto.RTTStats{Sent: 2, Received: 2, MinMs: 1, AvgMs: 1.5, MaxMs: 2, JitterMs: 0.5}

var hop = proto.MTRHop{TTL: 1, IP: "192.0.2.1", Sent: 1, LastMs: 1, AvgMs: 1, BestMs: 1, WorstMs: 1, JitterMs: 0}

// SampleResult returns a schema-valid result struct for kind.
func SampleResult(k proto.Kind) any {
	switch k {
	case proto.KindHTTP:
		return &proto.HTTPResult{URL: "https://example.com/", Status: 200, Proto: "HTTP/1.1", RemoteIP: ip,
			Timing:    proto.HTTPTiming{DNSMs: 1, ConnectMs: 2, TLSMs: 3, TTFBMs: 4, DownloadMs: 1, TotalMs: 11},
			BodyBytes: 1256, SpeedBps: 1e6, Title: "Example"}
	case proto.KindPing:
		s := stats
		s.RTTs = []float64{1, 2}
		return &proto.PingResult{ResolvedIP: ip, Stats: s}
	case proto.KindTCPing:
		return &proto.TCPingResult{ResolvedIP: ip, Stats: stats}
	case proto.KindPingStream, proto.KindTCPingStream:
		return &proto.StreamResult{ResolvedIP: ip, Stats: stats,
			Samples: []proto.Sample{{Seq: 1, OffsetMs: 0, RTTMs: 1}, {Seq: 2, OffsetMs: 1000, RTTMs: 2}}}
	case proto.KindDNS:
		return &proto.DNSResult{Resolver: "1.1.1.1:53", Transport: "udp", Rcode: "NOERROR", TimeMs: 12,
			Answers: []proto.DNSRecord{{Name: "example.com.", Type: "A", TTL: 300, Data: ip}}}
	case proto.KindTrace:
		return &proto.TraceResult{ResolvedIP: ip, Protocol: "icmp", Reached: true,
			Hops: []proto.TraceHop{{TTL: 1, IP: "192.0.2.1", RTTs: []float64{1.1, 1.2}}}}
	case proto.KindMTR:
		return &proto.MTRResult{ResolvedIP: ip, Protocol: "icmp", Rounds: 1, Hops: []proto.MTRHop{hop}}
	case proto.KindPollution:
		return &proto.PollutionResult{ProbeIP: "203.0.113.9", TimeMs: 2000}
	case proto.KindDoH, proto.KindDoT, proto.KindDoQ:
		r := &proto.EncDNSResult{Server: proto.EncDNSServer{Host: "dns.example.com", IP: ip, Port: 853, SNI: "dns.example.com"},
			Timing:  proto.EncDNSTiming{DNSMs: 1, ConnectMs: 2, TLSMs: 3, FirstQueryMs: 4, ColdMs: 9, TotalMs: 15},
			Queries: []proto.EncDNSQuery{{Ms: 9, Rcode: "NOERROR"}, {Ms: 4, Reused: true, Rcode: "NOERROR"}},
			TLS: &proto.EncDNSTLS{TLSInfo: proto.TLSInfo{Version: "TLS 1.3", Cipher: "TLS_AES_128_GCM_SHA256", ALPN: "dot",
				Certs: []proto.CertInfo{}, LeafSPKI: "47DEQpj8HBSa-_TImW-5JCeuQeRkm5NMpJWZG3hSuFU"}, Verified: true},
			DNS: &proto.EncDNSAnswer{Rcode: "NOERROR", Flags: []string{"rd", "ra"}, Bytes: 56,
				Answers: []proto.DNSRecord{{Name: "example.com.", Type: "A", TTL: 300, Data: ip}}}}
		if k == proto.KindDoH {
			r.Server.Port, r.TLS.ALPN = 443, "h2"
			r.HTTP = &proto.EncDNSHTTP{Status: 200, Proto: "HTTP/2.0", ContentType: "application/dns-message", BodyBytes: 56}
		}
		return r
	case proto.KindAPI:
		return &proto.APIResult{HTTP: *SampleResult(proto.KindHTTP).(*proto.HTTPResult), Sent: true,
			Checks: []proto.APICheckResult{{OK: true, Actual: "200"}}}
	case proto.KindTLS:
		v := true
		return &proto.TLSCheckResult{Server: proto.TLSCheckServer{Host: "example.com", IP: ip, Port: 443, SNI: "example.com"},
			Timing: proto.TLSCheckTiming{DNSMs: 1, ConnectMs: 2, TLSMs: 3, TotalMs: 20},
			TLS: &proto.TLSInfo{Version: "TLS 1.3", Cipher: "TLS_AES_128_GCM_SHA256", ALPN: "h2", Certs: []proto.CertInfo{},
				Verified: &v, LeafSPKI: "47DEQpj8HBSa-_TImW-5JCeuQeRkm5NMpJWZG3hSuFU"},
			Group: "X25519MLKEM768",
			Versions: []proto.TLSVersionCheck{{Version: "TLS 1.3", Support: proto.TLSSupportYes, Cipher: "TLS_AES_128_GCM_SHA256"},
				{Version: "TLS 1.2", Support: proto.TLSSupportYes, Cipher: "TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256"},
				{Version: "TLS 1.1", Support: proto.TLSSupportNo, Reason: proto.ReasonTLSHandshakeFailed},
				{Version: "TLS 1.0", Support: proto.TLSSupportNo, Reason: proto.ReasonTLSHandshakeFailed}}}
	}
	return nil
}

// SampleProgress returns a schema-valid progress payload, nil if kind has none.
func SampleProgress(k proto.Kind) any {
	switch k {
	case proto.KindTrace:
		return proto.TraceHop{TTL: 1, IP: "192.0.2.1", RTTs: []float64{1.1}}
	case proto.KindMTR:
		return proto.MTRRound{Round: 1, Hops: []proto.MTRHop{hop}}
	case proto.KindPingStream, proto.KindTCPingStream:
		return proto.Sample{Seq: 1, RTTMs: 1}
	}
	return nil
}
