package session_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/coder/websocket"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/session"
)

// The node's side of parking (proto.Park): a gateway may hold the handshake of
// an agent that declared handshake_park, before the challenge or after the auth
// (then a second challenge follows). These tests shorten the grace to 300 ms,
// the per-connection cap to 4 s and the wait for the welcome after a parked
// challenge to 2 s.
func shortPark(t *testing.T) {
	t.Helper()
	t.Cleanup(session.SetParkTimes(300*time.Millisecond, 4*time.Second, 2*time.Second))
}

// rawHello reads the hello of a raw gateway script.
func rawHello(ctx context.Context, conn *websocket.Conn) (proto.Hello, error) {
	_, b, err := conn.Read(ctx)
	if err != nil {
		return proto.Hello{}, err
	}
	f, err := proto.Decode(b)
	if err != nil {
		return proto.Hello{}, err
	}
	return proto.Payload[proto.Hello](f)
}

// rawFrame reads one frame of the agent.
func rawFrame(ctx context.Context, conn *websocket.Conn) (proto.Frame, error) {
	_, b, err := conn.Read(ctx)
	if err != nil {
		return proto.Frame{}, err
	}
	return proto.Decode(b)
}

func nonceN(n int) string { return "1800000000123.gx.Zm9v" + string(rune('a'+n)) }

func challengeAt(ms int64, n int) proto.Challenge {
	return proto.Challenge{Nonce: nonceN(n), ServerTimeMs: ms}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// The hello declares handshake_park only with a park budget left, and a
// gateway that parks before the challenge gets the handshake held: the
// challenge 2 s later still leads to the welcome, and the park time is reported.
func TestParkBeforeChallenge(t *testing.T) {
	shortPark(t)
	features := make(chan []string, 1)
	cfg := rawGateway(t, func(ctx context.Context, conn *websocket.Conn) {
		h, err := rawHello(ctx, conn)
		if err != nil {
			return
		}
		features <- h.Features
		_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 3000})
		sleepCtx(ctx, time.Second)
		_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 2000}) // keep-alive
		sleepCtx(ctx, time.Second)
		_ = writeFrame(ctx, conn, proto.TypeChallenge, challengeAt(time.Now().UnixMilli(), 0))
		if _, err := rawFrame(ctx, conn); err != nil {
			return
		}
		_ = writeFrame(ctx, conn, proto.TypeWelcome, proto.Welcome{SessionID: "s1", GatewayID: "gx"})
		<-ctx.Done()
	})
	cfg.HandshakeTimeout = 1500 * time.Millisecond // shorter than the park: only the park lets it wait
	cfg.ParkBudget = 25 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	r := cfg.Handler.(*rec)
	go func() {
		eventually(t, "welcome", func() bool { return r.snapshot(func(r *rec) bool { return r.s != nil }) })
		cancel()
	}()
	res, err := session.Run(ctx, cfg)
	if !res.Welcomed {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if res.Parked < 1800*time.Millisecond || res.Parked > 3*time.Second {
		t.Fatalf("parked %v, want about 2 s", res.Parked)
	}
	if got := <-features; !slices.Equal(got, []string{proto.FeatureHandshakePark}) {
		t.Fatalf("hello features %q", got)
	}
}

// Without a park budget nothing is declared, and a park is a protocol error.
func TestParkNotDeclared(t *testing.T) {
	features := make(chan []string, 1)
	cfg := rawGateway(t, func(ctx context.Context, conn *websocket.Conn) {
		h, err := rawHello(ctx, conn)
		if err != nil {
			return
		}
		features <- h.Features
		_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 3000})
		<-ctx.Done()
	})
	res, err := session.Run(context.Background(), cfg)
	var re *session.RemoteError
	if err == nil || res.Welcomed || errors.As(err, &re) {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if got := <-features; len(got) != 0 {
		t.Fatalf("features %q without a park budget", got)
	}
}

