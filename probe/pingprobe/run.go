// Package pingprobe implements PING, TCPing and their continuous (stream)
// variants.
package pingprobe

import (
	"context"
	"sync"
	"time"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// Env is what the probes need from the executor.
type Env struct {
	Guard    netguard.Checker
	Resolver netguard.Resolver
	Family   netguard.Family
	// Interval overrides the 1 s spacing of TCPing and stream probes. Zero in
	// production; tests set it to run a 60-sample stream in well under a second.
	Interval time.Duration
}

func (e Env) interval() time.Duration {
	if e.Interval > 0 {
		return e.Interval
	}
	return time.Second
}

// PingReplyTimeout is how long PING waits for each reply.
const PingReplyTimeout = 2 * time.Second

// echoer sends probe number seq and returns its RTT in ms, or core.Lost.
type echoer interface {
	echo(ctx context.Context, seq int, timeout time.Duration) float64
}

// runCount sends count probes interval apart without waiting for earlier
// answers, then waits for all of them. rtts[i] belongs to probe i+1. A panic
// on a probe goroutine is raised again here, after all of them finished.
//
// When ctx ends before all probes were sent, rtts holds only the probes that
// were sent: the ones never sent are not lost probes, and core.Stats counts
// Sent from len(rtts). A probe sent and still unanswered when ctx ends is a
// lost one.
func runCount(ctx context.Context, e echoer, count int, interval, timeout time.Duration) []float64 {
	rtts := make([]float64, count)
	var wg sync.WaitGroup
	var pan core.Panics
	start := time.Now()
	sent := count
	for i := 0; i < count; i++ {
		if i > 0 && !sleepUntil(ctx, start.Add(time.Duration(i)*interval)) {
			sent = i // probes 1..i went out; the probe goroutines still write into rtts, which stays as it is
			break
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			pan.Do(func() { rtts[i] = e.echo(ctx, i+1, timeout) })
		}(i)
	}
	wg.Wait()
	pan.Rethrow()
	return rtts[:sent]
}

// runStream sends one probe per interval for n intervals, waiting at most
// min(timeout, interval) for each, and emits one Sample per probe in order.
// It stops early when ctx is done and returns every sample taken (never nil):
// the final StreamResult carries them all, because progress frames are
// live-only.
func runStream(ctx context.Context, e echoer, n int, interval, timeout time.Duration, emit func(proto.Sample)) []proto.Sample {
	timeout = min(timeout, interval)
	samples := make([]proto.Sample, 0, n)
	start := time.Now()
	for seq := 1; seq <= n; seq++ {
		at := start.Add(time.Duration(seq-1) * interval)
		if !sleepUntil(ctx, at) {
			break
		}
		sent := time.Now()
		rtt := e.echo(ctx, seq, timeout)
		if ctx.Err() != nil {
			break
		}
		s := proto.Sample{Seq: seq, OffsetMs: core.Ms(sent.Sub(start)), RTTMs: rtt}
		samples = append(samples, s)
		emit(s)
	}
	return samples
}

// streamResult builds the final result of a stream kind. It is returned on
// every terminal status (ok, cancelled, timeout, failed), with Samples = []
// when nothing was measured (proto: StreamResult).
func streamResult(dst string, samples []proto.Sample) *proto.StreamResult {
	if samples == nil {
		samples = []proto.Sample{}
	}
	rtts := make([]float64, len(samples))
	for i, s := range samples {
		rtts[i] = s.RTTMs
	}
	return &proto.StreamResult{ResolvedIP: dst, Stats: core.Stats(rtts, false), Samples: samples}
}

// sleepUntil waits until t; it returns false if ctx ended first. When ctx is
// done and the timer is due as well, select picks either at random, so the
// timer's case looks at ctx again: a cancelled run must not send one more
// probe.
func sleepUntil(ctx context.Context, t time.Time) bool {
	d := time.Until(t)
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}
