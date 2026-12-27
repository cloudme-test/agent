package core

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/proto"
)

func opErr(op string, errno syscall.Errno) error {
	return &net.OpError{Op: op, Net: "tcp", Err: os.NewSyscallError(op, errno)}
}

// TestExplain: Explain's status and code are always Classify's; the reason
// follows the error and the phase marked on it.
func TestExplain(t *testing.T) {
	bg := context.Background()
	cancelled, cancel := context.WithCancel(bg)
	cancel()
	expired, cancel2 := context.WithDeadline(bg, time.Now().Add(-time.Second))
	defer cancel2()
	blocked := &netguard.BlockedError{IP: netip.MustParseAddr("10.0.0.1"), Reason: netguard.ReasonPrivate}
	reset := &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}
	cases := []struct {
		name     string
		ctx      context.Context
		err      error
		fallback proto.ErrorCode
		status   proto.Status
		code     proto.ErrorCode
		reason   proto.FailReason
	}{
		// What the user ended, or what is not about the network, has no reason.
		{"cancelled", cancelled, InPhase(PhaseTLS, reset), proto.CodeHTTPFailed, proto.StatusCancelled, "", ""},
		{"blocked", bg, InPhase(PhaseConnect, fmt.Errorf("dial: %w", blocked)), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeBlockedByPolicy, ""},
		{"blocked failure", bg, Fail(proto.StatusFailed, proto.CodeBlockedByPolicy, InPhase(PhaseTLS, reset)), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeBlockedByPolicy, ""},
		{"invalid params", bg, Fail(proto.StatusFailed, proto.CodeInvalidParams, opErr("dial", syscall.ECONNREFUSED)), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeInvalidParams, ""},
		{"internal", bg, InPhase(PhaseHTTP, reset), proto.CodeInternal, proto.StatusFailed, proto.CodeInternal, ""},
		{"unsupported", bg, Fail(proto.StatusFailed, proto.CodeUnsupported, io.EOF), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeUnsupported, ""},

		// The task's deadline cuts the phase in progress.
		{"deadline in DNS", expired, InPhase(PhaseDNS, context.DeadlineExceeded), proto.CodeHTTPFailed, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonDNSTimeout},
		{"deadline in resolve", expired, &netguard.ResolveError{Host: "x", Err: &net.DNSError{Err: "i/o timeout", IsTimeout: true}}, proto.CodeHTTPFailed, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonDNSTimeout},
		{"deadline in connect", expired, InPhase(PhaseConnect, errors.New("x")), proto.CodeHTTPFailed, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonConnectTimeout},
		{"deadline in TLS", expired, InPhase(PhaseTLS, context.DeadlineExceeded), proto.CodeHTTPFailed, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonTLSTimeout},
		{"deadline in HTTP", expired, Fail(proto.StatusFailed, proto.CodeHTTPFailed, InPhase(PhaseHTTP, context.DeadlineExceeded)), proto.CodeHTTPFailed, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonHTTPTimeout},
		{"deadline, no phase", expired, context.DeadlineExceeded, proto.CodeHTTPFailed, proto.StatusTimeout, proto.CodeTimeout, ""},
		{"deadline beats a failure's reason", expired, Fail(proto.StatusFailed, proto.CodeConnectRefused, errors.New("x")).Because(proto.ReasonConnectRefused), proto.CodeInternal, proto.StatusTimeout, proto.CodeTimeout, ""},

		// A reason the probe knew.
		{"failure reason", bg, Failf(proto.StatusFailed, proto.CodeTimeout, "no TCP handshake").Because(proto.ReasonHostUnreachable), proto.CodeInternal, proto.StatusFailed, proto.CodeTimeout, proto.ReasonHostUnreachable},
		{"failure without reason", bg, Fail(proto.StatusFailed, proto.CodeHTTPFailed, InPhase(PhaseTLS, reset)).WithoutReason(), proto.CodeInternal, proto.StatusFailed, proto.CodeHTTPFailed, ""},
		{"failure derives", bg, Fail(proto.StatusFailed, proto.CodeHTTPFailed, InPhase(PhaseHTTP, fmt.Errorf("read body: %w", reset))), proto.CodeInternal, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonConnReset},

		// DNS.
		{"no address", bg, &netguard.ResolveError{Host: "x", Err: netguard.ErrNoAddress}, proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonDNSNoAddress},
		{"not found", bg, &netguard.ResolveError{Host: "x", Err: &net.DNSError{Err: "no such host", IsNotFound: true}}, proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonDNSNotFound},
		{"dns timeout", bg, InPhase(PhaseDNS, &net.DNSError{Err: "i/o timeout", IsTimeout: true}), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonDNSTimeout},
		{"servfail", bg, &net.DNSError{Err: "server misbehaving", IsTemporary: true}, proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonDNSFailed},
		{"literal of the wrong family", bg, &netguard.ResolveError{Host: "x", Err: errors.New("address is not IPv6")}, proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeDNSFailed, ""},
		{"dns test: query timeout", bg, InPhase(PhaseDNS, &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}), proto.CodeDNSFailed, proto.StatusFailed, proto.CodeTimeout, proto.ReasonDNSTimeout},
		{"dns test: port closed", bg, InPhase(PhaseDNS, opErr("read", syscall.ECONNREFUSED)), proto.CodeDNSFailed, proto.StatusFailed, proto.CodeConnectRefused, proto.ReasonConnectRefused},
		{"dns test: TCP reset", bg, InPhase(PhaseDNS, reset), proto.CodeDNSFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonConnReset},
		{"dns test: TCP closed", bg, InPhase(PhaseDNS, io.EOF), proto.CodeDNSFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonConnClosed},
		{"dns test: other", bg, InPhase(PhaseDNS, errors.New("dns: overflow unpacking uint16")), proto.CodeDNSFailed, proto.StatusFailed, proto.CodeDNSFailed, ""},

		// A DNS trace looking up a name server's own name: whatever that lookup
		// says about its name, the tested name is not "not found".
		{"other name: not found", bg, InPhase(PhaseDNS, ForOtherName(&net.DNSError{Err: "no such host", IsNotFound: true})), proto.CodeDNSFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonDNSFailed},
		{"other name: no address", bg, ForOtherName(&netguard.ResolveError{Host: "ns1.x", Err: netguard.ErrNoAddress}), proto.CodeDNSFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonDNSFailed},
		{"other name: no answer", bg, InPhase(PhaseDNS, ForOtherName(errors.New("dns trace: cannot resolve the name servers of x."))), proto.CodeDNSFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonDNSFailed},
		{"other name: timeout", bg, InPhase(PhaseDNS, ForOtherName(&net.OpError{Op: "read", Err: os.ErrDeadlineExceeded})), proto.CodeDNSFailed, proto.StatusFailed, proto.CodeTimeout, proto.ReasonDNSTimeout},
		{"other name: refused", bg, InPhase(PhaseDNS, ForOtherName(opErr("read", syscall.ECONNREFUSED))), proto.CodeDNSFailed, proto.StatusFailed, proto.CodeConnectRefused, proto.ReasonConnectRefused},
		{"other name: TCP reset", bg, InPhase(PhaseDNS, ForOtherName(reset)), proto.CodeDNSFailed, proto.StatusFailed, proto.CodeDNSFailed, proto.ReasonConnReset},
		{"other name: deadline", expired, InPhase(PhaseDNS, ForOtherName(context.DeadlineExceeded)), proto.CodeDNSFailed, proto.StatusTimeout, proto.CodeTimeout, proto.ReasonDNSTimeout},

		// Connecting.
		{"refused", bg, InPhase(PhaseConnect, opErr("dial", syscall.ECONNREFUSED)), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeConnectRefused, proto.ReasonConnectRefused},
		{"host unreachable", bg, InPhase(PhaseConnect, opErr("dial", syscall.EHOSTUNREACH)), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeConnectFailed, proto.ReasonHostUnreachable},
		{"host down", bg, InPhase(PhaseConnect, opErr("dial", syscall.EHOSTDOWN)), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeConnectFailed, proto.ReasonHostUnreachable},
		{"net unreachable", bg, opErr("dial", syscall.ENETUNREACH), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeConnectFailed, proto.ReasonHostUnreachable},
		{"connect timeout", bg, InPhase(PhaseConnect, &net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded}), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeTimeout, proto.ReasonConnectTimeout},
		{"dial timeout, no phase", bg, &net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded}, proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeTimeout, proto.ReasonConnectTimeout},

		// TLS.
		{"tls reset", bg, InPhase(PhaseTLS, reset), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonTLSReset},
		{"tls broken pipe", bg, InPhase(PhaseTLS, opErr("write", syscall.EPIPE)), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonTLSReset},
		{"tls closed", bg, InPhase(PhaseTLS, io.EOF), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonTLSClosed},
		{"tls read timeout", bg, InPhase(PhaseTLS, &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeTimeout, proto.ReasonTLSTimeout},
		{"tls alert", bg, InPhase(PhaseTLS, errors.New("remote error: tls: handshake failure")), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeTLSFailed, proto.ReasonTLSHandshakeFailed},
		{"tls alert, no phase", bg, errors.New("remote error: tls: protocol version not supported"), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeTLSFailed, proto.ReasonTLSHandshakeFailed},
		{"tls anything else", bg, InPhase(PhaseTLS, errors.New("weird")), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonTLSHandshakeFailed},
		{"certificate", bg, x509.UnknownAuthorityError{}, proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeTLSFailed, proto.ReasonTLSCertInvalid},
		{"wrong name", bg, InPhase(PhaseTLS, x509.HostnameError{Host: "x"}), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeTLSFailed, proto.ReasonTLSCertInvalid},

		// After the connection was ready.
		{"conn reset", bg, InPhase(PhaseHTTP, reset), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonConnReset},
		{"reset, no phase", bg, reset, proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonConnReset},
		{"conn closed", bg, InPhase(PhaseHTTP, fmt.Errorf("net/http: %w", io.EOF)), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonConnClosed},
		{"cut body", bg, InPhase(PhaseHTTP, io.ErrUnexpectedEOF), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeHTTPFailed, proto.ReasonConnClosed},
		{"EOF, no phase", bg, io.EOF, proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeHTTPFailed, ""},
		{"http read timeout", bg, InPhase(PhaseHTTP, &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeTimeout, proto.ReasonHTTPTimeout},
		{"read timeout, no phase", bg, &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}, proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeTimeout, ""},
		{"anything else", bg, InPhase(PhaseHTTP, errors.New("malformed HTTP response")), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeHTTPFailed, ""},
		// A TLS error after the handshake (a record that does not authenticate
		// mid-body) is not a handshake failure; a reset stays a reset.
		{"tls alert after the handshake", bg, InPhase(PhaseHTTP, tls.AlertError(20)), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeTLSFailed, ""},
		{"bad record MAC in the body", bg, Fail(proto.StatusFailed, proto.CodeHTTPFailed, InPhase(PhaseHTTP, fmt.Errorf("read body: %w", &net.OpError{Op: "local error", Err: errors.New("tls: bad record MAC")}))), proto.CodeInternal, proto.StatusFailed, proto.CodeHTTPFailed, ""},
		{"tls record error after the handshake", bg, InPhase(PhaseHTTP, tls.RecordHeaderError{Msg: "bad record"}), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeTLSFailed, ""},
		{"reset after the handshake", bg, InPhase(PhaseHTTP, fmt.Errorf("tls: %w", reset)), proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeTLSFailed, proto.ReasonConnReset},
	}
	for _, c := range cases {
		st, code, reason := Explain(c.ctx, c.err, c.fallback)
		if st != c.status || code != c.code || reason != c.reason {
			t.Errorf("%s: got %s/%s/%q, want %s/%s/%q", c.name, st, code, reason, c.status, c.code, c.reason)
		}
		if cst, ccode := Classify(c.ctx, c.err, c.fallback); cst != st || ccode != code {
			t.Errorf("%s: Explain %s/%s differs from Classify %s/%s", c.name, st, code, cst, ccode)
		}
		if reason != "" && !reason.Known() {
			t.Errorf("%s: reason %q is not in proto.FailReasons", c.name, reason)
		}
	}
}

