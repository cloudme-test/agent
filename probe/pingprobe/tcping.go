package pingprobe

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"syscall"
	"time"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/rxstamp"
	"go.cloud.me/test-agent/proto"
)

type tcpEcho struct {
	dialer  *net.Dialer
	addr    string
	refused atomic.Int32
	// unreachable and timedOut count the other ways a connect can fail
	// (host or network unreachable; no answer in time), for the reason of a
	// run in which nothing connected.
	unreachable atomic.Int32
	timedOut    atomic.Int32
	// blocked is the first error for which netguard.IsBlocked is true. The
	// dialer re-checks the guard on every connect, and the guard's state can
	// change mid-task (local networks refresh in the background and fail
	// closed), so a block is a verdict for the task, never a lost sample. The
	// error is kept as returned, so core.Classify maps it to
	// failed/blocked_by_policy and SafeMessage can still scrub its address.
	blocked atomic.Pointer[error]
	// onBlock stops the run at the first block. Set by runCtx before any probe
	// starts.
	onBlock func()
	// kernelRTT is, for probe number seq at seq-1, the kernel's round trip of
	// its connect in µs, -1 for none (the result's tcp_rtt_us). nil when the
	// run does not record it (the stream).
	kernelRTT []atomic.Int64
}

// recordKernelRTT sets up kernelRTT for probes 1..count, none measured yet.
func (e *tcpEcho) recordKernelRTT(count int) {
	e.kernelRTT = make([]atomic.Int64, count)
	for i := range e.kernelRTT {
		e.kernelRTT[i].Store(-1)
	}
}

// kernelRTTs returns kernelRTT of the first n probes (the ones a run sent: a
// run cancelled early has fewer than it set up for) as a list, nil when none
// of them has a sample.
func (e *tcpEcho) kernelRTTs(n int) []int64 {
	out := make([]int64, min(n, len(e.kernelRTT)))
	sampled := false
	for i := range out {
		out[i] = e.kernelRTT[i].Load()
		sampled = sampled || out[i] >= 0
	}
	if !sampled {
		return nil
	}
	return out
}

func (e *tcpEcho) echo(ctx context.Context, seq int, timeout time.Duration) float64 {
	dctx, cancel := context.WithTimeout(ctx, clampToDeadline(ctx, timeout))
	defer cancel()
	t0 := time.Now()
	c, err := e.dialer.DialContext(dctx, "tcp", e.addr)
	if err != nil {
		switch {
		case netguard.IsBlocked(err):
			if e.blocked.CompareAndSwap(nil, &err) && e.onBlock != nil {
				e.onBlock()
			}
		case errors.Is(err, syscall.ECONNREFUSED):
			e.refused.Add(1)
		case errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH):
			e.unreachable.Add(1)
		case isTimeout(err):
			e.timedOut.Add(1)
		}
		return core.Lost
	}
	took := time.Since(t0)
	if seq >= 1 && seq <= len(e.kernelRTT) {
		// The kernel's own round trip of this connect, next to the agent's
		// time. Read before anything else happens on the socket.
		if us, ok := rxstamp.ConnectRTT(c, took); ok {
			e.kernelRTT[seq-1].Store(us)
		}
	}
	c.Close()
	return core.Ms(took)
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())
}

// noConnect is the failure of a run in which no connect succeeded out of
// count: connect_refused when the target refused every one, else timeout,
// with the reason when every attempt failed the same way (refusals aside).
func (e *tcpEcho) noConnect(count int) error {
	refused, unreachable, timedOut := int(e.refused.Load()), int(e.unreachable.Load()), int(e.timedOut.Load())
	if refused == count {
		return core.Failf(proto.StatusFailed, proto.CodeConnectRefused, "connection refused by %s", e.addr).
			Because(proto.ReasonConnectRefused)
	}
	f := core.Failf(proto.StatusFailed, proto.CodeTimeout, "no TCP handshake with %s", e.addr)
	switch {
	case unreachable > 0 && refused+unreachable == count:
		return f.Because(proto.ReasonHostUnreachable)
	case timedOut > 0 && refused+unreachable+timedOut == count:
		return f.Because(proto.ReasonConnectTimeout)
	}
	return f.WithoutReason()
}

