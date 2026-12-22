package traceprobe

import (
	"fmt"
	"testing"

	"go.cloud.me/test-agent/proto"
)

// targetHopMayBeLost says whether the hop netlab tests excuse may be the
// target's own (TestTraceThroughRouters, judgeTrace). Then the target answers
// one TTL later, as a real traceroute shows it. Off since v1.5: the one time
// the target's answers were lost, its namespace's ICMP error budget had run
// out, and netlab now lifts it (icmpBudget); a lost target hop would be a
// fault to find, not a loss to excuse.
const targetHopMayBeLost = false

// checkChainTrace checks the hops of a trace through a netlab chain against
// want, each hop's expected address as shown ("" for a router the guard
// hides), the target last, with queries probes per hop, and counts the
// losses: one for a hop none of whose probes was answered (shown as *, no
// address, every RTT lost) and one for each unanswered probe of a hop that
// answered. A hop may be lost; the target's own hop only when
// targetHopLost allows it, the target then answering at the next TTL. Every
// hop's TTL and address must be right, the target must be reached and be the
// last hop, and the trace must end on an answer.
func checkChainTrace(hops []proto.TraceHop, reached bool, want []string, queries int, targetHopLost bool) (losses int, err error) {
	n := len(want)
	if !reached {
		return 0, fmt.Errorf("not reached")
	}
	late := false // the target answered at TTL n+1, its own hop lost
	switch len(hops) {
	case n:
	case n + 1:
		if !targetHopLost {
			return 0, fmt.Errorf("%d hops, want %d (the target at TTL %d, its own hop lost)", len(hops), n, n+1)
		}
		late = true
	default:
		return 0, fmt.Errorf("%d hops, want %d", len(hops), n)
	}
	for i, h := range hops {
		if h.TTL != i+1 || len(h.RTTs) != queries {
			return 0, fmt.Errorf("hop %d = %+v, want TTL %d with %d RTTs", i+1, h, i+1, queries)
		}
		answered := 0
		for _, r := range h.RTTs {
			if r >= 0 {
				answered++
			}
		}
		if answered == 0 {
			if h.IP != "" {
				return 0, fmt.Errorf("hop %d = %+v: no answer, but an address", i+1, h)
			}
			if i == len(hops)-1 {
				return 0, fmt.Errorf("hop %d = %+v: the trace ends without the target's answer", i+1, h)
			}
			losses++
			continue
		}
		wantIP := want[min(i, n-1)]
		if late && i == n-1 {
			return 0, fmt.Errorf("hop %d = %+v: answered at the target's TTL, but the target came at the next", i+1, h)
		}
		if h.IP != wantIP {
			return 0, fmt.Errorf("hop %d = %+v, want address %q", i+1, h, wantIP)
		}
		losses += queries - answered
	}
	return losses, nil
}

// judgeTrace is TestTraceThroughRouters' verdict on one trace: right as
// checkChainTrace sees it, with at most one loss (one hop or one probe).
func judgeTrace(hops []proto.TraceHop, reached bool, want []string, queries int, targetHopLost bool) error {
	losses, err := checkChainTrace(hops, reached, want, queries, targetHopLost)
	if err != nil {
		return err
	}
	if losses > 1 {
		return fmt.Errorf("%d losses, at most 1", losses)
	}
	return nil
}

// chainTrace is one trace of TestTraceThroughRoutersRepeated.
type chainTrace struct {
	name    string
	hops    []proto.TraceHop
	reached bool
	want    []string
}

// judgeRepeated is TestTraceThroughRoutersRepeated's verdict: every trace
// right as checkChainTrace sees it, and at most maxLost losses over the
// whole run, a lost target hop (where allowed) counting as one. So a product
// that never recognizes the target's answer at its TTL loses it in every
// trace and fails, however the single run excuses one loss.
func judgeRepeated(traces []chainTrace, queries, maxLost int, targetHopLost bool) error {
	lost := 0
	for _, tr := range traces {
		losses, err := checkChainTrace(tr.hops, tr.reached, tr.want, queries, targetHopLost)
		if err != nil {
			return fmt.Errorf("%s: %w", tr.name, err)
		}
		lost += losses
	}
	if lost > maxLost {
		return fmt.Errorf("%d losses over the whole run, at most %d", lost, maxLost)
	}
	return nil
}

// chainHops builds the hops of a trace through two routers and the target
// (10.0.0.1, 10.0.1.1, 10.0.2.1; "" for a hidden router), two probes a hop: a
// hop named "*" lost both, "r1-" and the like lost their second probe.
func chainHops(names ...string) []proto.TraceHop {
	addr := map[string]string{"r1": "10.0.0.1", "r2": "10.0.1.1", "t": "10.0.2.1", "h": ""}
	var hops []proto.TraceHop
	for i, n := range names {
		h := proto.TraceHop{TTL: i + 1, RTTs: []float64{1, 1}}
		switch {
		case n == "*":
			h.RTTs = []float64{-1, -1}
		case n[len(n)-1] == '-':
			h.IP, h.RTTs = addr[n[:len(n)-1]], []float64{1, -1}
		default:
			h.IP = addr[n]
		}
		hops = append(hops, h)
	}
	return hops
}

