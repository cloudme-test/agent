// Package probe runs one agent task. It is the contract between the
// measurement code and the agent runtime: the runtime calls Check before
// acknowledging a task and Run after, and sends exactly one result per task
// (agent/proto frame rules). Only Check refuses a task; a task Check accepted
// never ends with StatusRejected.
package probe

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/caps"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/dnsprobe"
	"go.cloud.me/test-agent/probe/encdnsprobe"
	"go.cloud.me/test-agent/probe/httpprobe"
	"go.cloud.me/test-agent/probe/pingprobe"
	"go.cloud.me/test-agent/probe/tlsprobe"
	"go.cloud.me/test-agent/probe/traceprobe"
	"go.cloud.me/test-agent/proto"
)

// MaxDataBytes bounds Result.Data so a result frame stays far below
// proto.MaxFrameBytes. A larger result is replaced by failed/internal
// without data (a stream keeps an empty StreamResult).
const MaxDataBytes = 512 << 10

// Emit sends one progress payload of a running task: a proto.TraceHop
// (trace), a proto.MTRRound (mtr) or a proto.Sample (ping_stream,
// tcping_stream). step starts at 1 and grows by one per call. The runtime
// wraps it in a proto.Progress frame echoing TaskID, TestID, Kind and Ref.
// Progress is live-only (best effort); Emit is called on the task's
// goroutine and must not block for long.
type Emit func(step int, data any)

// Runner is what the agent runtime depends on.
type Runner interface {
	// Check decides, before the task is acknowledged, whether it can run on
	// this node. A non-empty code means: send ack{accepted:false, code} and
	// then the result Rejected(task, code, msg). Check is the only place a
	// task is refused.
	Check(task proto.Task, cfg proto.NodeConfig) (code proto.ErrorCode, msg string)
	// Run executes an accepted task and returns its single result, with
	// TaskID, TestID, Kind and Ref copied from the task. ctx carries the task
	// deadline as computed by the runtime (which turns Task.DeadlineUnixMs
	// into a local deadline using the server-time offset of the session; Run
	// never compares DeadlineUnixMs with the node clock). Cancelling ctx
	// means the center cancelled the task. Run adds the kind's own timeout
	// (proto.TaskTimeout). Load1 is left 0 for the runtime to fill.
	//
	// Run never returns StatusRejected: a target found blocked after
	// acceptance ends failed/blocked_by_policy. Stream kinds always carry a
	// StreamResult (Samples = [] when none); other kinds without data have
	// Data == nil.
	Run(ctx context.Context, task proto.Task, cfg proto.NodeConfig, emit Emit) proto.Result
}

// Options configures an Executor. The zero value is the production setup
// except Caps, which the runtime must pass (it reports the same list in
// hello).
type Options struct {
	// Caps are the host capabilities, the list caps.Detect returned: the
	// runtime must pass it. nil makes the first Check or Run call caps.Detect
	// itself, once (sync.Once), and every caller waits for it: the dns_tcp
	// check makes up to 4 TCP connects of 3 s each (two root servers per
	// family), so on a dual-stack host with a filtered port 53 the first task
	// can be held for about 12 s.
	Caps []proto.Capability
	// LocalNets overrides netguard.SystemLocalNets.
	LocalNets func() (netguard.LocalNets, error)
	// Resolver overrides SystemLookups, which is net.DefaultResolver (on macOS
	// with a second look at "no such host"). With the default resolver
	// (StrictErrors off) a failed AAAA lookup is dropped when the A lookup
	// answers, so the rule that a name with any blocked answer is refused
	// as a whole (see netguard.Resolve) is best effort in that case: the
	// answers it never saw cannot be checked. What the probe connects to is
	// always checked. Probes use it through netguard.PublicNames: local names
	// are refused unasked and every other name is looked up rooted.
	Resolver netguard.Resolver
	// RootCAs overrides the system roots for HTTPS verification.
	RootCAs *x509.CertPool
	// SystemDNS overrides dnsprobe.SystemResolver.
	SystemDNS func() (netip.AddrPort, error)
	// SystemServers is dnsprobe's Env.SystemServers.
	SystemServers func() (all, ask []netip.AddrPort)
	// Tests only — never set by the runtime:
	WrapGuardForTest func(netguard.Checker) netguard.Checker
	StreamInterval   time.Duration // spacing of TCPing/stream probes (default 1 s)
	RoundInterval    time.Duration // MTR round period (default 1 s)
	DNSPortForTest   uint16        // DNS port of pollution probes and trace servers (default 53)
}

