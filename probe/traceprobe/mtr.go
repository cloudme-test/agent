package traceprobe

import (
	"context"
	"math"
	"net/netip"
	"sync"
	"time"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/rxstamp"
	"go.cloud.me/test-agent/proto"
)

// hopStat accumulates MTR statistics for one TTL.
type hopStat struct {
	ip               string
	sent, lost       int
	last, sum, sumSq float64
	best, worst      float64
	prev             float64 // last answered RTT, for jitter
	jsum             float64 // sum of |RTT - previous answered RTT|
	jn               int
	// kernel and user count the answers whose RTT ends at the kernel's receive
	// stamp and at the agent's own time (the result's rx_clock).
	kernel, user int
}

func (s *hopStat) add(r reply) {
	s.sent++
	s.last = r.rtt
	if r.from.IsValid() {
		s.ip = r.from.String()
	}
	if r.rtt < 0 {
		s.lost++
		return
	}
	if r.kernel {
		s.kernel++
	} else {
		s.user++
	}
	n := s.sent - s.lost
	if n == 1 || r.rtt < s.best {
		s.best = r.rtt
	}
	if n == 1 || r.rtt > s.worst {
		s.worst = r.rtt
	}
	if n > 1 {
		s.jsum += math.Abs(r.rtt - s.prev)
		s.jn++
	}
	s.prev = r.rtt
	s.sum += r.rtt
	s.sumSq += r.rtt * r.rtt
}

func round3(x float64) float64 { return math.Round(x*1000) / 1000 }

// snapshot renders the statistics. With no answer at all every time field is
// core.Lost; StDev is the population standard deviation of the answers;
// Jitter is the mean absolute difference between consecutive answers (the
// same definition as core.Stats), 0 with a single answer.
func (s *hopStat) snapshot(ttl int) proto.MTRHop {
	h := proto.MTRHop{TTL: ttl, IP: s.ip, Sent: s.sent, Lost: s.lost, LastMs: s.last,
		AvgMs: core.Lost, BestMs: core.Lost, WorstMs: core.Lost, StDevMs: core.Lost, JitterMs: core.Lost}
	if s.sent > 0 {
		h.LossPct = round3(100 * float64(s.lost) / float64(s.sent))
	}
	if n := float64(s.sent - s.lost); n > 0 {
		avg := s.sum / n
		h.AvgMs = round3(avg)
		h.BestMs, h.WorstMs = s.best, s.worst
		h.StDevMs = round3(math.Sqrt(math.Max(0, s.sumSq/n-avg*avg)))
		h.JitterMs = 0
		if s.jn > 0 {
			h.JitterMs = round3(s.jsum / float64(s.jn))
		}
	}
	return h
}

// MTR runs KindMTR: Rounds rounds, one probe per TTL per round, all TTLs of
// a round in parallel, one round per RoundInterval. After each round an
// MTRRound with the cumulative statistics is emitted. The path length is the
// lowest TTL at which the destination answered; hops beyond it are dropped. A
// router that reports the destination unreachable ends its round at its hop,
// and the next round probes only up to it; a round in which it does not report
// that again probes the whole path again, so one rate-limited or flapping
// answer does not cut the path for the rest of the run; once the destination
// has answered, the hops reported always reach it. If the destination never
// answered, trailing hops that never answered are dropped. Replies from
// addresses on the node's side of the network show without their address
// (hideLocalHops). Hops slices are
// never nil. On timeout or cancellation the rounds done so far are returned
// with ctx's error. When the guard refuses a probe's own connection (UDP and
// TCP dial through it on every probe) the run ends at once and the rounds done
// before are returned with that *netguard.BlockedError, which the executor
// reports as failed/blocked_by_policy. RxClock says where the receive times of
// the reported hops' statistics come from.
func MTR(ctx context.Context, env Env, p proto.MTRParams, emit func(proto.MTRRound)) (*proto.MTRResult, error) {
	dst, err := netguard.Resolve(ctx, env.Guard, env.Resolver, p.Host, env.Family)
	if err != nil {
		return nil, err
	}
	pr, err := openProber(p.Protocol, dst, p.Port, env.Guard)
	if err != nil {
		return nil, err
	}
	defer pr.close()
	return mtrVia(ctx, env, hideLocalHops(pr, env.Guard, dst), dst, p, emit)
}

