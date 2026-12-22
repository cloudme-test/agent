package dnsprobe

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

func TestPollution(t *testing.T) {
	forged := startDNS(t, "127.0.0.1:0", answerWith(t, map[string]string{"A": "243.185.187.39"}))
	e := env(t, loAddr)
	e.Port = forged.addr.Port()
	res, err := Pollution(context.Background(), e, proto.PollutionParams{ProbeIP: "127.0.0.1", Name: "www.example.com", Type: "A"})
	if err != nil || !res.GotAnswer || len(res.Answers) != 1 || res.Answers[0].Data != "243.185.187.39" {
		t.Fatalf("forged answer: %+v, %v", res, err)
	}
	valid(t, "result-pollution.json", res)

	silent := startDNS(t, "127.0.0.1:0", func(dns.ResponseWriter, *dns.Msg) {})
	e.Port = silent.addr.Port()
	res, err = Pollution(context.Background(), e, proto.PollutionParams{ProbeIP: "127.0.0.1", Name: "www.example.com", Type: "A"})
	if err != nil || res.GotAnswer || res.TimeMs < 250 {
		t.Fatalf("silence: %+v, %v", res, err)
	}

	pc, _ := net.ListenPacket("udp", "127.0.0.1:0")
	e.Port = netip.MustParseAddrPort(pc.LocalAddr().String()).Port()
	pc.Close() // closed port: ICMP port unreachable, i.e. no answer
	res, err = Pollution(context.Background(), e, proto.PollutionParams{ProbeIP: "127.0.0.1", Name: "www.example.com", Type: "A"})
	if err != nil || res.GotAnswer {
		t.Fatalf("closed port: %+v, %v", res, err)
	}

	real := Env{Guard: netguardtest.Guard(t, netguard.LocalNets{})}
	if _, err := Pollution(context.Background(), real, proto.PollutionParams{ProbeIP: "10.0.0.1", Name: "www.example.com", Type: "A"}); !netguard.IsBlocked(err) {
		t.Fatalf("private probe IP: %v, want blocked", err)
	}
}

// TestPollutionBlockedAtDialIsNotNoAnswer: the pre-check passes but the
// dialer's re-check refuses the address. That is failed/blocked_by_policy,
// never "no answer", which would be an ok result saying the path is clean for
// an address that was never probed.
func TestPollutionBlockedAtDialIsNotNoAnswer(t *testing.T) {
	silent := startDNS(t, "127.0.0.1:0", func(dns.ResponseWriter, *dns.Msg) {})
	g := newBudgetGuard(t, 1) // the pre-check passes, the dial's re-check does not
	e := Env{Guard: g, Port: silent.addr.Port(), PollutionWait: 2 * time.Second}
	start := time.Now()
	res, err := Pollution(context.Background(), e, proto.PollutionParams{ProbeIP: "127.0.0.1", Name: "www.example.com", Type: "A"})
	wantBlockedPolicy(t, err)
	if res != nil {
		t.Errorf("result %+v with a block", res)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v; a block must end the probe at once, not after the wait", d)
	}
	if n := silent.queries.Load(); n != 0 {
		t.Errorf("server saw %d queries, want 0", n)
	}
}

// TestPollutionTruncatedAnswerCounts: a forged reply with the TC bit is still
// an answer, and the probe must not follow it to TCP (the address has no DNS
// service; the follow-up would be refused and turn the finding into an error).
func TestPollutionTruncatedAnswerCounts(t *testing.T) {
	trunc := startDNS(t, "127.0.0.1:0", func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		m.Truncated = true
		w.WriteMsg(m)
	})
	e := env(t, loAddr)
	e.Port = trunc.addr.Port()
	res, err := Pollution(context.Background(), e, proto.PollutionParams{ProbeIP: "127.0.0.1", Name: "www.example.com", Type: "A"})
	if err != nil || !res.GotAnswer {
		t.Fatalf("truncated forged answer: %+v, %v", res, err)
	}
	valid(t, "result-pollution.json", res)
	if n := trunc.queries.Load(); n != 1 {
		t.Fatalf("server saw %d queries, want 1 (no TCP follow-up)", n)
	}
}

func TestPollutionInvalidParamsFailNotRejected(t *testing.T) {
	e := env(t, loAddr)
	for name, p := range map[string]proto.PollutionParams{
		"probe ip": {ProbeIP: "not-an-ip", Name: "www.example.com", Type: "A"},
		"type":     {ProbeIP: "127.0.0.1", Name: "www.example.com", Type: "BOGUS"},
	} {
		res, err := Pollution(context.Background(), e, p)
		var f *core.Failure
		if !errors.As(err, &f) || f.Status != proto.StatusFailed || f.Code != proto.CodeInvalidParams || res != nil {
			t.Errorf("%s: %+v, %v, want failed/invalid_params", name, res, err)
		}
	}
}

func TestPollutionCancelled(t *testing.T) {
	silent := startDNS(t, "127.0.0.1:0", func(dns.ResponseWriter, *dns.Msg) {})
	e := env(t, loAddr)
	e.Port = silent.addr.Port()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Pollution(ctx, e, proto.PollutionParams{ProbeIP: "127.0.0.1", Name: "www.example.com", Type: "A"})
	if st, _ := core.Classify(ctx, err, proto.CodeDNSFailed); !errors.Is(err, context.Canceled) || st != proto.StatusCancelled {
		t.Fatalf("cancelled probe: err = %v (%s), want cancelled", err, st)
	}
}

// TestPollutionCancelDuringWaitReturnsAtOnce: a task cancelled while the probe
// listens for a forged answer ends at once, not when the 3 s wait is over
// (miekg/dns only obeys the context's deadline, so the probe has to close its
// socket at the cancel).
func TestPollutionCancelDuringWaitReturnsAtOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h, cancelledAt := cancelOnQuery(cancel)
	silent := startDNS(t, "127.0.0.1:0", h)
	e := env(t, loAddr)
	e.Port = silent.addr.Port()
	e.PollutionWait = 3 * time.Second
	res, err := Pollution(ctx, e, proto.PollutionParams{ProbeIP: "127.0.0.1", Name: "www.example.com", Type: "A"})
	returned := time.Now()
	wantReturnedAtOnce(t, cancelledAt, returned)
	if st, _ := core.Classify(ctx, err, proto.CodeDNSFailed); !errors.Is(err, context.Canceled) || st != proto.StatusCancelled || res == nil || res.GotAnswer {
		t.Errorf("cancelled during the wait: %+v, %v (%s), want the cancellation and no answer", res, err, st)
	}
}
