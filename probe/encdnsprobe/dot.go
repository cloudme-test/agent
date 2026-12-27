package encdnsprobe

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// DoT runs KindDoT: one TLS connection to the resolver (ALPN "dot", RFC
// 7858) and p.Count queries on it, one after the other, each framed with its
// 2-byte length. Every query has a fresh random ID; the answer must carry it.
// A failed query (no answer, a broken one) ends the queries: its entry is
// -1, and the task stays ok when the first query was answered. The later
// queries end at laterDeadline, a little before the task's deadline, so that
// running out of time also leaves them -1 and the task ok. The agent
// does not open a second connection when the server closed the first: the
// later queries then fail (-1), which shows that the server does not keep
// connections open.
func DoT(ctx context.Context, env Env, p proto.DoTParams) (*proto.EncDNSResult, error) {
	if _, _, err := newQuery(p.EncQuery, 0); err != nil {
		return nil, err // a bad question fails before anything is sent
	}
	s := &session{start: time.Now()}
	res := newResult(p.Host, p.Port)
	ip, boot, err := resolve(ctx, env, p.Host, "")
	if err != nil {
		if boot.failed(res, err) {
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
	cfg := s.tlsConfig(sni, name, env.RootCAs, []string{"dot"})
	conn, err := s.dialTLS(ctx, env, netip.AddrPortFrom(ip, uint16(p.Port)), cfg)
	boot.connected(ctx, res, s.verified(), err)
	if err != nil {
		if netguard.IsBlocked(err) {
			res.Server.IP = "" // see httpprobe.Run: the node's side of the network
		}
		s.fill(res, dnsDone, time.Time{}, time.Now())
		return res, s.failure(err)
	}
	defer conn.Close()
	defer closeOnCancel(ctx, conn)()
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	soft := laterDeadline(ctx, s.start)
	var first time.Time
	for i := 0; i < p.Count; i++ {
		t0 := time.Now()
		if i == 0 {
			t0 = s.get(&s.connStart) // the first query's time includes the handshakes
		} else if !soft.IsZero() {
			if !timeLeft(soft) {
				break // too close to the task's deadline for another query
			}
			conn.SetDeadline(soft)
		}
		ans, err := exchangeDoT(conn, p.EncQuery)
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

// dialTLS connects to ap (the guard checks it again in the dialer) and runs
// the TLS handshake, marking the phases on s. A certificate that does not
// verify fails the handshake (VerifyConnection), so no query is sent.
func (s *session) dialTLS(ctx context.Context, env Env, ap netip.AddrPort, cfg *tls.Config) (*tls.Conn, error) {
	s.enter(core.PhaseConnect)
	s.mark(&s.connStart)
	c, err := netguard.Dialer(env.Guard).DialContext(ctx, "tcp", ap.String())
	s.mark(&s.connDone)
	if err != nil {
		return nil, err
	}
	if afterConnect != nil {
		afterConnect(c)
	}
	// The connect phase lasts until the ClientHello is written
	// (core.OnFirstWrite): a reset before it is not a reset of the handshake.
	s.mark(&s.tlsStart)
	tc := tls.Client(core.OnFirstWrite(c, func() { s.advance(core.PhaseConnect, core.PhaseTLS) }), cfg)
	err = tc.HandshakeContext(ctx)
	s.mark(&s.tlsDone)
	if err != nil {
		c.Close()
		return nil, err
	}
	s.enter(core.PhaseDNS)
	return tc, nil
}

// exchangeDoT sends one query for q on c, framed with its 2-byte length
// (RFC 7858, RFC 1035 4.2.2), and reads the framed answer. Transport errors
// are marked with the DNS phase, so Explain reports dns_timeout, conn_reset
// or conn_closed.
func exchangeDoT(c net.Conn, q proto.EncQuery) (*proto.EncDNSAnswer, error) {
	m, wire, err := newQuery(q, dns.Id())
	if err != nil {
		return nil, err
	}
	buf := make([]byte, 2+len(wire))
	binary.BigEndian.PutUint16(buf, uint16(len(wire)))
	copy(buf[2:], wire)
	if _, err := c.Write(buf); err != nil {
		return nil, core.InPhase(core.PhaseDNS, err)
	}
	var n [2]byte
	if _, err := io.ReadFull(c, n[:]); err != nil {
		return nil, core.InPhase(core.PhaseDNS, err)
	}
	ans := make([]byte, binary.BigEndian.Uint16(n[:]))
	if _, err := io.ReadFull(c, ans); err != nil {
		return nil, core.InPhase(core.PhaseDNS, err)
	}
	return answer(ans, m, true)
}
