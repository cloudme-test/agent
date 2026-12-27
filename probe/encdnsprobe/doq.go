//go:build http3

package encdnsprobe

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"time"

	"github.com/quic-go/quic-go"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/quicx"
	"go.cloud.me/test-agent/proto"
)

// Application error codes of DNS over QUIC (RFC 9250 4.3).
const (
	doqNoError          quic.ApplicationErrorCode = 0x0
	doqRequestCancelled quic.StreamErrorCode      = 0x3
)

// doqConfig is the QUIC configuration of a DoQ task: receive windows as small
// as DoH's (an answer is at most 64 KiB), and no stream the server may open
// (RFC 9250 4.2: only the client opens streams). The handshake idle timeout
// is quic-go's default, as for DoH over HTTP/3.
var doqConfig = &quic.Config{
	InitialStreamReceiveWindow: streamWindow, MaxStreamReceiveWindow: streamWindow,
	InitialConnectionReceiveWindow: connWindow, MaxConnectionReceiveWindow: connWindow,
	MaxIncomingStreams: -1, MaxIncomingUniStreams: -1,
}

// DoQ runs KindDoQ (RFC 9250): one QUIC connection to the resolver (ALPN
// "doq", TLS 1.3, over a socket that sends to the checked address only, quicx)
// and p.Count queries, each on a stream of its own with message ID 0 (RFC 9250
// 4.2.1), framed with its 2-byte length, the stream ended after the query. The
// QUIC handshake (transport and TLS together) is timed as the connect phase;
// TLSMs stays 0, as for DoH over HTTP/3. A failure before any datagram came
// back from the server (UDP blocked, nothing on the port) is marked as the
// connect phase, one after it as the TLS phase. The queries after the first
// behave as DoT's: a failed one is -1 and ends the queries, and they end at
// laterDeadline.
func DoQ(ctx context.Context, env Env, p proto.DoTParams) (*proto.EncDNSResult, error) {
	if _, _, err := newQuery(p.EncQuery, 0); err != nil {
		return nil, err // a bad question fails before anything is sent
	}
	s := &session{start: time.Now()}
	res := newResult(p.Host, p.Port)
	ip, boot, err := resolve(ctx, env, p.Host, "")
	if err != nil {
		if boot.failed(res, err) { // the bootstrap's class, as DoT
			return bootstrapFailed(res, s.start, boot), err
		}
		return nil, err
	}
	s.boot = boot
	dnsDone := s.start
	if boot != nil {
		dnsDone = time.Now()
	}
	res.Server.IP = ip.String()
	sni := p.TLSName
	if sni == "" && !isIP(p.Host) {
		sni = p.Host
	}
	res.Server.SNI = sni
	name := sni
	if name == "" {
		name = p.Host // an IP literal: checked against the certificate's IP addresses
	}
	cfg := s.tlsConfig(sni, name, env.RootCAs, []string{"doq"})
	conn, pc, err := s.dialQUIC(ctx, env, netip.AddrPortFrom(ip, uint16(p.Port)), cfg)
	boot.connected(ctx, res, s.verified(), err)
	if err != nil {
		if netguard.IsBlocked(err) {
			res.Server.IP = "" // see httpprobe.Run: the node's side of the network
		}
		s.fill(res, dnsDone, time.Time{}, time.Now())
		return res, s.failure(err)
	}
	defer pc.Close()
	defer conn.CloseWithError(doqNoError, "")
	dl, _ := ctx.Deadline()
	soft := laterDeadline(ctx, s.start)
	var first time.Time
	for i := 0; i < p.Count; i++ {
		t0, until := time.Now(), dl
		if i == 0 {
			t0 = s.get(&s.connStart) // the first query's time includes the handshake
		} else if !soft.IsZero() {
			if !timeLeft(soft) {
				break // too close to the task's deadline for another query
			}
			until = soft
		}
		ans, err := exchangeDoQ(ctx, conn, p.EncQuery, until)
		t1 := time.Now()
		if err != nil {
			res.Queries = append(res.Queries, proto.EncDNSQuery{Ms: core.Lost, Reused: i > 0})
			if i == 0 {
				s.fill(res, dnsDone, time.Time{}, t1)
				return res, err
			}
			break
		}
		res.Queries = append(res.Queries, proto.EncDNSQuery{Ms: span(t0, t1), Reused: i > 0, Rcode: ans.Rcode})
		if i == 0 {
			first, res.DNS = t1, ans
		}
	}
	s.fill(res, dnsDone, first, time.Now())
	return res, nil
}

