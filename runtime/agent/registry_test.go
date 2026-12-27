package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/gwselect"
	"go.cloud.me/test-agent/runtime/session"
)

func TestDecide(t *testing.T) {
	const ms = time.Millisecond
	pin := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	unreachable := errors.New("unreachable")
	dom := func(id string, rtt time.Duration) gwselect.Candidate {
		return gwselect.Candidate{ID: id, URL: "wss://gw-" + id + ".cloud.me/v1/ws", RTT: rtt}
	}
	direct := func(id, addr string, rtt time.Duration) gwselect.Candidate {
		return gwselect.Candidate{ID: id, URL: "wss://" + addr + "/v1/ws", Pin: pin, RTT: rtt}
	}
	down := func(c gwselect.Candidate) gwselect.Candidate { c.RTT, c.Err = 0, unreachable; return c }
	fb := gwselect.Candidate{ID: "fallback", URL: "wss://agent.cloud.me/v1/ws", Fallback: true}
	list := func(ids ...string) proto.Bootstrap {
		b := proto.Bootstrap{FallbackURL: fb.URL, Gateways: []proto.GatewayInfo{}}
		for _, id := range ids {
			b.Gateways = append(b.Gateways, proto.GatewayInfo{ID: id, URL: "wss://gw-" + id + ".cloud.me/v1/ws", Region: "hk"})
		}
		return b
	}
	cases := []struct {
		name   string
		cur    gwselect.Candidate
		b      proto.Bootstrap
		ranked []gwselect.Candidate // nil: Rank must not be called
		want   moveReason
	}{
		{"current gateway removed", dom("hk", 0), list("eu"), nil, reasonLeft},
		// An empty active list moves nobody.
		{"no gateways at all", dom("hk", 0), list(), nil, stay},
		{"fallback, a gateway answers", fb, list("hk", "eu"),
			[]gwselect.Candidate{dom("eu", 30*ms), down(dom("hk", 0)), fb}, reasonOffFallback},
		{"fallback, only an IP-direct address answers", fb, list("hk"),
			[]gwselect.Candidate{down(dom("hk", 0)), direct("hk", "192.0.2.1:8443", 30*ms), fb}, reasonOffFallback},
		{"fallback, no gateway answers", fb, list("hk", "eu"),
			[]gwselect.Candidate{down(dom("hk", 0)), down(dom("eu", 0)), down(direct("hk", "192.0.2.1:8443", 0)), fb}, stay},
		{"fallback, still no gateways", fb, list(), nil, stay},
		{"current unreachable", dom("hk", 0), list("hk", "eu"),
			[]gwselect.Candidate{dom("eu", 50*ms), down(dom("hk", 0)), fb}, reasonUnreachable},
		{"current path kind unreachable", direct("hk", "192.0.2.1:8443", 0), list("hk", "eu"),
			[]gwselect.Candidate{dom("hk", 10*ms), dom("eu", 50*ms), down(direct("hk", "192.0.2.1:8443", 0)), fb}, reasonUnreachable},
		// No gateway answers: the node's own line, not its gateway.
		{"nobody answers", dom("hk", 0), list("hk", "eu"),
			[]gwselect.Candidate{down(dom("hk", 0)), down(dom("eu", 0)), down(direct("eu", "192.0.2.1:8443", 0)), fb}, stay},
		{"only an IP-direct address of the current gateway answers", dom("hk", 0), list("hk"),
			[]gwselect.Candidate{down(dom("hk", 0)), direct("hk", "192.0.2.1:8443", 30*ms), fb}, reasonUnreachable},
		{"much faster", dom("hk", 0), list("hk", "sg"),
			[]gwselect.Candidate{dom("sg", 10*ms), dom("hk", 100*ms), fb}, reasonFaster},
		{"exactly 30 percent and 30 ms", dom("hk", 0), list("hk", "sg"),
			[]gwselect.Candidate{dom("sg", 70*ms), dom("hk", 100*ms), fb}, reasonFaster},
		{"exactly 20 ms and 30 percent", dom("hk", 0), list("hk", "sg"),
			[]gwselect.Candidate{dom("sg", 46*ms), dom("hk", 66*ms), fb}, reasonFaster},
		{"20 ms but under 30 percent", dom("hk", 0), list("hk", "sg"),
			[]gwselect.Candidate{dom("sg", 47*ms), dom("hk", 66*ms), fb}, stay},
		{"30 percent but under 20 ms", dom("hk", 0), list("hk", "sg"),
			[]gwselect.Candidate{dom("sg", 21*ms), dom("hk", 40*ms), fb}, stay},
		{"current is the fastest", dom("hk", 0), list("hk", "sg"),
			[]gwselect.Candidate{dom("hk", 10*ms), dom("sg", 80*ms), fb}, stay},
		{"fastest is the same gateway on another path", direct("hk", "192.0.2.1:8443", 0), list("hk", "sg"),
			[]gwselect.Candidate{dom("hk", 10*ms), down(dom("sg", 0)), direct("hk", "192.0.2.1:8443", 200*ms), fb}, stay},
		{"best is the first reachable in Rank order (domains first)", dom("hk", 0), list("hk", "sg"),
			[]gwselect.Candidate{dom("hk", 100*ms), down(dom("sg", 0)), direct("sg", "192.0.2.9:8443", 5*ms), fb}, stay},
		{"fastest is another address of the same gateway", direct("hk", "192.0.2.2:8443", 0), list("hk", "sg"),
			[]gwselect.Candidate{down(dom("hk", 0)), down(dom("sg", 0)), direct("hk", "192.0.2.1:8443", 20*ms),
				direct("sg", "192.0.2.9:8443", 60*ms), direct("hk", "192.0.2.2:8443", 200*ms), fb}, stay},
		// The current session's own address (200 ms) is compared, not the gateway's
		// fastest address (80 ms, against which sg would be under 30 % faster).
		{"IP-direct current compared on its own address", direct("hk", "192.0.2.2:8443", 0), list("hk", "sg"),
			[]gwselect.Candidate{down(dom("hk", 0)), down(dom("sg", 0)), direct("sg", "192.0.2.9:8443", 60*ms),
				direct("hk", "192.0.2.1:8443", 80*ms), direct("hk", "192.0.2.2:8443", 200*ms), fb}, reasonFaster},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rank := func() []gwselect.Candidate {
				if tc.ranked == nil {
					t.Fatal("Rank called although the decision needs no measurement")
				}
				return tc.ranked
			}
			if got := decide(tc.cur, tc.b, rank); got != tc.want {
				t.Fatalf("decide = %v, want %v", got, tc.want)
			}
		})
	}
}