// After the auth a park, then a second challenge: the agent signs the new
// nonce with an auth of seq 3 and takes the clock of the second challenge.
func TestParkAfterAuthSecondChallenge(t *testing.T) {
	shortPark(t)
	type authSeen struct {
		seq   uint64
		nonce string
	}
	auths := make(chan authSeen, 2)
	seconds := make(chan int64, 1)
	cfg := rawGateway(t, func(ctx context.Context, conn *websocket.Conn) {
		if _, err := rawHello(ctx, conn); err != nil {
			return
		}
		_ = writeFrame(ctx, conn, proto.TypeChallenge, challengeAt(time.Now().Add(-time.Hour).UnixMilli(), 0))
		f, err := rawFrame(ctx, conn)
		if err != nil {
			return
		}
		a, _ := proto.Payload[proto.Auth](f)
		auths <- authSeen{f.Seq, a.Nonce}
		_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 4000})
		sleepCtx(ctx, 1500*time.Millisecond)
		second := time.Now().UnixMilli()
		seconds <- second
		_ = writeFrame(ctx, conn, proto.TypeChallenge, challengeAt(second, 1))
		if f, err = rawFrame(ctx, conn); err != nil {
			return
		}
		a, _ = proto.Payload[proto.Auth](f)
		auths <- authSeen{f.Seq, a.Nonce}
		_ = writeFrame(ctx, conn, proto.TypeWelcome, proto.Welcome{SessionID: "s1", GatewayID: "gx"})
		<-ctx.Done()
	})
	cfg.ParkBudget = 25 * time.Second
	r := cfg.Handler.(*rec)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		eventually(t, "welcome", func() bool { return r.snapshot(func(r *rec) bool { return r.s != nil }) })
		cancel()
	}()
	res, err := session.Run(ctx, cfg)
	if !res.Welcomed {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	first, again := <-auths, <-auths
	if first.seq != 2 || first.nonce != nonceN(0) || again.seq != 3 || again.nonce != nonceN(1) {
		t.Fatalf("auths %+v, %+v", first, again)
	}
	if res.Parked < 1300*time.Millisecond {
		t.Fatalf("parked %v", res.Parked)
	}
	second := <-seconds
	if got := r.snapshot(func(r *rec) bool { return r.clk.ServerTimeMs == second }); !got {
		t.Fatal("the welcome's clock is not the second challenge's")
	}
}

// A keep-alive park can only bring the deadline closer; without a challenge
// the handshake ends at the last park's max_ms plus the grace.
func TestParkKeepAliveShortens(t *testing.T) {
	shortPark(t)
	cfg := rawGateway(t, func(ctx context.Context, conn *websocket.Conn) {
		if _, err := rawHello(ctx, conn); err != nil {
			return
		}
		_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 20000})
		sleepCtx(ctx, 500*time.Millisecond)
		_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 1000})
		<-ctx.Done()
	})
	cfg.ParkBudget = 25 * time.Second
	start := time.Now()
	res, err := session.Run(context.Background(), cfg)
	if err == nil || res.Welcomed {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	// 0.5 s + 1 s + 0.3 s grace; the first park alone would allow the 4 s cap.
	if d := time.Since(start); d < 1500*time.Millisecond || d > 3*time.Second {
		t.Fatalf("Run took %v, want about 1.8 s", d)
	}
	if res.Parked < 1500*time.Millisecond {
		t.Fatalf("parked %v not reported on failure", res.Parked)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v is not a deadline", err)
	}
}

// The park deadline never passes the connection's cap (4 s here, plus the
// grace) nor what is left of the round's budget.
func TestParkCaps(t *testing.T) {
	shortPark(t)
	for name, c := range map[string]struct {
		budget   time.Duration
		min, max time.Duration
	}{
		"connection cap": {25 * time.Second, 4 * time.Second, 6 * time.Second},
		"round budget":   {time.Second, 900 * time.Millisecond, 2500 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := rawGateway(t, func(ctx context.Context, conn *websocket.Conn) {
				if _, err := rawHello(ctx, conn); err != nil {
					return
				}
				_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 20000})
				<-ctx.Done()
			})
			cfg.ParkBudget = c.budget
			start := time.Now()
			if res, err := session.Run(context.Background(), cfg); err == nil || res.Welcomed {
				t.Fatalf("Run = %+v, %v", res, err)
			}
			if d := time.Since(start); d < c.min || d > c.max {
				t.Fatalf("Run took %v, want %v to %v", d, c.min, c.max)
			}
		})
	}
}

