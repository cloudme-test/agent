//go:build http3

package httpprobe

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/quicx"
)

func init() { fetchH3 = doH3 }

// h3Body closes the HTTP/3 transport and the UDP socket together with the
// body, once (the QUIC connection must live until the body has been read by
// finish).
type h3Body struct {
	io.ReadCloser
	once    sync.Once
	cleanup func()
}

func (b *h3Body) Close() error {
	var err error
	b.once.Do(func() {
		err = b.ReadCloser.Close()
		b.cleanup()
	})
	return err
}

// sockets are the UDP sockets of one exchange, one for each connection.
type sockets struct {
	mu    sync.Mutex
	conns []*quicx.PinnedConn
	used  bool // the first one
	shut  bool
}

// next returns the socket of the next connection: the first one, then new ones.
func (s *sockets) next(g netguard.Checker, dst netip.AddrPort) (*quicx.PinnedConn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shut {
		return nil, net.ErrClosed
	}
	if s.used {
		pc, err := quicx.Listen(g, dst)
		if err != nil {
			return nil, err
		}
		s.conns = append(s.conns, pc)
	}
	s.used = true
	return s.conns[len(s.conns)-1], nil
}

func (s *sockets) last() *quicx.PinnedConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns[len(s.conns)-1]
}

func (s *sockets) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shut = true
	for _, c := range s.conns {
		_ = c.Close()
	}
}

// quicConfig is the QUIC configuration of a request with method: receive windows
// that grow from the library's first ones up to window, and no stream that the
// server may open.
func quicConfig(method string) *quic.Config {
	most := uint64(window(method))
	return &quic.Config{
		InitialStreamReceiveWindow: min(most, 512<<10), MaxStreamReceiveWindow: most,
		InitialConnectionReceiveWindow: min(most, 768<<10), MaxConnectionReceiveWindow: most,
		MaxIncomingStreams: -1, KeepAlivePeriod: 10 * time.Second,
	}
}

// doH3 sends req over HTTP/3 to h.ip:h.port. The QUIC handshake (transport
// and TLS together) is timed as the TLS phase; ConnectMs stays 0. A failure
// before any datagram came back from the server (UDP blocked, port closed,
// host silent) is marked as the connect phase, one after it as the TLS phase
// (core.InPhase via h.m). quicx.Listen asks the guard about h.ip once more
// before a socket is opened. A repeat of a refused request, which the library
// makes once, has a connection and a socket of its own: two connections on one
// socket would take each other's datagrams. On success the transport and sockets
// are closed when the body is closed; on error at once. It starts no goroutine of its own;
// the ones inside quic-go belong to the library.
func doH3(ctx context.Context, env Env, h *hop, req *http.Request, tlsCfg *tls.Config) (*http.Response, error) {
	dst := netip.AddrPortFrom(h.ip, uint16(h.port))
	pc, err := quicx.Listen(env.Guard, dst)
	if err != nil {
		return nil, err
	}
	socks := &sockets{conns: []*quicx.PinnedConn{pc}}
	// The QUIC handshake is the connect and the TLS handshake in one: it is
	// the connect until the server answers (see below).
	h.m.enter(core.PhaseConnect)
	tr := &http3.Transport{
		TLSClientConfig:        tlsCfg,
		QUICConfig:             quicConfig(req.Method),
		MaxResponseHeaderBytes: MaxHeaderBytes,
		DisableCompression:     true,
		Dial: func(ctx context.Context, _ string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
			pc, err := socks.next(env.Guard, dst)
			if err != nil {
				return nil, err
			}
			h.m.set(&h.m.tlsStart)
			conn, err := pc.Dial(ctx, tc, qc)
			h.m.set(&h.m.tlsDone)
			if err == nil {
				h.m.enter(core.PhaseHTTP)
			}
			return conn, err
		},
	}
	cleanup := func() {
		tr.Close()
		socks.close()
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		cleanup()
		pc := socks.last()
		if refusal := pc.Refusal(); refusal != nil {
			return nil, refusal
		}
		// RoundTrip may return (the task's deadline) while quic.Dial still
		// runs, so the phase is settled here: once the server has answered,
		// a handshake that did not finish failed in TLS.
		if pc.Answered() {
			h.m.advance(core.PhaseConnect, core.PhaseTLS)
		}
		return nil, err
	}
	h.m.set(&h.m.firstByte)
	if resp.TLS != nil {
		h.setTLS(*resp.TLS, nil)
	}
	resp.Body = &h3Body{ReadCloser: resp.Body, cleanup: cleanup}
	return resp, nil
}
