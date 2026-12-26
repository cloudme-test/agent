//go:build !linux && !darwin

package icmpx

import (
	"net"
	"net/netip"
	"time"

	"golang.org/x/net/icmp"

	"go.cloud.me/test-agent/probe/rxstamp"
)

// pingMode, errorLead and arrivalClock: see sock_darwin.go.
const (
	pingMode  = ModePing
	errorLead = 0
)

func arrivalClock(t time.Time) int64 { return t.UnixNano() }

// otherSock is the x/net/icmp socket of systems other than Linux and macOS
// (development builds): no receive stamps, and no Demux.Sync.
type otherSock struct {
	pc    *icmp.PacketConn
	hooks readHooks
}

func listenSock(_ int, network string) (sock, error) {
	pc, err := icmp.ListenPacket(network, "")
	if err != nil {
		return nil, err
	}
	return &otherSock{pc: pc}, nil
}

func (s *otherSock) writeTo(b []byte, to net.Addr) error {
	_, err := s.pc.WriteTo(b, to)
	return err
}

func (s *otherSock) setTTL(fam, ttl int) error {
	if fam == 6 {
		return s.pc.IPv6PacketConn().SetHopLimit(ttl)
	}
	return s.pc.IPv4PacketConn().SetTTL(ttl)
}

func (s *otherSock) enableStamps(rxstamp.Mode) bool { return false }

func (s *otherSock) close() error { return s.pc.Close() }

// hook keeps h; this socket cannot tell when a read waits, so it says at once
// that it does.
func (s *otherSock) hook(h readHooks) {
	s.hooks = h
	h.parked()
}

func (s *otherSock) queued() (int, error) { return 0, ErrSyncUnsupported }

func (s *otherSock) lastRead() readInfo { return readInfo{} }

func (s *otherSock) clockSteady() bool { return false }

func (s *otherSock) read(b []byte) (n int, from netip.Addr, at, userAt time.Time, kernel bool, err error) {
	s.hooks.begins()
	n, a, err := s.pc.ReadFrom(b)
	at = time.Now()
	if err != nil {
		s.hooks.tookNone()
		return 0, netip.Addr{}, time.Time{}, time.Time{}, false, err
	}
	from, _ = addrOf(a)
	return n, from, at, at, false, nil
}

func addrOf(a net.Addr) (netip.Addr, bool) {
	var ip net.IP
	switch v := a.(type) {
	case *net.IPAddr:
		ip = v.IP
	case *net.UDPAddr:
		ip = v.IP
	default:
		return netip.Addr{}, false
	}
	x, ok := netip.AddrFromSlice(ip)
	return x.Unmap(), ok
}
