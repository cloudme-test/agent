package pingprobe

import (
	"context"
	"net/netip"
	"testing"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

func TestTCPingRefusedReason(t *testing.T) {
	ctx := context.Background()
	_, err := TCPing(ctx, loEnv(t), proto.TCPingParams{Host: "127.0.0.1", Port: freePort(t), Count: 2, TimeoutMs: 1000})
	if st, code, reason := core.Explain(ctx, err, proto.CodeInternal); st != proto.StatusFailed ||
		code != proto.CodeConnectRefused || reason != proto.ReasonConnectRefused {
		t.Fatalf("%v → %s/%s/%q, want failed/connect_refused/connect_refused", err, st, code, reason)
	}
}

func TestTCPingNameReasons(t *testing.T) {
	env := loEnv(t)
	env.Resolver = failResolver{}
	ctx := context.Background()
	_, err := TCPing(ctx, env, proto.TCPingParams{Host: "nx.example", Port: 443, Count: 1, TimeoutMs: 1000})
	if st, code, reason := core.Explain(ctx, err, proto.CodeInternal); st != proto.StatusFailed ||
		code != proto.CodeDNSFailed || reason != proto.ReasonDNSNotFound {
		t.Fatalf("%v → %s/%s/%q", err, st, code, reason)
	}
}

// noConnect: the code is what it always was (connect_refused only when every
// attempt was refused, else timeout); the reason names the way all the
// attempts failed, and nothing when they failed in different ways.
func TestTCPingNoConnectReason(t *testing.T) {
	cases := []struct {
		refused, unreachable, timedOut int
		code                           proto.ErrorCode
		reason                         proto.FailReason
	}{
		{4, 0, 0, proto.CodeConnectRefused, proto.ReasonConnectRefused},
		{0, 4, 0, proto.CodeTimeout, proto.ReasonHostUnreachable},
		{1, 3, 0, proto.CodeTimeout, proto.ReasonHostUnreachable},
		{0, 0, 4, proto.CodeTimeout, proto.ReasonConnectTimeout},
		{2, 1, 1, proto.CodeTimeout, proto.ReasonConnectTimeout},
		{0, 0, 3, proto.CodeTimeout, ""}, // one attempt failed some other way
		{0, 0, 0, proto.CodeTimeout, ""},
	}
	for _, c := range cases {
		e := &tcpEcho{addr: "192.0.2.1:443"}
		e.refused.Store(int32(c.refused))
		e.unreachable.Store(int32(c.unreachable))
		e.timedOut.Store(int32(c.timedOut))
		st, code, reason := core.Explain(context.Background(), e.noConnect(4), proto.CodeInternal)
		if st != proto.StatusFailed || code != c.code || reason != c.reason {
			t.Errorf("refused %d, unreachable %d, timed out %d: %s/%s/%q, want failed/%s/%q",
				c.refused, c.unreachable, c.timedOut, st, code, reason, c.code, c.reason)
		}
	}
}

// noReply (Ping): host_unreachable only when every probe was answered as
// unreachable, as in TCPing; a few unreachable answers among silent probes
// give no reason. The code is timeout either way.
func TestPingNoReplyReason(t *testing.T) {
	for _, c := range []struct {
		unreachable int
		reason      proto.FailReason
	}{
		{4, proto.ReasonHostUnreachable},
		{3, ""},
		{1, ""},
		{0, ""},
	} {
		e := &icmpEcho{dst: netip.MustParseAddr("192.0.2.1")}
		e.unreachable.Store(int32(c.unreachable))
		st, code, reason := core.Explain(context.Background(), e.noReply(4), proto.CodeInternal)
		if st != proto.StatusFailed || code != proto.CodeTimeout || reason != c.reason {
			t.Errorf("%d of 4 unreachable: %s/%s/%q, want failed/timeout/%q", c.unreachable, st, code, reason, c.reason)
		}
	}
}
