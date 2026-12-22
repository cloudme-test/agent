package probe

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// TestRunReportsTheReason: the executor puts core.Explain's reason into the
// result next to the unchanged code. A TCP listener that resets every
// connection once it has read the ClientHello stands in for SNI filtering.
func TestRunReportsTheReason(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			// The reset follows the ClientHello (a reset before the client wrote
			// it is connect_failed / conn_reset, core.InConnect): read its record.
			hdr := make([]byte, 5)
			if _, err := io.ReadFull(c, hdr); err == nil {
				_, _ = io.CopyN(io.Discard, c, int64(hdr[3])<<8|int64(hdr[4]))
			}
			_ = c.(*net.TCPConn).SetLinger(0)
			c.Close()
		}
	}()
	e := loExec()
	tk := task(proto.KindHTTP, fmt.Sprintf(`{"url":"https://%s/"}`, ln.Addr()))
	res := e.Run(context.Background(), tk, cfg, nil)
	if res.Status != proto.StatusFailed || res.Code != proto.CodeHTTPFailed || res.Reason != proto.ReasonTLSReset {
		t.Fatalf("result %+v, want failed/http_failed/tls_reset", res)
	}
	valid(t, "result.json", res)

	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	res = e.Run(context.Background(), task(proto.KindTCPing, fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"count":1}`, port)), cfg, nil)
	if res.Status != proto.StatusFailed || res.Code != proto.CodeConnectRefused || res.Reason != proto.ReasonConnectRefused {
		t.Fatalf("tcping: %+v", res)
	}
}

func TestFinishReason(t *testing.T) {
	httpTask := task(proto.KindHTTP, `{}`)
	reset := core.InPhase(core.PhaseTLS, &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)})
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancel2 := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel2()
	<-expired.Done()
	cases := []struct {
		name   string
		ctx    context.Context
		err    error
		status proto.Status
		code   proto.ErrorCode
		reason proto.FailReason
	}{
		{"reset in TLS", context.Background(), reset, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonTLSReset},
		{"cancelled", ended, reset, proto.StatusCancelled, "", ""},
		{"deadline in TLS", expired, reset, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonTLSTimeout},
		{"deadline, nil error", expired, nil, proto.StatusTimeout, proto.CodeTimeout, ""},
		{"blocked", context.Background(), &netguard.BlockedError{IP: lo, Reason: netguard.ReasonLoopback}, proto.StatusFailed, proto.CodeBlockedByPolicy, ""},
		{"ok", context.Background(), nil, proto.StatusOK, "", ""},
	}
	for _, c := range cases {
		r := finish(c.ctx, httpTask, base(httpTask), nil, c.err)
		if r.Status != c.status || r.Code != c.code || r.Reason != c.reason {
			t.Errorf("%s: %s/%s/%q, want %s/%s/%q", c.name, r.Status, r.Code, r.Reason, c.status, c.code, c.reason)
		}
	}
}