// Executor implements Runner. It is safe for concurrent use.
type Executor struct {
	o     Options
	local *netguard.LocalCache // shared by every Guard, refreshed in the background

	capsOnce sync.Once
	caps     atomic.Pointer[[]proto.Capability]

	mu       sync.Mutex
	guardKey uint64
	guard    *netguard.Guard
	guardErr error
}

var _ Runner = (*Executor)(nil)

// New returns an Executor.
func New(o Options) *Executor {
	if o.Resolver == nil {
		o.Resolver = SystemLookups()
	}
	o.Resolver = netguard.PublicNames(o.Resolver)
	return &Executor{o: o, local: netguard.NewLocalCache(o.LocalNets, 0)}
}

func (e *Executor) hostCaps() []proto.Capability {
	e.capsOnce.Do(func() {
		if e.caps.Load() != nil {
			return // SetCaps
		}
		list := e.o.Caps
		if list == nil {
			list = caps.Detect(context.Background(), caps.Options{})
		}
		e.caps.CompareAndSwap(nil, &list)
	})
	return *e.caps.Load()
}

// SetCaps replaces the host capabilities (Options.Caps): the host's networks have
// changed (caps.Watch). A task that runs goes on.
func (e *Executor) SetCaps(list []proto.Capability) { e.caps.Store(&list) }

// guardFor returns the Guard for cfg's blocklist, rebuilt only when the
// policy version or the list itself changes (NodeConfig replaces the whole
// list on every push; the gateway adds the node's own public IPv4 and IPv6
// /64 to it).
func (e *Executor) guardFor(cfg proto.NodeConfig) (netguard.Checker, error) {
	h := fnv.New64a()
	fmt.Fprintf(h, "%d\n", cfg.PolicyVersion)
	for _, c := range cfg.BlockedCIDRs {
		h.Write([]byte(c))
		h.Write([]byte{'\n'})
	}
	key := h.Sum64()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.guard == nil && e.guardErr == nil || key != e.guardKey {
		e.guard, e.guardErr = netguard.New(netguard.Options{BlockedCIDRs: cfg.BlockedCIDRs, Local: e.local})
		e.guardKey = key
	}
	if e.guardErr != nil {
		return nil, e.guardErr
	}
	var c netguard.Checker = e.guard
	if e.o.WrapGuardForTest != nil {
		c = e.o.WrapGuardForTest(c)
	}
	return c, nil
}

// Rejected is the result that follows ack{accepted:false, code}.
func Rejected(task proto.Task, code proto.ErrorCode, msg string) proto.Result {
	now := time.Now().UnixMilli()
	r := base(task)
	r.Status, r.Code, r.Message = proto.StatusRejected, code, msg
	r.StartedUnixMs, r.FinishedUnixMs = now, now
	return r
}

func base(task proto.Task) proto.Result {
	return proto.Result{TaskID: task.TaskID, TestID: task.TestID, Kind: task.Kind, Ref: task.Ref}
}

// Check implements Runner. The order of the tests: task envelope, kinds the
// node allows (NodeConfig.Allows), ip_version, params, capabilities,
// the node's own networks, the center blocklist, IP literals in the params.
func (e *Executor) Check(task proto.Task, cfg proto.NodeConfig) (code proto.ErrorCode, msg string) {
	defer func() {
		if r := recover(); r != nil {
			code, msg = proto.CodeInternal, panicMessage(task.Kind, r)
		}
	}()
	_, _, code, msg = e.prepare(task, cfg)
	return code, msg
}

// panicMessage is the Result.Message of a panic. That of a confidential kind
// leaves the value out: it may be part of a request.
func panicMessage(k proto.Kind, v any) string {
	if k.Confidential() {
		return "panic"
	}
	return core.SafeMessage(fmt.Errorf("panic: %v", v))
}

