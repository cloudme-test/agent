//go:build http3

// Package quicx is the QUIC groundwork of the probes that speak HTTP/3 (the
// HTTP probe, DoH): a UDP socket that sends datagrams only to the address the
// guard checked, and the QUIC dial over it. Only builds with the http3 tag
// have it: router builds link no quic-go.
package quicx

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"

	"github.com/quic-go/quic-go"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/netguard"
)

// PinnedConn lets QUIC send datagrams only to dst, the address the guard
// checked. It deliberately offers no OOB path: with
// ReadMsgUDP/WriteMsgUDP/SyscallConn quic-go would use WriteMsgUDP directly
// and bypass WriteTo. The price is no GSO/ECN, which one measurement does not
// need.
//
// Beyond net.PacketConn it has exactly two methods, SetReadBuffer and
// SetWriteBuffer. quic-go asks for them to enlarge the socket buffers; without
// them it logs a warning and the 2 MB download of a measurement runs on the OS
// default receive buffer (about 208 KiB on Linux), which can depress the speed
// figure. They only size buffers and send nothing, and without SyscallConn
// quic-go does not use anything else on the socket.
type PinnedConn struct {
	net.PacketConn
	dst netip.AddrPort
	// refused is the first refused destination. quic-go reports a failed
	// write as it likes (it may not wrap the error), so callers read Refusal
	// to return the *netguard.BlockedError whatever quic-go says.
	refused atomic.Pointer[netguard.BlockedError]
	// answered records that a datagram from dst arrived. The socket is not
	// connected, so a closed port or UDP blocked on the way shows up as
	// nothing but a handshake that times out; without an answer, the failure
	// is the connect's, not the TLS handshake's.
	answered atomic.Bool
}

// Listen checks dst with g once more — the re-check the TCP path does in the
// dialer's Control callback, right before the first datagram — and opens an
// unconnected UDP socket that sends to dst only.
func Listen(g netguard.Checker, dst netip.AddrPort) (*PinnedConn, error) {
	if err := g.Check(dst.Addr()); err != nil {
		return nil, err
	}
	// A socket of the target's family: one for both is IPv4 only on a Mac whose
	// owner has set net.inet6.ip6.v6only.
	network := "udp4"
	if dst.Addr().Unmap().Is6() {
		network = "udp6"
	}
	udp, err := egress.ListenUDP(context.Background(), network)
	if err != nil {
		return nil, err
	}
	return &PinnedConn{PacketConn: udp, dst: unmapped(dst)}, nil
}

// Dial runs the QUIC handshake (transport and TLS together) with dst over c.
func (c *PinnedConn) Dial(ctx context.Context, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
	return quic.Dial(ctx, c, net.UDPAddrFromAddrPort(c.dst), tc, qc)
}

// unmapped is ap with an IPv4-mapped IPv6 address written as plain IPv4, so
// the 4-byte and 16-byte forms of one address are the same destination.
func unmapped(ap netip.AddrPort) netip.AddrPort {
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}

func (c *PinnedConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	if ua, ok := addr.(*net.UDPAddr); ok && ua != nil && unmapped(ua.AddrPort()) == unmapped(c.dst) {
		return c.PacketConn.WriteTo(b, addr)
	}
	be := &netguard.BlockedError{Reason: netguard.ReasonUnchecked}
	if addr != nil {
		be.Host = addr.String()
	}
	c.refused.CompareAndSwap(nil, be)
	return 0, be
}

// ReadFrom is the socket's, noting a datagram from dst (Answered).
func (c *PinnedConn) ReadFrom(b []byte) (int, net.Addr, error) {
	n, addr, err := c.PacketConn.ReadFrom(b)
	if err == nil && !c.answered.Load() {
		if ua, ok := addr.(*net.UDPAddr); ok && ua != nil && unmapped(ua.AddrPort()) == unmapped(c.dst) {
			c.answered.Store(true)
		}
	}
	return n, addr, err
}

// SetReadBuffer sizes the receive buffer of the real socket.
func (c *PinnedConn) SetReadBuffer(bytes int) error {
	if s, ok := c.PacketConn.(interface{ SetReadBuffer(int) error }); ok {
		return s.SetReadBuffer(bytes)
	}
	return errors.New("quicx: the underlying connection cannot set its receive buffer")
}

// SetWriteBuffer sizes the send buffer of the real socket.
func (c *PinnedConn) SetWriteBuffer(bytes int) error {
	if s, ok := c.PacketConn.(interface{ SetWriteBuffer(int) error }); ok {
		return s.SetWriteBuffer(bytes)
	}
	return errors.New("quicx: the underlying connection cannot set its send buffer")
}

// Refusal returns the first *netguard.BlockedError WriteTo produced, or nil.
func (c *PinnedConn) Refusal() error {
	if be := c.refused.Load(); be != nil {
		return be
	}
	return nil
}

// Answered reports whether a datagram from dst has arrived.
func (c *PinnedConn) Answered() bool { return c.answered.Load() }