// blockedErr returns the first block a dial ran into, or nil.
func (e *tcpEcho) blockedErr() error {
	if p := e.blocked.Load(); p != nil {
		return *p
	}
	return nil
}

// runCtx derives the context the probes run under: it ends with ctx, or as
// soon as a dial is blocked. Callers must look at blockedErr before ctx.Err()
// of the parent, and never at the derived context, whose cancellation by a
// block is not a cancellation of the task.
func (e *tcpEcho) runCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	rctx, cancel := context.WithCancel(ctx)
	e.onBlock = cancel
	return rctx, cancel
}

// clampToDeadline shortens timeout so a probe started now ends 200 ms before
// ctx's deadline: a slow last attempt then counts as lost instead of turning
// the whole task into a timeout.
func clampToDeadline(ctx context.Context, timeout time.Duration) time.Duration {
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl) - 200*time.Millisecond; rem < timeout {
			return max(rem, time.Millisecond)
		}
	}
	return timeout
}

func newTCPEcho(ctx context.Context, env Env, host string, port int) (*tcpEcho, netip.Addr, error) {
	if port < 1 || port > 65535 { // uint16 would wrap it; ParamsFor already refuses it
		return nil, netip.Addr{}, core.Failf(proto.StatusFailed, proto.CodeInvalidParams, "port %d is outside 1-65535", port)
	}
	dst, err := netguard.Resolve(ctx, env.Guard, env.Resolver, host, env.Family)
	if err != nil {
		return nil, netip.Addr{}, err
	}
	return &tcpEcho{dialer: netguard.Dialer(env.Guard), addr: netip.AddrPortFrom(dst, uint16(port)).String()}, dst, nil
}

// TCPing runs KindTCPing: Count TCP connects one interval (1 s) apart. A
// refused connect counts as lost; when nothing connected the result is
// failed/connect_refused if every attempt was refused, failed/timeout otherwise
// (reason host_unreachable or connect_timeout when the attempts say so).
// A connect the guard blocks ends the run at once: the result keeps what was
// measured so far and the error is the guard's (failed/blocked_by_policy).
//
// The RTTs are the agent's own times for the connects (rx_clock user: a
// connect has no receive stamp); next to them, TCPRTTMicros has the kernel's
// round trip of each connect where it has one.
func TCPing(ctx context.Context, env Env, p proto.TCPingParams) (*proto.TCPingResult, error) {
	e, dst, err := newTCPEcho(ctx, env, p.Host, p.Port)
	if err != nil {
		return nil, err
	}
	e.recordKernelRTT(p.Count)
	rctx, cancel := e.runCtx(ctx)
	defer cancel()
	rtts := runCount(rctx, e, p.Count, env.interval(), time.Duration(p.TimeoutMs)*time.Millisecond)
	res := &proto.TCPingResult{ResolvedIP: dst.String(), Stats: core.Stats(rtts, true), TCPRTTMicros: e.kernelRTTs(len(rtts))}
	if res.Stats.Received > 0 {
		res.RxClock = proto.RxClockUser
	}
	if err := e.blockedErr(); err != nil {
		return res, err
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	if res.Stats.Received == 0 {
		return res, e.noConnect(p.Count)
	}
	return res, nil
}

// TCPingStream runs KindTCPingStream: one connect per second for DurationSec
// seconds. It stops at the first connect the guard blocks and returns the
// samples taken so far together with the guard's error.
func TCPingStream(ctx context.Context, env Env, p proto.TCPingStreamParams, emit func(proto.Sample)) (*proto.StreamResult, error) {
	e, dst, err := newTCPEcho(ctx, env, p.Host, p.Port)
	if err != nil {
		return streamResult("", nil), err
	}
	rctx, cancel := e.runCtx(ctx)
	defer cancel()
	samples := runStream(rctx, e, p.DurationSec, env.interval(), time.Duration(p.TimeoutMs)*time.Millisecond, emit)
	res := streamResult(dst.String(), samples)
	if err := e.blockedErr(); err != nil {
		return res, err
	}
	return res, ctx.Err()
}
