//go:build linux

package pingprobe

import (
	"context"
	"testing"

	"go.cloud.me/test-agent/proto"
)

// TCPing records, for every probe in order, the kernel's own measurement of
// the connect's round trip (TCP_INFO tcpi_rtt) next to the agent's time, and
// says that the RTTs it reports are the agent's own (rx_clock user). The
// kernel's round trip lies inside the agent's: it runs from the SYN leaving to
// the SYN-ACK arriving, the agent's from before the connect to after it
// returned.
func TestTCPingKernelRTT(t *testing.T) {
	port := acceptAll(t)
	res, err := TCPing(context.Background(), loEnv(t), proto.TCPingParams{Host: "127.0.0.1", Port: port, Count: 4, TimeoutMs: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if res.RxClock != proto.RxClockUser || len(res.TCPRTTMicros) != len(res.Stats.RTTs) || res.Stats.Received != 4 {
		t.Fatalf("result %+v: want rx_clock user and one kernel round trip per probe", res)
	}
	for i, us := range res.TCPRTTMicros {
		if us <= 0 || float64(us) > res.Stats.RTTs[i]*1000+1 {
			t.Fatalf("probe %d: kernel %d µs, agent %v ms", i+1, us, res.Stats.RTTs[i])
		}
	}
	t.Logf("kernel %v µs, agent %v ms", res.TCPRTTMicros, res.Stats.RTTs)
	valid(t, "result-tcping.json", res)
}

// A probe that did not connect has no kernel round trip (-1, in its place);
// a run in which nothing connected has neither the list nor an rx_clock.
func TestTCPingKernelRTTRefused(t *testing.T) {
	res, err := TCPing(context.Background(), loEnv(t), proto.TCPingParams{Host: "127.0.0.1", Port: freePort(t), Count: 2, TimeoutMs: 1000})
	if err == nil || res == nil || res.RxClock != "" || res.TCPRTTMicros != nil {
		t.Fatalf("%+v, %v", res, err)
	}
}