func (e *Executor) prepare(task proto.Task, cfg proto.NodeConfig) (proto.Params, netguard.Checker, proto.ErrorCode, string) {
	if err := task.Validate(); err != nil {
		return nil, nil, proto.CodeInvalidParams, core.SafeMessage(err)
	}
	if !cfg.Allows(task.Kind) {
		return nil, nil, proto.CodeUnsupported, "kind " + string(task.Kind) + " is not allowed on this node"
	}
	if task.IPVersion != 0 && task.IPVersion != 4 && task.IPVersion != 6 {
		return nil, nil, proto.CodeInvalidParams, "ip_version must be 0, 4 or 6"
	}
	p, err := proto.ParamsFor(task.Kind, "", task.Params)
	if err != nil {
		return nil, nil, proto.CodeInvalidParams, core.SafeMessage(err)
	}
	if err := proto.CheckResolveIP(p, task.IPVersion); err != nil {
		return nil, nil, proto.CodeInvalidParams, core.SafeMessage(err)
	}
	have := e.hostCaps()
	var missing []string
	for _, c := range proto.RequiredCapabilities(task.Kind, task.IPVersion, p) {
		if !slices.Contains(have, c) {
			missing = append(missing, string(c))
		}
	}
	if len(missing) > 0 {
		return nil, nil, proto.CodeUnsupported, "missing capability " + strings.Join(missing, ",")
	}
	if _, err := e.local.Get(); err != nil {
		// Without the node's own networks the guard cannot tell the
		// hoster's LAN from the Internet: refuse every task.
		return nil, nil, proto.CodeInternal, core.SafeMessage(fmt.Errorf("local networks unavailable: %w", err))
	}
	g, err := e.guardFor(cfg)
	if err != nil {
		return nil, nil, proto.CodeInternal, core.SafeMessage(err)
	}
	for _, lit := range literalTargets(p) {
		if err := g.Check(lit); err != nil {
			return nil, nil, proto.CodeBlockedByPolicy, blockedMessage
		}
	}
	return p, g, "", ""
}

// blockedMessage is the Result.Message of every refused target, one fixed
// text. A BlockedError's own text names the address that was refused, which
// for a name or a redirect is what the node's resolver answered, so it would
// show the hoster's LAN to whoever created the test. Its reason is left out
// too: local_subnet, default_gateway or blocklist against private would tell
// which public addresses are the node's own subnet, gateway or address, and
// which names point into its LAN (the center gives one reason for every
// refused address for the same cause).
const blockedMessage = "target blocked by policy"

// literalTargets returns the IP literals a task names directly, so a
// blocked literal is refused before the task is even acknowledged.
func literalTargets(p proto.Params) []netip.Addr {
	var hosts []string
	switch v := p.(type) {
	case *proto.PingParams:
		hosts = append(hosts, v.Host)
	case *proto.PingStreamParams:
		hosts = append(hosts, v.Host)
	case *proto.TCPingParams:
		hosts = append(hosts, v.Host)
	case *proto.TCPingStreamParams:
		hosts = append(hosts, v.Host)
	case *proto.TraceParams:
		hosts = append(hosts, v.Host)
	case *proto.MTRParams:
		hosts = append(hosts, v.Host)
	case *proto.HTTPParams:
		if u, err := url.Parse(v.URL); err == nil {
			hosts = append(hosts, u.Hostname())
		}
		hosts = append(hosts, v.ResolveIP)
	case *proto.DNSParams:
		if ap, err := netip.ParseAddrPort(v.Resolver); err == nil {
			hosts = append(hosts, ap.Addr().String())
		} else {
			hosts = append(hosts, v.Resolver)
		}
	case *proto.PollutionParams:
		hosts = append(hosts, v.ProbeIP)
	case *proto.DoHParams:
		if u, err := url.Parse(v.URL); err == nil {
			hosts = append(hosts, u.Hostname())
		}
		hosts = append(hosts, v.ResolveIP)
	case *proto.DoTParams:
		hosts = append(hosts, v.Host)
	case *proto.TLSParams:
		hosts = append(hosts, v.Host)
	case *proto.APIParams:
		if u, err := url.Parse(v.URL); err == nil {
			hosts = append(hosts, u.Hostname())
		}
		hosts = append(hosts, v.ResolveIP)
	}
	var out []netip.Addr
	for _, h := range hosts {
		h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]") // as netguard.Resolve does
		if a, err := netip.ParseAddr(h); err == nil {
			out = append(out, a)
		}
	}
	return out
}

