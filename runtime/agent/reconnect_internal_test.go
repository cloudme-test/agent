package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/gwselect"
)

func candidateIDs(list []gwselect.Candidate) string {
	s := ""
	for _, c := range list {
		k := c.ID
		if c.Pin != "" {
			k += "/direct"
		}
		if c.Err != nil {
			k += "!"
		}
		s += k + " "
	}
	return s
}

// unreachable demotes a candidate after a network failure only, behind the
// reachable ones of its group (Rank's order), and leaves the ranking alone
// after a refusal.
func TestUnreachableDemotes(t *testing.T) {
	pin := "MgKEkCfjz3hw7+dc+mLegDPuLVcvLHOskbLZ0Sv0LB8="
	a := &agent{}
	reset := func() {
		a.rank = rankCache{key: "k", at: time.Now(), list: []gwselect.Candidate{
			{ID: "hk", URL: "wss://gw-hk/v1/ws"}, {ID: "eu", URL: "wss://gw-eu/v1/ws"}, {ID: "us", URL: "wss://gw-us/v1/ws", Err: errors.New("x")},
			{ID: "hk", URL: "wss://192.0.2.1:8443/v1/ws", Pin: pin}, {ID: "eu", URL: "wss://192.0.2.2:8443/v1/ws", Pin: pin},
			{ID: "fallback", URL: "wss://agent/v1/ws", Fallback: true}}}
	}
	refused := fmt.Errorf("session: dial: %w", errors.New("failed to WebSocket dial: expected handshake response status code 101 but got 503"))
	// net/http wraps a certificate failure in *url.Error, which is a net.Error: still no path failure.
	badCert := fmt.Errorf("session: dial: %w", &url.Error{Op: "Get", URL: "https://gw-hk/v1/ws", Err: errors.New("tls: failed to verify certificate")})
	connRefused := fmt.Errorf("session: dial: %w", &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED})
	timeout := fmt.Errorf("session: waiting for welcome: %w", context.DeadlineExceeded)
	for _, tc := range []struct {
		name string
		cand gwselect.Candidate
		err  error
		want string
	}{
		{"503", gwselect.Candidate{ID: "hk", URL: "wss://gw-hk/v1/ws"}, refused, "hk eu us! hk/direct eu/direct fallback "},
		{"certificate", gwselect.Candidate{ID: "hk", URL: "wss://gw-hk/v1/ws"}, badCert, "hk eu us! hk/direct eu/direct fallback "},
		{"dial through url.Error", gwselect.Candidate{ID: "eu", URL: "wss://gw-eu/v1/ws"},
			&url.Error{Op: "Get", URL: "x", Err: &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNRESET}}, "hk eu! us! hk/direct eu/direct fallback "},
		{"connection refused", gwselect.Candidate{ID: "hk", URL: "wss://gw-hk/v1/ws"}, connRefused, "eu hk! us! hk/direct eu/direct fallback "},
		{"timeout", gwselect.Candidate{ID: "hk", URL: "wss://192.0.2.1:8443/v1/ws", Pin: pin}, timeout, "hk eu us! eu/direct hk/direct! fallback "},
		{"fallback", gwselect.Candidate{ID: "fallback", URL: "wss://agent/v1/ws", Fallback: true}, connRefused, "hk eu us! hk/direct eu/direct fallback "},
		{"unknown candidate", gwselect.Candidate{ID: "sg", URL: "wss://gw-sg/v1/ws"}, connRefused, "hk eu us! hk/direct eu/direct fallback "},
	} {
		reset()
		a.unreachable(tc.cand, tc.err)
		if got := candidateIDs(a.rank.list); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// connectCandidates measures a list once and reuses the ranking for the same
// list while it is younger than rankReuse; another list, or an older ranking,
// is measured again. The caller gets a copy.
func TestConnectCandidatesReuse(t *testing.T) {
	var probeCount atomic.Int32 // the candidates are probed in parallel
	a := &agent{c: Config{ConnectProber: func(context.Context, gwselect.Candidate) (time.Duration, error) {
		probeCount.Add(1)
		return time.Millisecond, nil
	}}}
	b := proto.Bootstrap{Gateways: []proto.GatewayInfo{{ID: "hk", URL: "wss://gw-hk/v1/ws"}, {ID: "eu", URL: "wss://gw-eu/v1/ws"}},
		FallbackURL: "wss://agent/v1/ws"}
	ctx := context.Background()
	l1 := a.connectCandidates(ctx, b)
	if probeCount.Load() != 2 || len(l1) != 3 {
		t.Fatalf("first ranking: %d probes, %d candidates", probeCount.Load(), len(l1))
	}
	l1[0].ID = "changed"
	l2 := a.connectCandidates(ctx, b)
	if probeCount.Load() != 2 || l2[0].ID == "changed" {
		t.Fatalf("reuse: %d probes (want 2), first %q (the kept ranking must not be the caller's slice)", probeCount.Load(), l2[0].ID)
	}
	b2 := b
	b2.Gateways = append([]proto.GatewayInfo{}, b.Gateways[0])
	a.connectCandidates(ctx, b2)
	if probeCount.Load() != 3 {
		t.Fatalf("another list: %d probes, want 3", probeCount.Load())
	}
	a.rank.at = time.Now().Add(-rankReuse)
	a.connectCandidates(ctx, b2)
	if probeCount.Load() != 4 {
		t.Fatalf("an old ranking: %d probes, want 4", probeCount.Load())
	}
	// A ranking in which no gateway answered is kept only for rankReuseNone (the node's network was down).
	var downCount atomic.Int32
	down := &agent{c: Config{ConnectProber: func(context.Context, gwselect.Candidate) (time.Duration, error) {
		downCount.Add(1)
		return 0, errors.New("network is unreachable")
	}}}
	down.connectCandidates(ctx, b)
	down.connectCandidates(ctx, b)
	if downCount.Load() != 2 {
		t.Fatalf("%d probes for two rounds within rankReuseNone, want 2 (one ranking)", downCount.Load())
	}
	if left := rankReuse - time.Since(down.rank.at); left > rankReuseNone {
		t.Fatalf("a ranking with no reachable gateway is kept for %v, want at most %v", left, rankReuseNone)
	}
	down.rank.at = time.Now().Add(-rankReuse)
	down.connectCandidates(ctx, b)
	if downCount.Load() != 4 {
		t.Fatalf("%d probes after rankReuseNone, want 4 (measured again)", downCount.Load())
	}
	// A cancelled round keeps nothing.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	a.rank = rankCache{}
	a.connectCandidates(cctx, b)
	if a.rank.key != "" {
		t.Fatal("a ranking made under a cancelled context was kept")
	}
}
