//go:build http3

package encdnsprobe

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/netip"
	"sync"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/httpprobe"
	"go.cloud.me/test-agent/probe/quicx"
)

func init() { newH3 = dialH3 }

// h3RoundTripper is the HTTP/3 transport of one DoH task. Every connection
// it opens has its own socket pinned to the checked address (quicx); they
// are closed with the transport.
type h3RoundTripper struct {
	tr *http3.Transport
	s  *session

	mu    sync.Mutex
	conns []*quicx.PinnedConn
}

// dialH3 returns the HTTP/3 round tripper of a task, sending to ap only. The
// QUIC handshake (transport and TLS together) is timed as the connect phase;
// TLSMs stays 0. A failure before any datagram came back from the server (UDP
// blocked, port closed, host silent) is marked as the connect phase, one
// after it as the TLS phase, as the HTTP probe does. The QUIC receive windows
// are as small as HTTP/2's (streamWindow, connWindow).
func dialH3(env Env, s *session, ap netip.AddrPort, cfg *tls.Config) (http.RoundTripper, func()) {
	rt := &h3RoundTripper{s: s}
	rt.tr = &http3.Transport{
		TLSClientConfig:        cfg,
		MaxResponseHeaderBytes: httpprobe.MaxHeaderBytes,
		DisableCompression:     true,
		QUICConfig: &quic.Config{
			InitialStreamReceiveWindow: streamWindow, MaxStreamReceiveWindow: streamWindow,
			InitialConnectionReceiveWindow: connWindow, MaxConnectionReceiveWindow: connWindow,
		},
		Dial: func(ctx context.Context, _ string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
			s.dials.Add(1)
			s.enter(core.PhaseConnect)
			s.mark(&s.connStart)
			pc, err := quicx.Listen(env.Guard, ap)
			if err != nil {
				return nil, err
			}
			rt.mu.Lock()
			rt.conns = append(rt.conns, pc)
			rt.mu.Unlock()
			conn, err := pc.Dial(ctx, tc, qc)
			s.mark(&s.connDone)
			if err == nil {
				s.enter(core.PhaseHTTP)
			}
			return conn, err
		},
	}
	return rt, rt.close
}

// RoundTrip is the transport's, with the guard's refusal of a datagram
// returned as it is (quic-go may report the failed write as its own error) and
// the phase of a failed handshake settled: once the server has answered, it
// failed in TLS.
func (rt *h3RoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := rt.tr.RoundTrip(req)
	if err == nil {
		return resp, nil
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for _, pc := range rt.conns {
		if r := pc.Refusal(); r != nil {
			return nil, r
		}
	}
	if n := len(rt.conns); n > 0 && rt.conns[n-1].Answered() {
		rt.s.advance(core.PhaseConnect, core.PhaseTLS)
	}
	return nil, err
}

func (rt *h3RoundTripper) close() {
	rt.tr.Close()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for _, pc := range rt.conns {
		pc.Close()
	}
}