// Only a connection that was parked gets the wait for the welcome restarted
// by a challenge (2 s here); otherwise the one handshake deadline stands, as
// with a gateway before v1.5.
func TestParkRestartsWelcomeWaitOnlyWhenParked(t *testing.T) {
	shortPark(t)
	run := func(park bool) (time.Duration, error) {
		cfg := rawGateway(t, func(ctx context.Context, conn *websocket.Conn) {
			if _, err := rawHello(ctx, conn); err != nil {
				return
			}
			if park {
				_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 1000})
				sleepCtx(ctx, 800*time.Millisecond)
			}
			_ = writeFrame(ctx, conn, proto.TypeChallenge, challengeAt(time.Now().UnixMilli(), 0))
			_, _ = rawFrame(ctx, conn)
			<-ctx.Done() // no welcome
		})
		cfg.HandshakeTimeout = 1200 * time.Millisecond
		cfg.ParkBudget = 25 * time.Second
		start := time.Now()
		_, err := session.Run(context.Background(), cfg)
		return time.Since(start), err
	}
	if d, err := run(false); err == nil || d > time.Second*2 {
		t.Fatalf("unparked: %v after %v, want the 1.2 s handshake deadline", err, d)
	}
	if d, err := run(true); err == nil || d < 2500*time.Millisecond || d > 4*time.Second {
		t.Fatalf("parked: %v after %v, want 0.8 s + 2 s", err, d)
	}
}

// A gateway before v1.5 never parks: with a park budget the agent waits
// exactly as long as without (the 5 s of an unreachable candidate included).
func TestOldGatewayTimesUnchanged(t *testing.T) {
	for _, hs := range []time.Duration{300 * time.Millisecond, 5 * time.Second} {
		cfg := rawGateway(t, func(ctx context.Context, conn *websocket.Conn) {
			_, _, _ = conn.Read(ctx)
			<-ctx.Done()
		})
		cfg.HandshakeTimeout, cfg.ParkBudget = hs, 25*time.Second
		start := time.Now()
		if res, err := session.Run(context.Background(), cfg); err == nil || res.Welcomed || res.Parked != 0 {
			t.Fatalf("Run = %+v, %v", res, err)
		}
		if d := time.Since(start); d < hs-50*time.Millisecond || d > hs+2*time.Second {
			t.Fatalf("Run took %v, want %v", d, hs)
		}
	}
}

// The protocol errors of proto.Park end the handshake (not remote errors).
func TestParkProtocolErrors(t *testing.T) {
	shortPark(t)
	now := func() int64 { return time.Now().UnixMilli() }
	auth := func(ctx context.Context, conn *websocket.Conn) bool {
		_ = writeFrame(ctx, conn, proto.TypeChallenge, challengeAt(now(), 0))
		_, err := rawFrame(ctx, conn)
		return err == nil
	}
	for name, script := range map[string]func(ctx context.Context, conn *websocket.Conn){
		"park below the minimum": func(ctx context.Context, conn *websocket.Conn) {
			_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: proto.MinParkMs - 1})
		},
		"park without max_ms": func(ctx context.Context, conn *websocket.Conn) {
			_ = writeFrame(ctx, conn, proto.TypePark, struct{}{})
		},
		"park budget growing": func(ctx context.Context, conn *websocket.Conn) {
			_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 3000})
			_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 3001})
		},
		"park after the second challenge": func(ctx context.Context, conn *websocket.Conn) {
			if auth(ctx, conn) {
				_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 3000})
				_ = writeFrame(ctx, conn, proto.TypeChallenge, challengeAt(now(), 1))
				_, _ = rawFrame(ctx, conn)
				_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 2000})
			}
		},
		"challenge after the auth without a park": func(ctx context.Context, conn *websocket.Conn) {
			if auth(ctx, conn) {
				_ = writeFrame(ctx, conn, proto.TypeChallenge, challengeAt(now(), 1))
			}
		},
		"a second challenge twice": func(ctx context.Context, conn *websocket.Conn) {
			if auth(ctx, conn) {
				_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 3000})
				_ = writeFrame(ctx, conn, proto.TypeChallenge, challengeAt(now(), 1))
				_, _ = rawFrame(ctx, conn)
				_ = writeFrame(ctx, conn, proto.TypeChallenge, challengeAt(now(), 2))
			}
		},
		"welcome after a park after the auth": func(ctx context.Context, conn *websocket.Conn) {
			if auth(ctx, conn) {
				_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 3000})
				_ = writeFrame(ctx, conn, proto.TypeWelcome, proto.Welcome{SessionID: "s1", GatewayID: "gx"})
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := rawGateway(t, func(ctx context.Context, conn *websocket.Conn) {
				if _, err := rawHello(ctx, conn); err != nil {
					return
				}
				script(ctx, conn)
				<-ctx.Done()
			})
			cfg.ParkBudget = 25 * time.Second
			start := time.Now()
			res, err := session.Run(context.Background(), cfg)
			var re *session.RemoteError
			if err == nil || res.Welcomed || errors.As(err, &re) || errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Run = %+v, %v", res, err)
			}
			if d := time.Since(start); d > 2*time.Second {
				t.Fatalf("the protocol error took %v: it must end the handshake at once", d)
			}
		})
	}
}

