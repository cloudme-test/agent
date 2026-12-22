package dnsprobe

import (
	"context"
	"net"
	"net/netip"
	"syscall"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/probe/rxstamp"
)

// exchangeUDP is one UDP attempt of exchange: the dns.Client's exchange over
// a socket this function dials (with d, so the guard checks the address as
// before) and reads with recvmsg (stampConn), so the answer's kernel receive
// stamp can end the RTT (package rxstamp). The RTT runs from just before the
// query is written to the answer's arrival: its kernel stamp when there is a
// good one (kernel), else the end of the read that returned it.
func exchangeUDP(ctx context.Context, c *dns.Client, d *net.Dialer, server netip.AddrPort, m *dns.Msg) (
	r *dns.Msg, rtt time.Duration, kernel bool, err error) {
	release := rxstamp.Hold() // stamping on before the socket's first packet, and between queries
	defer release()
	conn, err := d.DialContext(ctx, "udp", server.String())
	if err != nil {
		return nil, 0, false, err
	}
	defer conn.Close()
	// The task's cancellation closes the socket under a read in progress (the
	// dns.Client obeys only a deadline); stop runs before conn.Close, so no
	// close at a cancel starts once this call is over.
	stop := closeOnCancel(ctx, conn)
	defer stop()
	uc, ok := conn.(*net.UDPConn)
	if !ok {
		r, rtt, err = c.ExchangeWithConnContext(ctx, m, &dns.Conn{Conn: conn})
		return r, rtt, false, err
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		r, rtt, err = c.ExchangeWithConnContext(ctx, m, &dns.Conn{Conn: conn})
		return r, rtt, false, err
	}
	sc := &stampConn{oob: make([]byte, rxstamp.OOBSize), UDPConn: uc, rc: raw, stamps: rxstamp.Enable(raw, rxstamp.Auto)}
	r, rtt, err = c.ExchangeWithConnContext(ctx, m, &dns.Conn{Conn: sc})
	if err != nil {
		return nil, 0, false, err
	}
	if t, k, ok := sc.rtt(); ok {
		return r, t, k, nil
	}
	return r, rtt, false, nil
}

// stampConn is a connected UDP socket whose writes keep the time just before
// the query went out and whose reads (recvmsg, readMsg) keep the arrival of
// the datagram read last: the kernel's stamp when there is a good one, else
// the end of the read. The dns.Client writes once and reads until the answer
// with the query's ID, so the last read is the answer's.
type stampConn struct {
	oob []byte // control buffer, from make (aligned for the control message headers)
	*net.UDPConn
	rc     syscall.RawConn
	stamps bool
	sent   time.Time // just before the last write
	at     time.Time // the last read's arrival
	kernel bool      // at is the kernel's stamp
	read   bool      // a read returned a datagram since the last write
}

func (c *stampConn) Write(b []byte) (int, error) {
	c.sent, c.read = time.Now(), false
	return c.UDPConn.Write(b)
}

func (c *stampConn) Read(b []byte) (int, error) {
	n, oobn, flags, pre, err := c.readMsg(b)
	userAt := time.Now()
	if err != nil {
		return n, err
	}
	c.at, c.kernel, c.read = userAt, false, true
	if c.stamps {
		if t, ok := rxstamp.Parse(c.oob[:oobn], flags); ok {
			c.at, c.kernel = rxstamp.Use(pre, userAt, t)
		}
	}
	return n, nil
}

// rtt is the answer's RTT from the last write to the last read's arrival;
// false when there was no write or no read after it, or the arrival is
// before the write (the dns.Client's own RTT is used then).
func (c *stampConn) rtt() (rtt time.Duration, kernel, ok bool) {
	if c.sent.IsZero() || !c.read {
		return 0, false, false
	}
	at, kernel := c.at, c.kernel
	if at.Before(c.sent) {
		return 0, false, false
	}
	return at.Sub(c.sent), kernel, true
}
