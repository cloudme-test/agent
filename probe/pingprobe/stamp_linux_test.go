//go:build linux

package pingprobe

import (
	"context"
	"testing"
	"time"

	"go.cloud.me/test-agent/probe/icmpx"
	"go.cloud.me/test-agent/proto"
)

// On Linux PING's RTTs end at the kernel's receive stamps (rx_clock kernel),
// for PING and its stream variant; the TCPing stream keeps the read time and
// has no rx_clock.
//
// A ping cannot run in a synctest bubble (icmpx.Demux's reader goroutine waits
// on the socket for the whole run), so this test is on the real clock, with
// the margins a node has: PING waits PingReplyTimeout (2 s) for each reply;
// the stream waits the smaller of 1 s and the interval, and runs at the
// production interval of 1 s here (on loEnv's 20 ms a busy host could miss
// every reply, and with no reply there is no rx_clock). The TCPing stream
// stays on loEnv: its rx_clock is "" whether its connects are answered or not.
func TestPingRxClock(t *testing.T) {
	res, err := Ping(context.Background(), loEnv(t), proto.PingParams{Host: "127.0.0.1", Count: 3, IntervalMs: 50, SizeBytes: 56})
	if err != nil || res.RxClock != proto.RxClockKernel || res.Stats.Received != 3 {
		t.Fatalf("ping: %+v, %v", res, err)
	}
	valid(t, "result-ping.json", res)
	env := loEnv(t)
	env.Interval = time.Second
	st, err := PingStream(context.Background(), env, proto.PingStreamParams{Host: "127.0.0.1", DurationSec: 2, SizeBytes: 56},
		func(proto.Sample) {})
	if err != nil || st.RxClock != proto.RxClockKernel || st.Stats.Received != 2 {
		t.Fatalf("ping stream: %+v, %v", st, err)
	}
	valid(t, "result-stream.json", st)
	ts, err := TCPingStream(context.Background(), loEnv(t), proto.TCPingStreamParams{Host: "127.0.0.1", Port: acceptAll(t), DurationSec: 2},
		func(proto.Sample) {})
	if err != nil || ts.RxClock != "" {
		t.Fatalf("tcping stream: %+v, %v", ts, err)
	}
}

// An echo's RTT ends at the kernel's stamp when it has one; a stamp before the
// send cannot be right and the read time is used, not labelled kernel.
func TestRTTOf(t *testing.T) {
	sent := time.Now()
	userAt := sent.Add(3 * time.Millisecond)
	for name, c := range map[string]struct {
		p      icmpx.Packet
		ms     float64
		kernel bool
	}{
		"stamped":           {icmpx.Packet{At: sent.Add(time.Millisecond), UserAt: userAt, Kernel: true}, 1, true},
		"no stamp":          {icmpx.Packet{At: userAt, UserAt: userAt}, 3, false},
		"stamp before send": {icmpx.Packet{At: sent.Add(-time.Millisecond), UserAt: userAt, Kernel: true}, 3, false},
	} {
		ms, kernel := rttOf(c.p, sent)
		if kernel != c.kernel || ms != c.ms {
			t.Errorf("%s: %v ms, kernel %v", name, ms, kernel)
		}
	}
}