// fakegw plays a gateway that parks after the auth and sends a second
// challenge; the session reaches the welcome on the same connection and the
// gateway saw the feature declared.
func TestFakegwParkAfterAuth(t *testing.T) {
	shortPark(t)
	c, cfg, r := setup(t, fakegw.Options{}, true)
	g := c.Gateway("fallback")
	g.SetPark(fakegw.ParkScript{After: []fakegw.ParkStep{
		{Type: proto.TypePark, Payload: proto.Park{MaxMs: 3000}, Wait: time.Second},
		{Type: proto.TypeChallenge},
	}})
	cfg.ParkBudget = 25 * time.Second
	_, done, stop := startRun(t, c, cfg) // returns once the fake welcomed the session
	if !r.snapshot(func(r *rec) bool { return r.s != nil }) {
		eventually(t, "welcome", func() bool { return r.snapshot(func(r *rec) bool { return r.s != nil }) })
	}
	stop()
	end := waitEnd(t, done)
	if !end.res.Welcomed || end.res.Parked < 900*time.Millisecond {
		t.Fatalf("Run = %+v, %v", end.res, end.err)
	}
	if f := g.Features(); len(f) != 1 || !slices.Equal(f[0], []string{proto.FeatureHandshakePark}) {
		t.Fatalf("features %q", f)
	}
	if v := c.Violations(); len(v) != 0 {
		t.Fatalf("violations: %v", v)
	}
}

// Both parks on one connection (the gateway side's reading, v15-be-park): a
// park before the challenge, then, after the auth, a second park with a budget
// no larger than the last one, a second challenge, an auth of seq 3 and the
// welcome. The parking of both phases is reported, the gap between them is not.
func TestParkBeforeAndAfterAuth(t *testing.T) {
	shortPark(t)
	seqs := make(chan uint64, 2)
	cfg := rawGateway(t, func(ctx context.Context, conn *websocket.Conn) {
		if _, err := rawHello(ctx, conn); err != nil {
			return
		}
		_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 3000})
		sleepCtx(ctx, time.Second)
		_ = writeFrame(ctx, conn, proto.TypeChallenge, challengeAt(time.Now().UnixMilli(), 0))
		f, err := rawFrame(ctx, conn)
		if err != nil {
			return
		}
		seqs <- f.Seq
		sleepCtx(ctx, 500*time.Millisecond) // the first Online: not parking
		_ = writeFrame(ctx, conn, proto.TypePark, proto.Park{MaxMs: 2000})
		sleepCtx(ctx, time.Second)
		_ = writeFrame(ctx, conn, proto.TypeChallenge, challengeAt(time.Now().UnixMilli(), 1))
		if f, err = rawFrame(ctx, conn); err != nil {
			return
		}
		seqs <- f.Seq
		_ = writeFrame(ctx, conn, proto.TypeWelcome, proto.Welcome{SessionID: "s1", GatewayID: "gx"})
		<-ctx.Done()
	})
	cfg.ParkBudget = 25 * time.Second
	r := cfg.Handler.(*rec)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		eventually(t, "welcome", func() bool { return r.snapshot(func(r *rec) bool { return r.s != nil }) })
		cancel()
	}()
	res, err := session.Run(ctx, cfg)
	if !res.Welcomed {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if a, b := <-seqs, <-seqs; a != 2 || b != 3 {
		t.Fatalf("auth seqs %d, %d", a, b)
	}
	if res.Parked < 1800*time.Millisecond || res.Parked > 2400*time.Millisecond {
		t.Fatalf("parked %v, want about 2 s (1 s + 1 s, not the 0.5 s between)", res.Parked)
	}
}
