package pingprobe

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"testing"
	"time"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/proto/schemacheck"
)

var lo = netip.MustParseAddr("127.0.0.1")

// valid fails the test unless v, marshalled to JSON, matches the protocol
// schema file (proto/schemacheck).
func valid(t *testing.T, schema string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := schemacheck.ValidateFile(schema, b); err != nil {
		t.Fatalf("%s: %v", schema, err)
	}
}

// loEnv allows exactly 127.0.0.1 and spaces stream probes 20 ms apart.
func loEnv(t *testing.T) Env {
	return Env{Guard: netguardtest.Loopback(t, lo), Resolver: net.DefaultResolver, Interval: 20 * time.Millisecond}
}

// realEnv is the production guard (no blocklist, no local networks).
func realEnv(t *testing.T) Env {
	return Env{Guard: netguardtest.Guard(t, netguard.LocalNets{}), Resolver: net.DefaultResolver}
}

func TestPingLoopback(t *testing.T) {
	res, err := Ping(context.Background(), loEnv(t), proto.PingParams{Host: "127.0.0.1", Count: 3, IntervalMs: 200, SizeBytes: 56})
	if err != nil {
		t.Fatal(err)
	}
	if res.ResolvedIP != "127.0.0.1" || res.Stats.Sent != 3 || res.Stats.Received != 3 || len(res.Stats.RTTs) != 3 {
		t.Fatalf("result = %+v", res)
	}
	if res.Stats.MinMs <= 0 || res.Stats.MaxMs > 100 {
		t.Fatalf("loopback RTTs out of range: %+v", res.Stats)
	}
	valid(t, "result-ping.json", res)
}

func TestPingSmallAndLargePayload(t *testing.T) {
	for _, size := range []int{1, proto.MaxPingSize} {
		res, err := Ping(context.Background(), loEnv(t), proto.PingParams{Host: "127.0.0.1", Count: 1, IntervalMs: 200, SizeBytes: size})
		if err != nil || res.Stats.Received != 1 {
			t.Fatalf("size %d: %+v, %v", size, res, err)
		}
	}
}

// TestPingStreamLoopback runs on the real clock: a ping keeps a reader
// goroutine waiting on its socket for the whole run (icmpx.Demux), which is
// never durably blocked, so in a synctest bubble the clock would never move
// and the stream would hang. A stream waits for each reply the smaller of 1 s
// and the interval; on the 20 ms of loEnv a busy host lost replies (60 asked
// for, each within 20 ms). It now uses the production interval of 1 s, so
// each reply has the 1 s a node gives it, and 2 samples (1 s per run): the
// order of many samples is TestRunStreamEmitsEverySampleInOrder's.
func TestPingStreamLoopback(t *testing.T) {
	env := loEnv(t)
	env.Interval = time.Second
	var samples []proto.Sample
	res, err := PingStream(context.Background(), env, proto.PingStreamParams{Host: "127.0.0.1", DurationSec: 2, SizeBytes: 56},
		func(s proto.Sample) { samples = append(samples, s) })
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 2 || len(res.Samples) != 2 || res.Stats.Sent != 2 || res.Stats.Received != 2 || res.Stats.RTTs != nil {
		t.Fatalf("emitted %d, kept %d, stats %+v", len(samples), len(res.Samples), res.Stats)
	}
	for i, s := range res.Samples {
		if s != samples[i] || s.Seq != i+1 || s.RTTMs == core.Lost {
			t.Fatalf("sample %d = %+v (emitted %+v), want seq %d, answered", i+1, s, samples[i], i+1)
		}
		valid(t, "progress-stream.json", s)
	}
	valid(t, "result-stream.json", res)
}

// TestPingStreamFailureStillHasResult: a stream reports a StreamResult with
// Samples = [] even when it could not start.
func TestPingStreamFailureStillHasResult(t *testing.T) {
	res, err := PingStream(context.Background(), realEnv(t), proto.PingStreamParams{Host: "10.0.0.1", DurationSec: 60, SizeBytes: 56}, func(proto.Sample) {})
	if !netguard.IsBlocked(err) || res == nil || res.Samples == nil || len(res.Samples) != 0 {
		t.Fatalf("ping stream: %+v, %v", res, err)
	}
	valid(t, "result-stream.json", res)
}

func TestPingBlockedTargetsSendNothing(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "::ffff:127.0.0.1", "0.0.0.0", "::", "2130706433"} {
		if _, err := Ping(context.Background(), realEnv(t), proto.PingParams{Host: host, Count: 1, IntervalMs: 200, SizeBytes: 56}); !netguard.IsBlocked(err) {
			t.Errorf("ping %s: %v, want blocked", host, err)
		}
	}
}