// A newer decision of the same class (left, unreachable and off-fallback all
// use MigrateMaxDelay; faster uses SwitchMaxDelay) keeps the earlier time; any
// other newer decision replaces the scheduled one.
func TestKeepScheduled(t *testing.T) {
	t0 := time.Now()
	early, late := t0.Add(time.Minute), t0.Add(5*time.Minute)
	cases := []struct {
		name          string
		scheduled     moveReason
		at            time.Time
		r             moveReason
		newAt         time.Time
		wantKeepFirst bool
	}{
		{"left, then left later", reasonLeft, early, reasonLeft, late, true},
		{"left, then left earlier", reasonLeft, late, reasonLeft, early, false},
		{"left, then unreachable later", reasonLeft, early, reasonUnreachable, late, true},
		{"unreachable, then left later", reasonUnreachable, early, reasonLeft, late, true},
		{"off fallback, then left later", reasonOffFallback, early, reasonLeft, late, true},
		{"faster, then faster later", reasonFaster, early, reasonFaster, late, true},
		{"faster, then left later", reasonFaster, early, reasonLeft, late, false},
		{"left, then faster later", reasonLeft, early, reasonFaster, late, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := keepScheduled(tc.scheduled, tc.at, tc.r, tc.newAt); got != tc.wantKeepFirst {
				t.Fatalf("keepScheduled = %v, want %v", got, tc.wantKeepFirst)
			}
		})
	}
}

