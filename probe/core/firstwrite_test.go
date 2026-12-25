package core

import (
	"context"
	"errors"
	"net"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

// A reset in the connect phase is connect_failed / conn_reset, a reset in the
// TLS phase stays tls_reset, and other errors keep their meaning.
func TestInConnect(t *testing.T) {
	reset := &net.OpError{Op: "write", Net: "tcp", Err: os.NewSyscallError("write", syscall.ECONNRESET)}
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	for _, c := range []struct {
		name   string
		err    error
		code   proto.ErrorCode
		reason proto.FailReason
	}{
		{"reset before anything was written", InConnect(reset), proto.CodeConnectFailed, proto.ReasonConnReset},
		{"reset of the dial", InConnect(&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNRESET}), proto.CodeConnectFailed, proto.ReasonConnReset},
		{"refused", InConnect(refused), proto.CodeConnectRefused, proto.ReasonConnectRefused},
		{"reset in the handshake", InConnect(InPhase(PhaseTLS, reset)), proto.CodeHTTPFailed, proto.ReasonTLSReset},
	} {
		st, code, reason := Explain(context.Background(), c.err, proto.CodeHTTPFailed)
		if st != proto.StatusFailed || code != c.code || reason != c.reason {
			t.Errorf("%s: %s/%s/%q, want failed/%s/%q", c.name, st, code, reason, c.code, c.reason)
		}
		if !errors.Is(c.err, syscall.ECONNRESET) && c.name != "refused" {
			t.Errorf("%s: the reset is no longer visible: %v", c.name, c.err)
		}
	}
	if InConnect(nil) != nil {
		t.Error("nil is not nil")
	}
}

type countWrites struct {
	net.Conn
	n   int
	err error
}

func (c *countWrites) Write(b []byte) (int, error) { return c.n, c.err }

// The callback runs once, after the first Write that handed bytes over; a
// Write that wrote nothing (a reset socket) does not count.
func TestOnFirstWrite(t *testing.T) {
	inner := &countWrites{err: syscall.ECONNRESET}
	calls := 0
	c := OnFirstWrite(inner, func() { calls++ })
	if _, err := c.Write([]byte("x")); !errors.Is(err, syscall.ECONNRESET) || calls != 0 {
		t.Fatalf("failed write: %v, %d calls", err, calls)
	}
	inner.n, inner.err = 1, nil
	c.Write([]byte("x"))
	c.Write([]byte("x"))
	if calls != 1 {
		t.Fatalf("%d calls, want 1", calls)
	}
}

// A connection tied to a context is closed when it ends, under a reader too,
// and one that was closed before lets go of the context.
func TestEndWith(t *testing.T) {
	near, far := net.Pipe()
	defer far.Close()
	ctx, cancel := context.WithCancel(context.Background())
	c := EndWith(ctx, near)
	done := make(chan error, 1)
	go func() { _, err := c.Read(make([]byte, 1)); done <- err }()
	time.AfterFunc(20*time.Millisecond, cancel)
	select {
	case err := <-done:
		if err == nil {
			t.Error("the read succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the reader still waits")
	}
	closed := &closeCounter{}
	ctx, cancel = context.WithCancel(context.Background())
	_ = EndWith(ctx, closed).Close()
	cancel()
	time.Sleep(20 * time.Millisecond)
	if n := closed.n.Load(); n != 1 {
		t.Errorf("closed %d times", n)
	}
}

type closeCounter struct {
	net.Conn
	n atomic.Int32
}

func (c *closeCounter) Close() error { c.n.Add(1); return nil }