// dialQUIC opens the pinned socket (the guard checks ap again) and runs the
// QUIC handshake, marking the phases on s. A certificate that does not verify
// fails the handshake (VerifyConnection), so no query is sent. The guard's
// refusal of a datagram is returned as it is (quic-go may report the failed
// write as its own error).
func (s *session) dialQUIC(ctx context.Context, env Env, ap netip.AddrPort, cfg *tls.Config) (*quic.Conn, *quicx.PinnedConn, error) {
	s.enter(core.PhaseConnect)
	s.mark(&s.connStart)
	pc, err := quicx.Listen(env.Guard, ap)
	if err != nil {
		s.mark(&s.connDone)
		return nil, nil, err
	}
	conn, err := pc.Dial(ctx, cfg, doqConfig)
	s.mark(&s.connDone)
	if err != nil {
		pc.Close()
		if r := pc.Refusal(); r != nil {
			return nil, nil, r
		}
		if pc.Answered() {
			s.advance(core.PhaseConnect, core.PhaseTLS)
		}
		return nil, nil, err
	}
	s.enter(core.PhaseDNS)
	return conn, pc, nil
}

// exchangeDoQ opens a new stream of c, sends one query for q on it and reads the
// framed answer, all before until (zero: no deadline of its own; ctx still
// bounds it). Transport errors are marked with the DNS phase, so Explain
// reports dns_timeout; a stream the server reset is conn_reset, a connection
// it closed conn_closed (doqError).
func exchangeDoQ(ctx context.Context, c *quic.Conn, q proto.EncQuery, until time.Time) (*proto.EncDNSAnswer, error) {
	m, wire, err := newQuery(q, 0) // RFC 9250 4.2.1: the message ID is 0
	if err != nil {
		return nil, err
	}
	open := ctx // a server can hold back the leave to open a stream for as long as it likes
	if !until.IsZero() {
		var cancel context.CancelFunc
		open, cancel = context.WithDeadline(ctx, until)
		defer cancel()
	}
	st, err := c.OpenStreamSync(open)
	if err != nil {
		return nil, doqError(err)
	}
	done := false
	defer func() {
		if !done {
			st.CancelRead(doqRequestCancelled)
			st.CancelWrite(doqRequestCancelled)
		}
	}()
	if !until.IsZero() {
		st.SetDeadline(until)
	}
	stop := context.AfterFunc(ctx, func() { st.SetDeadline(time.Now()) })
	defer stop()
	if _, err := st.Write(append(binary.BigEndian.AppendUint16(make([]byte, 0, 2+len(wire)), uint16(len(wire))), wire...)); err != nil {
		return nil, doqError(err)
	}
	if err := st.Close(); err != nil { // the FIN: the query is complete (RFC 9250 4.2)
		return nil, doqError(err)
	}
	var n [2]byte
	if _, err := io.ReadFull(st, n[:]); err != nil {
		return nil, doqError(err)
	}
	ans := make([]byte, binary.BigEndian.Uint16(n[:]))
	if _, err := io.ReadFull(st, ans); err != nil {
		return nil, doqError(err)
	}
	done = true
	return answer(ans, m, true)
}

// doqError marks an error of a query's stream: the server resetting the
// stream is conn_reset, the server (or its QUIC stack) closing the connection
// conn_closed; anything else, a timeout above all, as the DNS phase's.
func doqError(err error) error {
	var se *quic.StreamError
	var ae *quic.ApplicationError
	var te *quic.TransportError
	switch {
	case errors.As(err, &se) && se.Remote:
		return core.Fail(proto.StatusFailed, proto.CodeDNSFailed, core.InPhase(core.PhaseDNS, err)).Because(proto.ReasonConnReset)
	case errors.As(err, &ae) && ae.Remote, errors.As(err, &te) && te.Remote:
		return core.Fail(proto.StatusFailed, proto.CodeDNSFailed, core.InPhase(core.PhaseDNS, err)).Because(proto.ReasonConnClosed)
	}
	return core.InPhase(core.PhaseDNS, err)
}