// A session counts as ended by a migration only when the migration's cancel
// came first and the session did not end with an error frame of the gateway:
// a racing duplicate_session or node_disabled keeps its long wait and its
// last_error.
func TestSessionMigrated(t *testing.T) {
	cand := gwselect.Candidate{ID: "hk", URL: "wss://gw-hk.cloud.me/v1/ws"}
	remote := &session.RemoteError{Code: proto.CodeDuplicateSession, Message: "another process"}
	cases := []struct {
		name      string
		runDone   bool  // the agent's context ended
		cause     error // how the session's context was cancelled (nil: by the session's own end)
		err       error // what session.Run returned
		wantMoved bool
	}{
		{"migration", false, errMigrating, context.Canceled, true},
		{"migration racing with a gateway error", false, errMigrating, remote, false},
		{"migration racing with a wrapped gateway error", false, errMigrating, fmt.Errorf("x: %w", remote), false},
		{"session ended by itself", false, nil, errors.New("session: read: EOF"), false},
		{"agent shutting down", true, errMigrating, context.Canceled, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			l := newLive(ctx, cand)
			if tc.cause != nil {
				l.cancel(tc.cause)
			} else {
				l.cancel(nil)
			}
			if tc.runDone {
				cancel()
			}
			if got := sessionMigrated(ctx, l, tc.err); got != tc.wantMoved {
				t.Fatalf("sessionMigrated = %v, want %v", got, tc.wantMoved)
			}
		})
	}
}

// The line of a measurement names gateways and round trips, never an address:
// not the URL, nor the error text, which holds one. It has an end.
func TestRTTList(t *testing.T) {
	ranked := []gwselect.Candidate{
		{ID: "sg", URL: "wss://gw-sg.example.com/v1/ws", RTT: 10*time.Millisecond + 400*time.Microsecond},
		{ID: "hk", URL: "wss://gw-hk.example.com/v1/ws", Err: errors.New("dial tcp 192.0.2.1:443: i/o timeout")},
		{ID: "sg", URL: "wss://192.0.2.2:8443/v1/ws", Pin: "x", RTT: 9 * time.Millisecond},
		{ID: "hk", URL: "wss://[2001:db8::1]:8443/v1/ws", Pin: "x", Err: errors.New("network is unreachable")},
		{ID: "fallback", URL: "wss://agent.example.com/v1/ws", Fallback: true},
	}
	if got, want := rttList(ranked), "sg=10ms hk=none sg/ip=9ms hk/ip=none"; got != want {
		t.Errorf("rttList = %q, want %q", got, want)
	}
	var many []gwselect.Candidate
	for i := range 40 {
		many = append(many, gwselect.Candidate{ID: fmt.Sprintf("g%d", i), RTT: time.Millisecond})
	}
	if got := strings.Fields(rttList(many)); len(got) != maxRTTList+1 || got[maxRTTList] != "..." {
		t.Errorf("%d gateways give %d words, want %d and an ellipsis: %q", len(many), len(got), maxRTTList, got)
	}
	if got := rttList(nil); got != "" {
		t.Errorf("rttList(nil) = %q", got)
	}
}

// What the agent measured can be looked at again right before a move; that a
// gateway left the list, or what the node can do, cannot.
func TestMeasuredReasons(t *testing.T) {
	for r, want := range map[moveReason]bool{stay: false, reasonLeft: false, reasonUnreachable: true, reasonFaster: true, reasonOffFallback: true, reasonCaps: false} {
		if r.measured() != want {
			t.Errorf("%v.measured() = %v, want %v", r, !want, want)
		}
	}
}
