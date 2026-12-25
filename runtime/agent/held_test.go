package agent_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/tasks"
)

// executor is the real measurement code as the runtime takes it.
type executor struct{ probe.Runner }

func (e executor) Run(ctx context.Context, t proto.Task, cfg proto.NodeConfig, emit tasks.Emit) proto.Result {
	return e.Runner.Run(ctx, t, cfg, probe.Emit(emit))
}

// holdingServer begins to answer every request and keeps the connection until
// release is called.
type holdingServer struct {
	addr string
	held atomic.Int32

	mu    sync.Mutex
	conns []net.Conn
}

func newHoldingServer(t *testing.T) *holdingServer {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &holdingServer{addr: ln.Addr().String()}
	t.Cleanup(func() { _ = ln.Close(); s.release() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				if _, err := http.ReadRequest(bufio.NewReader(c)); err != nil {
					_ = c.Close()
					return
				}
				_, _ = io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: x\r\n\r\n")
				s.mu.Lock()
				s.conns = append(s.conns, c)
				s.mu.Unlock()
				s.held.Add(1)
			}()
		}
	}()
	return s
}

func (s *holdingServer) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		_ = c.Close()
	}
	s.conns = nil
}

// Tasks end at their timeout, and the node goes on: with its heartbeat, with the
// next task and with an upgrade.
func TestTasksEndAndTheNodeGoesOn(t *testing.T) {
	const places = 16 // of a server node
	h := newHarness(t, fakegw.Options{})
	lo := netip.MustParseAddr("127.0.0.1")
	h.cfg.Caps = []proto.Capability{proto.CapIPv4}
	h.cfg.Runner = executor{probe.New(probe.Options{Caps: h.cfg.Caps,
		LocalNets:        func() (netguard.LocalNets, error) { return netguard.LocalNets{}, nil },
		WrapGuardForTest: func(c netguard.Checker) netguard.Checker { return netguardtest.Allow(c, lo) }})}
	h.cfg.DrainTimeout = 5 * time.Second
	h.start()
	s := h.session()
	srv := newHoldingServer(t)
	batch := func(name string) {
		want := srv.held.Load() + places
		for i := range places {
			_ = s.SendTask(newTask(fmt.Sprintf("%s%d", name, i), proto.KindHTTP, fmt.Sprintf(`{"url":"http://%s/","timeout_ms":1000}`, srv.addr)))
		}
		eventually(t, "every task to be at the server", func() bool { return srv.held.Load() >= want })
	}
	results := func(name string) (n int) {
		for i := range places {
			n += h.c.ResultCount(fmt.Sprintf("%s%d", name, i))
		}
		return n
	}
	beats := func() (n, running int) {
		for _, f := range s.Frames() {
			if f.Type == proto.TypeHeartbeat {
				hb, _ := proto.Payload[proto.Heartbeat](f)
				n, running = n+1, hb.RunningTasks
			}
		}
		return n, running
	}

	batch("held")
	n0, _ := beats()
	time.Sleep(5 * time.Second)
	n1, running := beats()
	t.Logf("5 s after %d tasks with a timeout of 1 s: %d results, %d heartbeats meanwhile, %d running", places, results("held"), n1-n0, running)
	if n1-n0 < 3 {
		t.Errorf("%d heartbeats in 5 s", n1-n0)
	}
	if got := results("held"); got != places || running != 0 {
		t.Errorf("%d results of %d, %d still running", got, places, running)
	}
	next := func(id string) proto.Ack {
		_ = s.SendTask(newTask(id, proto.KindTCPing, fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"count":1}`, netip.MustParseAddrPort(srv.addr).Port())))
		f, err := s.WaitFor(ctx10(t), proto.TypeAck, id)
		if err != nil {
			t.Fatal(err)
		}
		a, _ := proto.Payload[proto.Ack](f)
		return a
	}
	a := next("next")
	t.Logf("another task: accepted %v %s", a.Accepted, a.Code)
	if !a.Accepted {
		t.Errorf("another task was refused: %s", a.Code)
	}
	if _, err := s.WaitFor(ctx10(t), proto.TypeResult, "next"); err != nil { // its place is free again
		t.Fatal(err)
	}

	batch("upgrade")
	at := time.Now()
	up := h.offer("v2.0.0")
	if err := s.Send(proto.TypeUpgrade, up); err != nil {
		t.Fatal(err)
	}
	if err := h.wait(time.Minute); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart", err)
	}
	took := time.Since(at)
	t.Logf("an upgrade with %d such tasks running and a drain timeout of %v: restart after %v, %d results", places, h.cfg.DrainTimeout, took.Round(time.Millisecond), results("upgrade"))
	if took > h.cfg.DrainTimeout || results("upgrade") != places {
		t.Errorf("the upgrade waited %v, %d results of %d", took, results("upgrade"), places)
	}
}