// A phase mark is invisible to everything but Explain: the same code, the
// same message, errors.Is and errors.As find what is underneath.
func TestPhaseErrorIsTransparent(t *testing.T) {
	if InPhase(PhaseTLS, nil) != nil {
		t.Fatal("InPhase(nil) must be nil")
	}
	inner := &net.OpError{Op: "read", Net: "tcp", Source: &net.TCPAddr{IP: net.IPv4(192, 168, 1, 23), Port: 40000},
		Addr: &net.TCPAddr{IP: net.IPv4(203, 0, 113, 9), Port: 443}, Err: os.NewSyscallError("read", syscall.ECONNRESET)}
	err := InPhase(PhaseTLS, inner)
	if err.Error() != inner.Error() || !errors.Is(err, syscall.ECONNRESET) || SafeMessage(err) != SafeMessage(inner) {
		t.Fatalf("marked %q / %q, plain %q", err, SafeMessage(err), SafeMessage(inner))
	}
	var op *net.OpError
	if !errors.As(err, &op) || op != inner {
		t.Fatal("errors.As must find the wrapped error")
	}
	// The innermost mark wins: it was made closest to the error.
	if got := PhaseOf(InPhase(PhaseHTTP, fmt.Errorf("hop: %w", err))); got != PhaseTLS {
		t.Fatalf("phase = %d, want TLS", got)
	}
	if PhaseOf(inner) != PhaseUnknown || InPhase(PhaseUnknown, inner) != error(inner) {
		t.Fatal("no mark means PhaseUnknown, and PhaseUnknown marks nothing")
	}
	for _, c := range []struct {
		err  error
		code proto.ErrorCode
	}{{inner, proto.CodeHTTPFailed}, {opErr("dial", syscall.ECONNREFUSED), proto.CodeConnectRefused}, {errors.New("tls: bad"), proto.CodeTLSFailed}} {
		_, plain := Classify(context.Background(), c.err, proto.CodeHTTPFailed)
		for _, p := range []Phase{PhaseDNS, PhaseConnect, PhaseTLS, PhaseHTTP} {
			if _, marked := Classify(context.Background(), InPhase(p, c.err), proto.CodeHTTPFailed); marked != plain || marked != c.code {
				t.Errorf("%v in phase %d: code %s, unmarked %s, want %s", c.err, p, marked, plain, c.code)
			}
		}
	}
}

// The other-name mark is as invisible as a phase mark.
func TestForOtherNameIsTransparent(t *testing.T) {
	if ForOtherName(nil) != nil {
		t.Fatal("ForOtherName(nil) must be nil")
	}
	inner := &netguard.ResolveError{Host: "ns1.example.net", Err: &net.DNSError{Err: "no such host", Name: "ns1.example.net", IsNotFound: true}}
	err := ForOtherName(inner)
	var re *netguard.ResolveError
	if err.Error() != inner.Error() || SafeMessage(err) != SafeMessage(inner) || !errors.As(err, &re) || re != inner {
		t.Fatalf("marked %q / %q, plain %q", err, SafeMessage(err), SafeMessage(inner))
	}
	if st, code := Classify(context.Background(), err, proto.CodeHTTPFailed); st != proto.StatusFailed || code != proto.CodeDNSFailed {
		t.Fatalf("Classify = %s/%s", st, code)
	}
	if _, _, reason := Explain(context.Background(), inner, proto.CodeHTTPFailed); reason != proto.ReasonDNSNotFound {
		t.Fatalf("unmarked: %q, want dns_not_found", reason)
	}
}
