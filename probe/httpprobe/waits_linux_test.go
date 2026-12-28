package httpprobe

import (
	"net"
	"os"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// Nothing answers a connection attempt: it ends after its own wait.
func TestNoConnectionEndsEarly(t *testing.T) {
	ap := silentAddr(t)
	w := core.Waits{Connect: 400 * time.Millisecond, Answer: long, Handshake: long, Body: long}
	for _, scheme := range []string{"http", "https"} {
		res, took, st, code, why, err := paced(t, t.Context(), testEnv(t, nil, nil), params(scheme+"://"+ap+"/"), w)
		wantReason(t, scheme, st, code, why, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonConnectTimeout)
		within(t, scheme, took, 400*time.Millisecond, 4*time.Second)
		if res == nil || res.RemoteIP != "127.0.0.1" {
			t.Errorf("%s: %+v", scheme, res)
		}
		if msg := core.SafeMessage(err); msg != "no connection within 400ms" {
			t.Errorf("%s: %q", scheme, msg)
		}
	}
}

// silentAddr is a loopback address whose SYNs get no answer: a listener without a
// backlog, whose queue holds a connection already. Linux drops the SYN then.
func silentAddr(t *testing.T) string {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(fd), "silent listener")
	defer f.Close()
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Listen(fd, 0); err != nil {
		t.Fatal(err)
	}
	ln, err := net.FileListener(f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	addr := ln.Addr().String()
	if c, err := net.DialTimeout("tcp4", addr, 2*time.Second); err == nil { // it fills the queue
		t.Cleanup(func() { c.Close() })
	}
	if c, err := net.DialTimeout("tcp4", addr, 200*time.Millisecond); err == nil {
		c.Close()
		t.Fatal("the full listener answers")
	}
	return addr
}
