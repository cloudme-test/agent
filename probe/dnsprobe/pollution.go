package dnsprobe

import (
	"context"
	"errors"
	"net/netip"
	"syscall"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// Pollution runs KindPollution: one query to ProbeIP, an address that runs no
// DNS service. Silence (or ICMP port unreachable) within the wait means no
// pollution; any answer was injected on the path, a truncated one included
// (it is never followed to TCP).
//
// A refused target is never "no answer": a *netguard.BlockedError, from the
// pre-check or from the dialer's re-check, is returned as is and ends the task
// failed/blocked_by_policy. Bad parameters fail, never rejected.
func Pollution(ctx context.Context, env Env, p proto.PollutionParams) (*proto.PollutionResult, error) {
	ip, err := netip.ParseAddr(p.ProbeIP)
	if err != nil {
		return nil, core.Fail(proto.StatusFailed, proto.CodeInvalidParams, err)
	}
	qtype, ok := dns.StringToType[p.Type]
	if !ok {
		return nil, core.Failf(proto.StatusFailed, proto.CodeInvalidParams, "record type %q", p.Type)
	}
	if err := env.Guard.Check(ip); err != nil {
		return nil, err
	}
	wait := env.PollutionWait
	if wait <= 0 {
		wait = DefaultPollutionWait
	}
	c := &dns.Client{Net: "udp", Dialer: netguard.Dialer(env.Guard), Timeout: wait, UDPSize: ednsSize}
	res := &proto.PollutionResult{ProbeIP: p.ProbeIP}
	t0 := time.Now()
	r, rtt, err := exchangeContext(ctx, c, newQuery(dns.Fqdn(p.Name), qtype, true), netip.AddrPortFrom(ip, env.port()).String())
	if err != nil {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		// Only a silent wait or an ICMP port unreachable is "no answer". A
		// block from the dialer's Control is neither, so it falls through.
		if isTimeout(err) || errors.Is(err, syscall.ECONNREFUSED) {
			res.TimeMs = core.Ms(time.Since(t0))
			return res, nil
		}
		return nil, err
	}
	res.GotAnswer = true
	res.TimeMs = core.Ms(rtt)
	res.Answers = Records(r.Answer)
	return res, nil
}
