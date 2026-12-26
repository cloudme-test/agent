//go:build linux || darwin

package traceprobe

import (
	"context"
	"net"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

// Traceroute and MTR end their RTTs at the kernel's receive stamps of the ICMP
// answers (rx_clock kernel), as PING does. The target's own answer to a TCP
// probe (its SYN-ACK or reset) ends the connect and has no stamp: the agent's
// time, so on loopback, where the target is the only hop, a TCP trace is user.
// One query per hop and one probe per round: answers that arrive while a read
// is under way keep the read time (rxstamp.Use), which only a burst of them
// can meet.
func TestTraceRxClockLoopback(t *testing.T) {
	open, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	go func() {
		for {
			c, err := open.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	for _, c := range []struct {
		proto string
		port  int
		want  string
	}{
		{"icmp", 0, proto.RxClockKernel},
		{"udp", closedPort(t, "udp"), proto.RxClockKernel},
		{"tcp", open.Addr().(*net.TCPAddr).Port, proto.RxClockUser},
		{"tcp", closedPort(t, "tcp"), proto.RxClockUser},
	} {
		res, err := Trace(context.Background(), loEnv(t), proto.TraceParams{Host: "127.0.0.1", Protocol: c.proto, Port: c.port, MaxHops: 30, Queries: 1},
			func(proto.TraceHop) {})
		if err != nil || !res.Reached || res.RxClock != c.want {
			t.Fatalf("%s/%d: %+v, %v; want rx_clock %q", c.proto, c.port, res, err, c.want)
		}
		valid(t, "result-trace.json", res)

		// An MTR probe waits at most one round: slow enough for an emulated guest.
		env := loEnv(t)
		env.RoundInterval = 300 * time.Millisecond
		mres, err := MTR(context.Background(), env, proto.MTRParams{Host: "127.0.0.1", Protocol: c.proto, Port: c.port, MaxHops: 30, Rounds: 3},
			func(proto.MTRRound) {})
		if err != nil || len(mres.Hops) != 1 || mres.Hops[0].Lost == mres.Hops[0].Sent || mres.RxClock != c.want {
			t.Fatalf("mtr %s/%d: %+v, %v; want rx_clock %q", c.proto, c.port, mres, err, c.want)
		}
		valid(t, "result-mtr.json", mres)
	}
}

// A trace that no probe answered says nothing about its receive times.
func TestTraceRxClockNothingAnswered(t *testing.T) {
	res, _, err := runFake(t, context.Background(), proto.TraceParams{Host: "192.0.2.99", Protocol: "icmp", MaxHops: 3, Queries: 2},
		func(context.Context, int) reply { return lost() })
	if err != nil || res.RxClock != "" || len(res.Hops) != 3 {
		t.Fatalf("%+v, %v", res, err)
	}
	valid(t, "result-trace.json", res)
}