// mtrVia is MTR after the target was resolved, checked and the prober
// opened; tests drive it with a fake prober.
func mtrVia(ctx context.Context, env Env, pr prober, dst netip.Addr, p proto.MTRParams, emit func(proto.MTRRound)) (*proto.MTRResult, error) {
	stats := make([]hopStat, p.MaxHops+1)
	path := p.MaxHops // the lowest TTL at which the destination answered
	limit := path     // the TTLs the next round probes
	reached := false
	timeout := min(env.probeTimeout(), env.roundInterval())
	res := &proto.MTRResult{ResolvedIP: dst.String(), Protocol: p.Protocol, Hops: []proto.MTRHop{}}
	start := time.Now()
	for round := 1; round <= p.Rounds; round++ {
		if round > 1 && !waitUntil(ctx, start.Add(time.Duration(round-1)*env.roundInterval())) {
			break
		}
		replies := make([]reply, limit+1)
		var wg sync.WaitGroup
		var pan core.Panics
		for ttl := 1; ttl <= limit; ttl++ {
			wg.Add(1)
			go func(ttl int) {
				defer wg.Done()
				pan.Do(func() { replies[ttl] = pr.probe(ctx, ttl, timeout) })
			}(ttl)
		}
		wg.Wait()
		pan.Rethrow()
		for ttl := 1; ttl <= limit; ttl++ {
			if replies[ttl].err != nil {
				// The guard refused this probe's connection: it was never sent, so the
				// round is incomplete. It is not added to the statistics, and no
				// further round starts.
				return res, replies[ttl].err
			}
		}
		if ctx.Err() != nil {
			break
		}
		probed := limit
		limit = path
		for ttl := 1; ttl <= probed; ttl++ {
			stats[ttl].add(replies[ttl])
			if replies[ttl].reached {
				path, limit, reached = ttl, ttl, true
				break
			}
			if replies[ttl].stop {
				limit = ttl
				break
			}
		}
		res.Rounds = round
		shown := limit
		if reached {
			shown = path // a later round's unreachable does not cut the path short of the destination
		}
		res.Hops = mtrHops(stats, shown)
		res.RxClock = rxClock(stats, len(res.Hops))
		emit(proto.MTRRound{Round: round, Hops: res.Hops})
	}
	return res, ctx.Err()
}

// rxClock is the rx_clock of the statistics of TTL 1..n.
func rxClock(stats []hopStat, n int) string {
	var kernel, user int
	for ttl := 1; ttl <= n; ttl++ {
		kernel, user = kernel+stats[ttl].kernel, user+stats[ttl].user
	}
	return rxstamp.ClockName(kernel, user)
}

// mtrHops snapshots TTL 1..limit, dropping trailing hops that never answered.
func mtrHops(stats []hopStat, limit int) []proto.MTRHop {
	last := limit
	for last > 0 && stats[last].sent == stats[last].lost {
		last--
	}
	if last < limit && last > 0 {
		limit = last
	}
	hops := make([]proto.MTRHop, 0, limit)
	for ttl := 1; ttl <= limit; ttl++ {
		hops = append(hops, stats[ttl].snapshot(ttl))
	}
	return hops
}

// waitUntil is sleepUntil; tests replace it to see the times MTR waits for
// (TestMTRRoundsKeepTheirSchedule).
var waitUntil = sleepUntil

// sleepUntil waits until t, and reports true then; false when ctx ends first
// (also when t has passed and ctx has ended).
func sleepUntil(ctx context.Context, t time.Time) bool {
	d := time.Until(t)
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
