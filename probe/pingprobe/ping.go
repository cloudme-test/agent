package pingprobe

import (
	"context"
	"errors"
	"net/netip"
	"sync/atomic"
	"syscall"
	"time"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/icmpx"
	"go.cloud.me/test-agent/probe/rxstamp"
	"go.cloud.me/test-agent/proto"
)

type icmpEcho struct {
	d       *icmpx.Demux // bound to the checked destination
	dst     netip.Addr
	payload []byte
	// unreachable counts probes answered by "destination unreachable" (or
	// refused by the local stack for want of a route), for the reason of a
	// run without any echo reply (noReply).
	unreachable atomic.Int32
	// clock counts the replies whose RTT ends at the kernel's receive stamp
	// (the result's rx_clock).
	clock   rxstamp.Clock
	release func() // of rxstamp.Hold
}

// close closes the socket and lets the kernel's stamping go (rxstamp.Hold).
func (e *icmpEcho) close() {
	defer e.release() // also when Close raises a panic of the reader again
	e.d.Close()
}

// rttOf is the RTT of an echo reply p to a request sent at sent, in ms
// (icmpx.Packet.RTT).
func rttOf(p icmpx.Packet, sent time.Time) (rtt float64, kernel bool) {
	d, kernel := p.RTT(sent)
	return core.Ms(d), kernel
}

func (e *icmpEcho) echo(ctx context.Context, seq int, timeout time.Duration) float64 {
	k := e.d.EchoKey(seq)
	ch := e.d.Register(k)
	defer e.d.Unregister(k)
	sent, err := e.d.SendEcho(seq, 0, e.payload)
	if err != nil {
		if errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) {
			e.unreachable.Add(1)
		}
		return core.Lost
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case p := <-ch:
		if p.Kind != icmpx.KindEchoReply {
			if p.Kind == icmpx.KindUnreachable {
				e.unreachable.Add(1)
			}
			return core.Lost // e.g. a router reported the host unreachable
		}
		rtt, kernel := rttOf(p, sent)
		e.clock.Add(kernel)
		return rtt
	case <-t.C:
		return core.Lost
	case <-ctx.Done():
		return core.Lost
	}
}

// openICMP resolves host, checks it, and opens an ICMP socket for its family
// (ping socket first, raw socket otherwise).
func openICMP(ctx context.Context, env Env, host string, size int) (*icmpEcho, error) {
	dst, err := netguard.Resolve(ctx, env.Guard, env.Resolver, host, env.Family)
	if err != nil {
		return nil, err
	}
	fam := 4
	if dst.Is6() {
		fam = 6
	}
	release := rxstamp.Hold() // stamping on before the socket's first packet, and between tasks
	c, err := icmpx.Listen(fam, true)
	if err != nil {
		release()
		return nil, core.Fail(proto.StatusFailed, proto.CodeUnsupported, err)
	}
	// RTTs end at the kernel's receive stamp where the kernel gives one: a busy
	// node then does not add its scheduling delay (package rxstamp).
	c.EnableRxStamps()
	payload := make([]byte, size)
	for i := range payload {
		payload[i] = byte('a' + i%26)
	}
	return &icmpEcho{d: icmpx.NewDemux(c, dst), dst: dst, payload: payload, release: release}, nil
}

// Ping runs KindPing. It returns partial data with a non-nil error when the
// probe stopped early, and a *core.Failure (failed/timeout) when no reply
// came back at all.
func Ping(ctx context.Context, env Env, p proto.PingParams) (*proto.PingResult, error) {
	e, err := openICMP(ctx, env, p.Host, p.SizeBytes)
	if err != nil {
		return nil, err
	}
	defer e.close()
	interval := time.Duration(p.IntervalMs) * time.Millisecond
	rtts := runCount(ctx, e, p.Count, interval, PingReplyTimeout)
	res := &proto.PingResult{ResolvedIP: e.dst.String(), Stats: core.Stats(rtts, true), RxClock: e.clock.Name()}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	if res.Stats.Received == 0 {
		return res, e.noReply(p.Count)
	}
	return res, nil
}

// noReply is the failure of a run in which no echo reply came back out of
// count probes: failed/timeout, with the reason host_unreachable only when
// every probe was answered (or refused locally) as unreachable, the rule
// TCPing follows. Some unreachable answers among probes that got no answer
// at all say nothing certain: no reason then.
func (e *icmpEcho) noReply(count int) error {
	f := core.Failf(proto.StatusFailed, proto.CodeTimeout, "no echo reply from %s", e.dst)
	if count > 0 && int(e.unreachable.Load()) == count {
		return f.Because(proto.ReasonHostUnreachable)
	}
	return f.WithoutReason()
}

// PingStream runs KindPingStream: one echo per second for DurationSec
// seconds, each sample emitted as soon as it is known.
func PingStream(ctx context.Context, env Env, p proto.PingStreamParams, emit func(proto.Sample)) (*proto.StreamResult, error) {
	e, err := openICMP(ctx, env, p.Host, p.SizeBytes)
	if err != nil {
		return streamResult("", nil), err
	}
	defer e.close()
	samples := runStream(ctx, e, p.DurationSec, env.interval(), time.Second, emit)
	res := streamResult(e.dst.String(), samples)
	res.RxClock = e.clock.Name()
	return res, ctx.Err()
}
