package pingprobe

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

type fakeEcho struct {
	mu   sync.Mutex
	rtt  map[int]float64 // seq → rtt; missing = lost
	seqs []int
}

func (f *fakeEcho) echo(_ context.Context, seq int, _ time.Duration) float64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seqs = append(f.seqs, seq)
	if r, ok := f.rtt[seq]; ok {
		return r
	}
	return core.Lost
}

func TestRunCountKeepsOrderAndLosses(t *testing.T) {
	f := &fakeEcho{rtt: map[int]float64{1: 10, 3: 30}}
	rtts := runCount(context.Background(), f, 4, 5*time.Millisecond, time.Second)
	want := []float64{10, core.Lost, 30, core.Lost}
	for i := range want {
		if rtts[i] != want[i] {
			t.Fatalf("rtts = %v, want %v", rtts, want)
		}
	}
}

// TestRunCountStopsOnCancel: the run's context ends at 30 ms, before probe 2
// is due at 100 ms, so only the first probe was sent; the three never sent are
// not in the result. It runs in a synctest bubble, where the deadline and the
// interval are on the bubble's clock and the run ends at exactly 30 ms. On the
// real clock a stall of the host past 100 ms brought both timers due together,
// and the interval's could win the select before the context's own timer had
// cancelled it: a 2nd probe went out.
func TestRunCountStopsOnCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		f := &fakeEcho{rtt: map[int]float64{1: 1, 2: 1, 3: 1, 4: 1}}
		start := time.Now()
		rtts := runCount(ctx, f, 4, 100*time.Millisecond, time.Second)
		if len(rtts) != 1 || rtts[0] != 1 || len(f.seqs) != 1 {
			t.Fatalf("rtts = %v, probes sent %v, want only the first probe sent", rtts, f.seqs)
		}
		if took := time.Since(start); took != 30*time.Millisecond {
			t.Fatalf("the run ended after %v, want 30ms (the deadline)", took)
		}
	})
}

// cancelAfter cancels the run once probe number at has been sent and has
// returned its (fake) answer, so the run ends between probe at and the next
// one without any sleeping in the test.
type cancelAfter struct {
	fakeEcho
	at     int
	cancel context.CancelFunc
}

func (c *cancelAfter) echo(ctx context.Context, seq int, timeout time.Duration) float64 {
	rtt := c.fakeEcho.echo(ctx, seq, timeout)
	if seq == c.at {
		c.cancel()
	}
	return rtt
}

// TestRunCountSentCountsOnlyProbesSent: a run cancelled after probe 2 of 5
// sent two probes, not five: the probes that were never sent are not "lost"
// (they would count in Stats.Sent, inflate the loss to 60 % and the traffic
// the task is charged for). A probe that was sent and got no answer before the
// cancel is still a loss.
func TestRunCountSentCountsOnlyProbesSent(t *testing.T) {
	for _, tc := range []struct {
		name         string
		at           int
		rtt          map[int]float64 // missing = lost
		wantReceived int
		wantLossPct  float64
	}{
		{"cancelled after the 2nd probe was answered", 2, map[int]float64{1: 1, 2: 2, 3: 3, 4: 4, 5: 5}, 2, 0},
		{"cancelled after the 1st probe", 1, map[int]float64{1: 1, 2: 2, 3: 3, 4: 4, 5: 5}, 1, 0},
		{"the 2nd probe was sent but not answered", 2, map[int]float64{1: 1}, 1, 50},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// In a synctest bubble: the probe goroutine that cancels is never
			// durably blocked, so the bubble's clock cannot reach probe at+1
			// before the cancel; on the real clock the cancel had 500 ms.
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				f := &cancelAfter{fakeEcho: fakeEcho{rtt: tc.rtt}, at: tc.at, cancel: cancel}
				start := time.Now()
				rtts := runCount(ctx, f, 5, 500*time.Millisecond, time.Second)
				st := core.Stats(rtts, true)
				if st.Sent != tc.at || len(st.RTTs) != tc.at || st.Received != tc.wantReceived || st.LossPct != tc.wantLossPct {
					t.Fatalf("rtts = %v → stats %+v, want sent %d, received %d, loss %v%%", rtts, st, tc.at, tc.wantReceived, tc.wantLossPct)
				}
				if len(f.seqs) != tc.at {
					t.Fatalf("probes sent = %v, want %d", f.seqs, tc.at)
				}
				// The run ends when probe at has answered, at (at-1)·500 ms.
				if took, want := time.Since(start), time.Duration(tc.at-1)*500*time.Millisecond; took != want {
					t.Fatalf("the run ended after %v, want %v", took, want)
				}
			})
		})
	}
}

// timeoutEcho records the timeout each probe was given.
type timeoutEcho struct {
	mu       sync.Mutex
	timeouts []time.Duration
}

func (e *timeoutEcho) echo(_ context.Context, _ int, timeout time.Duration) float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.timeouts = append(e.timeouts, timeout)
	return 1
}

