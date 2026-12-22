package agent

import (
	"context"
	"errors"
	"net"
	"os"
	"slices"
	"strings"
	"time"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/gwselect"
)

// Ranking for reconnects. Every round of the connect loop needs the
// candidates in gwselect.Rank order, and Rank measures every candidate with a
// TLS handshake. When a gateway goes away, all of its nodes reconnect at once;
// if every round measured again, each retry of each node would cost every
// gateway one TLS handshake per path and attempt, several times the work of
// the session handshakes themselves, exactly while the gateways are busiest.
// So the connect loop measures each candidate once per round (ConnectProber)
// and reuses a ranking younger than rankReuse for the same gateway list. A
// candidate that could not be reached in the meantime (a network failure, not
// a refusal) is marked unreachable in the kept ranking and moved behind the
// reachable ones of its group, as a new measurement would have put it.

// networkFailure reports whether err is a failure of the path: an error of
// the network operation (refused, reset, unreachable; also an alert the server
// sends during TLS, which comes as a read error) or a timeout. An HTTP
// refusal, an error frame and a certificate or pin failure the agent finds
// are not: url.Error, which wraps every failed dial of net/http, implements
// net.Error itself, so the check looks for the operation or the timeout
// inside it.
func networkFailure(err error) bool {
	if err == nil {
		return false
	}
	var op *net.OpError
	if errors.As(err, &op) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// rankReuse is how long the connect loop reuses a ranking; rankReuseNone one
// in which no gateway answered.
const (
	rankReuse     = 2 * time.Minute
	rankReuseNone = 15 * time.Second
)

// rankCache is the connect loop's last ranking. Only the connect loop's
// goroutine uses it.
type rankCache struct {
	key  string
	at   time.Time // monotonic
	list []gwselect.Candidate
}

// rankKey identifies a gateway list: the candidates Rank builds from it.
func rankKey(b proto.Bootstrap) string {
	var sb strings.Builder
	for _, g := range b.Gateways {
		sb.WriteString(g.ID + "\x00" + g.URL + "\x00" + g.CertPin + "\x00" + strings.Join(g.Addrs, ",") + "\x01")
	}
	sb.WriteString(b.FallbackURL)
	return sb.String()
}

// connectCandidates returns the candidates of a connect round: the kept
// ranking of the same list when it is younger than rankReuse, else a new one.
func (a *agent) connectCandidates(ctx context.Context, b proto.Bootstrap) []gwselect.Candidate {
	key := rankKey(b)
	if a.rank.key == key && !a.rank.at.IsZero() && time.Since(a.rank.at) < rankReuse {
		return slices.Clone(a.rank.list)
	}
	list := gwselect.Rank(ctx, b, a.c.ConnectProber)
	// A ranking in which no gateway answered is kept only briefly
	// (rankReuseNone): long enough that gateways too busy to answer a probe are
	// not probed again by every retry, short enough that a node whose own
	// network was down measures again soon after it is back.
	answered := slices.ContainsFunc(list, func(c gwselect.Candidate) bool { return !c.Fallback && c.Err == nil })
	switch {
	case ctx.Err() != nil:
		a.rank = rankCache{}
	case answered:
		a.rank = rankCache{key: key, at: time.Now(), list: slices.Clone(list)}
	default:
		a.rank = rankCache{key: key, at: time.Now().Add(rankReuseNone - rankReuse), list: slices.Clone(list)}
	}
	return list
}

// unreachable marks cand unreachable in the kept ranking after err, a failure
// before welcome: only a network failure (refused, reset, timed out) counts. A
// refusal by the gateway (HTTP 503, an error frame) or a certificate problem
// says nothing about the path.
func (a *agent) unreachable(cand gwselect.Candidate, err error) {
	if cand.Fallback || !networkFailure(err) {
		return
	}
	i := slices.IndexFunc(a.rank.list, func(c gwselect.Candidate) bool { return c.URL == cand.URL && c.Pin == cand.Pin })
	if i < 0 || a.rank.list[i].Err != nil {
		return
	}
	a.rank.list[i].Err = err
	// Rank's order: domains, then IP-direct addresses, then the fallback; within
	// each group the reachable ones first. The stable sort keeps the rest.
	group := func(c gwselect.Candidate) int {
		switch {
		case c.Fallback:
			return 2
		case c.Pin != "":
			return 1
		}
		return 0
	}
	slices.SortStableFunc(a.rank.list, func(x, y gwselect.Candidate) int {
		if gx, gy := group(x), group(y); gx != gy {
			return gx - gy
		}
		switch {
		case x.Err == nil && y.Err != nil:
			return -1
		case x.Err != nil && y.Err == nil:
			return 1
		}
		return 0
	})
}