// family is the address family of a probe: the task's ip_version if it set
// one; otherwise the only family the node has, and 0 (any, IPv4 first in
// netguard.Resolve) when it has both.
func (e *Executor) family(ipVersion int) netguard.Family {
	switch ipVersion {
	case 4, 6:
		return netguard.Family(ipVersion)
	}
	have := e.hostCaps()
	v4, v6 := slices.Contains(have, proto.CapIPv4), slices.Contains(have, proto.CapIPv6)
	switch {
	case v6 && !v4:
		return 6
	case v4 && !v6:
		return 4
	}
	return 0
}

// streamData is the data of a stream task that ends without a probe result:
// stream results always carry a StreamResult, Samples = [] when none were
// taken. Other kinds get nil (no data).
func streamData(k proto.Kind) json.RawMessage {
	if k != proto.KindPingStream && k != proto.KindTCPingStream {
		return nil
	}
	b, _ := json.Marshal(proto.StreamResult{Stats: core.Stats(nil, false), Samples: []proto.Sample{}})
	return b
}

// Run implements Runner.
func (e *Executor) Run(ctx context.Context, task proto.Task, cfg proto.NodeConfig, emit Emit) (res proto.Result) {
	res = base(task)
	res.StartedUnixMs = time.Now().UnixMilli()
	defer func() {
		if r := recover(); r != nil {
			res.Status, res.Code, res.Reason = proto.StatusFailed, proto.CodeInternal, ""
			res.Message = panicMessage(task.Kind, r)
			res.Data = streamData(task.Kind)
		}
		res.FinishedUnixMs = time.Now().UnixMilli()
	}()
	p, guard, code, msg := e.prepare(task, cfg)
	if code != "" {
		// Check refuses before ack. This task was accepted (the config
		// changed in between, or the runtime skipped Check), so it fails with
		// the same code: an accepted task never ends rejected.
		res.Status, res.Code, res.Message = proto.StatusFailed, code, msg
		res.Data = streamData(task.Kind)
		return res
	}
	ctx, cancel := context.WithTimeout(ctx, proto.TaskTimeout(p))
	defer cancel()
	step := 0
	progress := func(data any) {
		step++
		if emit != nil {
			emit(step, data)
		}
	}
	data, err := e.dispatch(ctx, task, cfg, p, guard, progress)
	return finish(ctx, task, res, data, err)
}

// finish turns what the probe returned (data, possibly partial, and err) into
// the result's status, code, reason (core.Explain), message and data. ctx is the probe's context
// (the caller's, with the task timeout): when it ended, cancelled or timeout
// wins, even over a probe that returned without an error.
func finish(ctx context.Context, task proto.Task, res proto.Result, data json.RawMessage, err error) proto.Result {
	if len(data) > MaxDataBytes {
		res.Status, res.Code = proto.StatusFailed, proto.CodeInternal
		res.Message = fmt.Sprintf("result of %d bytes exceeds %d", len(data), MaxDataBytes)
		res.Data = streamData(task.Kind)
		return res
	}
	res.Data = data
	if len(res.Data) == 0 {
		res.Data = streamData(task.Kind) // nil for every other kind
	}
	if err == nil && ctx.Err() == nil {
		res.Status = proto.StatusOK
		return res
	}
	if err == nil {
		err = ctx.Err()
	}
	res.Status, res.Code, res.Reason = core.Explain(ctx, err, fallbackCode(task.Kind))
	if res.Status == proto.StatusRejected {
		res.Status = proto.StatusFailed // defensive: only Check refuses
	}
	// A block anywhere in the chain gets the address-free message, also when the
	// final status is cancelled or timeout because the context ended at the
	// same moment.
	if res.Code == proto.CodeBlockedByPolicy || netguard.IsBlocked(err) {
		res.Message = blockedMessage
	} else if task.Kind.Confidential() {
		res.Message = apiMessage(err, res.Code, res.Reason)
	} else {
		res.Message = core.SafeMessage(err)
	}
	if task.Kind == proto.KindPollution {
		// The probe's {got_answer:false} next to a context error is not "no
		// pollution": the data stays only on ok.
		res.Data = nil
	}
	return res
}

