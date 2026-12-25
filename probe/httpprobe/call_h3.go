//go:build http3

package httpprobe

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/netip"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/quicx"
)

func init() { singleH3 = callH3 }

// callH3 is Call.exchange over HTTP/3: like doH3, but with a QUIC connection of its
// own instead of the library's transport, which sends some requests again. The
// request is written after the handshake, never as early data. There is no
// other protocol to fall back to.
//
// How much of a request left the socket cannot be seen from outside QUIC, so
// Reply.Sent follows what the library has taken: all of the body, or the
// headers of a request without one.
func callH3(ctx context.Context, p *prober, h *hop, req *http.Request, tlsCfg *tls.Config) (*http.Response, error) {
	pc, err := quicx.Listen(p.env.Guard, netip.AddrPortFrom(h.ip, uint16(h.port)))
	if err != nil {
		return nil, err
	}
	h.m.enter(core.PhaseConnect) // until the server answers
	tlsCfg.NextProtos = []string{http3.NextProtoH3}
	h.m.set(&h.m.tlsStart)
	conn, err := pc.Dial(ctx, tlsCfg, &quic.Config{MaxIncomingStreams: -1, KeepAlivePeriod: 10 * time.Second})
	h.m.set(&h.m.tlsDone)
	if err != nil {
		_ = pc.Close()
		if refusal := pc.Refusal(); refusal != nil {
			return nil, refusal
		}
		if pc.Answered() {
			h.m.advance(core.PhaseConnect, core.PhaseTLS)
		}
		return nil, err
	}
	h.m.enter(core.PhaseHTTP)
	cc := (&http3.Transport{MaxResponseHeaderBytes: MaxHeaderBytes, DisableCompression: true}).NewClientConn(conn)
	end := func() {
		_ = cc.CloseWithError(quic.ApplicationErrorCode(http3.ErrCodeNoError), "")
		_ = pc.Close()
		h.wire.sent.Store(h.wire.whole.Load())
	}
	if err := inTime(ctx); err != nil {
		end()
		return nil, err
	}
	resp, err := cc.RoundTrip(req)
	if err != nil {
		end()
		if refusal := pc.Refusal(); refusal != nil {
			return nil, refusal
		}
		return nil, err
	}
	h.m.set(&h.m.firstByte)
	if resp.TLS != nil {
		h.setTLS(*resp.TLS, nil)
	}
	resp.Body = &closingBody{ReadCloser: resp.Body, end: end}
	return resp, nil
}