var chainWant = []string{"10.0.0.1", "10.0.1.1", "10.0.2.1"}

// TestChainJudgment: TestTraceThroughRouters' verdict on one trace (netlab;
// judged here without it). One hop lost (shown as *) or one probe lost
// passes; two losses, a hop out of order or with the wrong address, the
// target at the wrong TTL, a hop after the target, a trace that does not end
// on the target fail. The target's own hop lost passes only where allowed
// (targetHopMayBeLost), the target then at the next TTL. Before v1.5 the test
// failed every trace with a hop lost.
func TestChainJudgment(t *testing.T) {
	hidden := []string{"", "", "10.0.2.1"}
	for _, c := range []struct {
		name        string
		hops        []proto.TraceHop
		want        []string
		targetLost  bool // targetHopMayBeLost
		ok          bool
		reachedFlag bool
	}{
		{"all answered", chainHops("r1", "r2", "t"), chainWant, false, true, true},
		{"routers hidden", chainHops("h", "h", "t"), hidden, false, true, true},
		{"a router's hop lost", chainHops("r1", "*", "t"), chainWant, false, true, true},
		{"a hidden router's hop lost", chainHops("*", "h", "t"), hidden, false, true, true},
		{"one probe lost", chainHops("r1-", "r2", "t"), chainWant, false, true, true},
		{"two hops lost", chainHops("*", "*", "t"), chainWant, false, false, true},
		{"a hop and a probe lost", chainHops("*", "r2", "t-"), chainWant, false, false, true},
		{"routers in the wrong order", chainHops("r2", "r1", "t"), chainWant, false, false, true},
		{"a router shown that should be hidden", chainHops("r1", "h", "t"), hidden, false, false, true},
		{"the target at TTL 2", chainHops("r1", "t"), chainWant, false, false, true},
		{"the target at TTL 4 behind a router", chainHops("r1", "r2", "r2", "t"), chainWant, true, false, true},
		{"a hop after the target", chainHops("r1", "r2", "t", "t"), chainWant, true, false, true},
		{"ends on a lost hop", chainHops("r1", "r2", "*"), chainWant, true, false, true},
		{"not reached", chainHops("r1", "r2", "t"), chainWant, false, false, false},
		{"the target's hop lost, not allowed", chainHops("r1", "r2", "*", "t"), chainWant, false, false, true},
		{"the target's hop lost, allowed", chainHops("r1", "r2", "*", "t"), chainWant, true, true, true},
		{"the target's hop and a router's lost", chainHops("r1", "*", "*", "t"), chainWant, true, false, true},
	} {
		err := judgeTrace(c.hops, c.reachedFlag, c.want, 2, c.targetLost)
		if (err == nil) != c.ok {
			t.Errorf("%s: judgeTrace = %v, want ok %v", c.name, err, c.ok)
		}
	}
}

// TestChainJudgmentRepeated: TestTraceThroughRoutersRepeated's verdict over
// its run (6 rounds, 2 families, 3 protocols): one loss in the whole run
// passes, also a lost target hop where allowed; a target whose answer at its
// own TTL is lost in every round fails, though each trace alone would pass,
// as do two losses anywhere.
func TestChainJudgmentRepeated(t *testing.T) {
	run := func(lose func(round, trace int) bool, lost []string) []chainTrace {
		var traces []chainTrace
		for round := range 6 {
			for trace := range 6 { // 2 families x 3 protocols
				names := []string{"r1", "r2", "t"}
				if lose(round, trace) {
					names = lost
				}
				traces = append(traces, chainTrace{fmt.Sprintf("round %d trace %d", round, trace), chainHops(names...), true, chainWant})
			}
		}
		return traces
	}
	never := func(int, int) bool { return false }
	once := func(round, trace int) bool { return round == 2 && trace == 4 }
	always := func(int, int) bool { return true }
	targetLost := []string{"r1", "r2", "*", "t"}
	for _, c := range []struct {
		name       string
		traces     []chainTrace
		targetLost bool
		ok         bool
	}{
		{"no loss", run(never, nil), false, true},
		{"one router hop lost once", run(once, []string{"r1", "*", "t"}), false, true},
		{"the target's hop lost once, allowed", run(once, targetLost), true, true},
		{"the target's hop lost once, not allowed", run(once, targetLost), false, false},
		{"the target's hop lost every time, allowed", run(always, targetLost), true, false},
		{"two losses", run(func(round, trace int) bool { return round == 2 && trace < 2 }, []string{"r1-", "r2", "t"}), false, false},
	} {
		err := judgeRepeated(c.traces, 2, 1, c.targetLost)
		if (err == nil) != c.ok {
			t.Errorf("%s: judgeRepeated = %v, want ok %v", c.name, err, c.ok)
		}
	}
}