func fallbackCode(k proto.Kind) proto.ErrorCode {
	switch k {
	case proto.KindHTTP, proto.KindDoH, proto.KindAPI:
		return proto.CodeHTTPFailed
	case proto.KindDNS, proto.KindPollution, proto.KindDoT, proto.KindDoQ:
		return proto.CodeDNSFailed
	case proto.KindTLS:
		return proto.CodeTLSFailed
	}
	return proto.CodeInternal
}

// encode marshals a probe result; a nil pointer gives no data (nil). A probe
// may return a partial result together with an error (blocked mid-run,
// timeout, cancel): the data is kept.
func encode[T any](v *T, err error) (json.RawMessage, error) {
	if v == nil {
		return nil, err
	}
	b, merr := json.Marshal(v)
	if merr != nil {
		return nil, core.Fail(proto.StatusFailed, proto.CodeInternal, merr)
	}
	return b, err
}

func (e *Executor) encEnv(guard netguard.Checker, fam netguard.Family, cfg proto.NodeConfig) encdnsprobe.Env {
	return encdnsprobe.Env{Guard: guard, Resolver: e.o.Resolver, Family: fam, UserAgent: cfg.UserAgent, RootCAs: e.o.RootCAs}
}

func (e *Executor) dispatch(ctx context.Context, task proto.Task, cfg proto.NodeConfig, p proto.Params,
	guard netguard.Checker, progress func(any)) (json.RawMessage, error) {
	fam := e.family(task.IPVersion)
	pe := pingprobe.Env{Guard: guard, Resolver: e.o.Resolver, Family: fam, Interval: e.o.StreamInterval}
	te := traceprobe.Env{Guard: guard, Resolver: e.o.Resolver, Family: fam, RoundInterval: e.o.RoundInterval}
	de := dnsprobe.Env{Guard: guard, Family: fam, SystemDNS: e.o.SystemDNS, SystemServers: e.o.SystemServers, Port: e.o.DNSPortForTest}
	sample := func(s proto.Sample) { progress(s) }
	he := httpprobe.Env{Guard: guard, Resolver: e.o.Resolver, Family: fam, UserAgent: cfg.UserAgent, RootCAs: e.o.RootCAs}
	switch v := p.(type) {
	case *proto.HTTPParams:
		return encode(httpprobe.Run(ctx, he, *v))
	case *proto.APIParams:
		return encode(runAPI(ctx, he, task.TestID, *v))
	case *proto.PingParams:
		return encode(pingprobe.Ping(ctx, pe, *v))
	case *proto.TCPingParams:
		return encode(pingprobe.TCPing(ctx, pe, *v))
	case *proto.PingStreamParams:
		return encode(pingprobe.PingStream(ctx, pe, *v, sample))
	case *proto.TCPingStreamParams:
		return encode(pingprobe.TCPingStream(ctx, pe, *v, sample))
	case *proto.DNSParams:
		return encode(dnsprobe.Query(ctx, de, *v))
	case *proto.PollutionParams:
		return encode(dnsprobe.Pollution(ctx, de, *v))
	case *proto.TraceParams:
		return encode(traceprobe.Trace(ctx, te, *v, func(h proto.TraceHop) { progress(h) }))
	case *proto.MTRParams:
		return encode(traceprobe.MTR(ctx, te, *v, func(r proto.MTRRound) { progress(r) }))
	case *proto.DoHParams:
		return encode(encdnsprobe.DoH(ctx, e.encEnv(guard, fam, cfg), *v))
	case *proto.DoTParams:
		if task.Kind == proto.KindDoQ { // DoQ takes DoT's parameters
			return encode(encdnsprobe.DoQ(ctx, e.encEnv(guard, fam, cfg), *v))
		}
		return encode(encdnsprobe.DoT(ctx, e.encEnv(guard, fam, cfg), *v))
	case *proto.TLSParams:
		return encode(tlsprobe.Run(ctx, tlsprobe.Env{Guard: guard, Resolver: e.o.Resolver, Family: fam, RootCAs: e.o.RootCAs}, *v))
	}
	return nil, core.Failf(proto.StatusFailed, proto.CodeUnsupported, "kind %s", task.Kind)
}