// TestProbeTimeouts: a stream waits for each answer the smaller of its
// timeout and the interval, so an answer never holds up the next probe (PING
// and TCPing streams both: icmpEcho waits the timeout it is given, tcpEcho the
// same clamped to the task's deadline); a counted run gives every probe its
// whole timeout, the probes overlapping. That icmpEcho counts a reply not in
// within its timeout as lost, and that a late reply does not rewrite it, is
// covered by TestPingEchoTimeoutIsLost in agent/probe/pingprobe/reply_test.go;
// TCPing's connect timeout by TestTCPingConnectTimeoutIsLost. In a synctest
// bubble, so the 2 s interval takes no real time.
func TestProbeTimeouts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, c := range []struct {
			name              string
			stream            bool
			interval, timeout time.Duration
			want              time.Duration
		}{
			{"stream, interval shorter", true, 20 * time.Millisecond, time.Second, 20 * time.Millisecond},
			{"stream, interval longer", true, 2 * time.Second, time.Second, time.Second},
			{"count, interval shorter", false, 20 * time.Millisecond, time.Second, time.Second},
		} {
			e := &timeoutEcho{}
			if c.stream {
				runStream(context.Background(), e, 3, c.interval, c.timeout, func(proto.Sample) {})
			} else {
				runCount(context.Background(), e, 3, c.interval, c.timeout)
			}
			if len(e.timeouts) != 3 || e.timeouts[0] != c.want || e.timeouts[1] != c.want || e.timeouts[2] != c.want {
				t.Errorf("%s: probes got timeouts %v, want 3 × %v", c.name, e.timeouts, c.want)
			}
		}
	})
}

// TestSleepUntilNeverSaysTimeOnceCancelled: when ctx is cancelled and the
// timer is due as well, select picks either at random, and a sleepUntil that
// answers true then lets runCount send one more probe after the cancel (and
// count it in Sent). The context here is cancelled before every call, so the
// right answer is always false; the waits are a few hundred ns to a few µs,
// which puts the timer's expiry before or after the select that follows its
// creation. The test never sleeps and, on correct code, cannot fail whatever
// the machine's speed. On the old code it fails when some call finds both
// ready (about half of those calls), which the sweep makes near certain but,
// being a matter of nanoseconds, cannot force.
func TestSleepUntilNeverSaysTimeOnceCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 50000; i++ {
		at := time.Now().Add(time.Duration(i%100) * 50 * time.Nanosecond)
		if sleepUntil(ctx, at) {
			t.Fatalf("call %d: sleepUntil said the time came on a cancelled context", i)
		}
	}
}

type panicEcho struct{}

func (panicEcho) echo(context.Context, int, time.Duration) float64 { panic("echo boom") }

// TestRunCountRethrowsHelperPanic: a panic on a probe goroutine must not
// crash the agent; runCount raises it on the caller's goroutine, where the
// executor turns it into failed/internal.
func TestRunCountRethrowsHelperPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != "echo boom" {
			t.Fatalf("recovered %v, want the helper's panic", r)
		}
	}()
	runCount(context.Background(), panicEcho{}, 2, time.Millisecond, time.Second)
	t.Fatal("runCount returned normally")
}

func TestRunStreamEmitsEverySampleInOrder(t *testing.T) {
	f := &fakeEcho{rtt: map[int]float64{}}
	for i := 1; i <= 60; i++ {
		if i%10 != 0 {
			f.rtt[i] = float64(i)
		}
	}
	var got []proto.Sample
	kept := runStream(context.Background(), f, 60, 2*time.Millisecond, time.Second, func(s proto.Sample) { got = append(got, s) })
	if len(got) != 60 || len(kept) != 60 {
		t.Fatalf("emitted %d, kept %d, want 60", len(got), len(kept))
	}
	for i, s := range got {
		if s.Seq != i+1 {
			t.Fatalf("sample %d has seq %d", i, s.Seq)
		}
		if i > 0 && s.OffsetMs < got[i-1].OffsetMs {
			t.Fatalf("offsets not increasing at %d", i)
		}
		want := float64(s.Seq)
		if s.Seq%10 == 0 {
			want = core.Lost
		}
		if s.RTTMs != want {
			t.Fatalf("seq %d rtt %v, want %v", s.Seq, s.RTTMs, want)
		}
	}
}

// TestRunStreamStopsOnCancel: samples at 0, 20 and 40 ms; the context ends at
// 50 ms, before the 4th is due at 60 ms. In a synctest bubble that is exactly
// three samples; on the real clock the test only asked for some (a stall
// before the first sample left none).
func TestRunStreamStopsOnCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		f := &fakeEcho{rtt: map[int]float64{}}
		var got []proto.Sample
		kept := runStream(ctx, f, 60, 20*time.Millisecond, time.Second, func(s proto.Sample) { got = append(got, s) })
		if len(got) != 3 || len(kept) != 3 || len(f.seqs) != 3 {
			t.Fatalf("emitted %d samples (%d kept, probes %v); want 3, then stop", len(got), len(kept), f.seqs)
		}
		for i, s := range kept {
			if s != got[i] || s.Seq != i+1 || s.OffsetMs != core.Ms(time.Duration(i)*20*time.Millisecond) || s.RTTMs != core.Lost {
				t.Fatalf("sample %d = %+v (emitted %+v), want seq %d at %d ms, lost", i+1, s, got[i], i+1, 20*i)
			}
		}
		res := streamResult("127.0.0.1", kept)
		if len(res.Samples) != 3 || res.Stats.Sent != 3 || res.Stats.RTTs != nil {
			t.Fatalf("stream result = %+v", res)
		}
		if empty := streamResult("127.0.0.1", runStream(ctx, f, 60, time.Millisecond, time.Second, func(proto.Sample) {})); empty.Samples == nil || len(empty.Samples) != 0 {
			t.Fatal("Samples must be [] not nil (schema requires the array)")
		}
	})
}
