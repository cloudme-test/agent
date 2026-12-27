//go:build darwin

package icmpx

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/unix"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/probe/rxstamp"
)

// pingMode: macOS has one ICMP socket an ordinary account may open
// (SOCK_DGRAM), and it is a raw socket in all but what it may send: the kernel
// leaves the echo identifier as it is and hands every socket every ICMP
// message, the replies to other programs' pings and the errors that quote UDP
// or TCP among them. So its packets are told apart as a raw socket's are, by
// the identifier too.
const pingMode = ModeRaw

// errorLead: for an ICMP error macOS tells the socket the error quotes first
// (icmp_input and icmp6_input call the protocol's ctlinput) and hands the
// packet to the ICMP sockets after that, in the same run of its input thread:
// the connect has failed some 50 µs before the packet is on this socket's queue.
// Sync gives the packet a thousand times that.
const errorLead = 50 * time.Millisecond

// arrivalClock is readInfo.arrival's clock: the monotonic one, which the
// kernel's stamps are taken from and nobody can set.
func arrivalClock(t time.Time) int64 { return int64(t.Sub(monoBase)) }

var monoBase = time.Now()

// receiveBuffer replaces macOS's 8 KiB for an ICMP socket. It gets the ICMP
// messages of the whole machine, and what finds no room is lost without a trace.
const receiveBuffer = 256 << 10

// darwinSock is an ICMP socket the agent opened itself and reads with recvmsg
// through the Go runtime's poller, as linuxSock is.
type darwinSock struct {
	oob    []byte // the reader's control buffer (one reader per socket: the Demux)
	pc     net.PacketConn
	rc     syscall.RawConn
	p4     *ipv4.PacketConn // TTL (IPv4)
	p6     *ipv6.PacketConn // hop limit (IPv6)
	stamps atomic.Bool
	hooks  readHooks // set before the reader starts
	last   readInfo  // of the last read; the reader's only
}

// listenSock opens the ICMP socket of family fam, the same for every network
// (pingMode).
func listenSock(fam int, _ string) (sock, error) {
	af, proto := unix.AF_INET, unix.IPPROTO_ICMP
	if fam == 6 {
		af, proto = unix.AF_INET6, unix.IPPROTO_ICMPV6
	}
	syscall.ForkLock.RLock() // no child gets the socket before it is close-on-exec
	fd, err := unix.Socket(af, unix.SOCK_DGRAM, proto)
	if err == nil {
		unix.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, os.NewSyscallError("socket", err)
	}
	if err := egress.Bind(fd, fam == 6); err != nil {
		unix.Close(fd)
		return nil, err
	}
	if fam == 4 { // messages without the IP header, as IPv6 gives them
		if err := unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_STRIPHDR, 1); err != nil {
			unix.Close(fd)
			return nil, os.NewSyscallError("setsockopt", err)
		}
	}
	_ = unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_RCVBUF, receiveBuffer) // refused: the default stays
	f := os.NewFile(uintptr(fd), "icmp socket")
	pc, err := net.FilePacketConn(f) // a duplicate of fd, close-on-exec and non-blocking
	f.Close()
	if err != nil {
		return nil, err
	}
	sc, ok := pc.(syscall.Conn)
	if !ok {
		pc.Close()
		return nil, errors.New("icmpx: socket without a file descriptor")
	}
	rc, err := sc.SyscallConn()
	if err != nil {
		pc.Close()
		return nil, err
	}
	s := &darwinSock{pc: pc, rc: rc, oob: make([]byte, rxstamp.OOBSize)}
	if fam == 6 {
		s.p6 = ipv6.NewPacketConn(pc)
	} else {
		s.p4 = ipv4.NewPacketConn(pc)
	}
	return s, nil
}

// writeTo sends b. The net package takes the socket for a UDP one, by its type.
func (s *darwinSock) writeTo(b []byte, to net.Addr) error {
	if ip, ok := to.(*net.IPAddr); ok {
		to = &net.UDPAddr{IP: ip.IP, Zone: ip.Zone}
	}
	_, err := s.pc.WriteTo(b, to)
	return err
}

func (s *darwinSock) setTTL(fam, ttl int) error {
	if fam == 6 {
		return s.p6.SetHopLimit(ttl)
	}
	return s.p4.SetTTL(ttl)
}

func (s *darwinSock) enableStamps(m rxstamp.Mode) bool {
	ok := rxstamp.Enable(s.rc, m)
	s.stamps.Store(ok)
	return ok
}

func (s *darwinSock) close() error { return s.pc.Close() }

func (s *darwinSock) hook(h readHooks) { s.hooks = h }

func (s *darwinSock) lastRead() readInfo { return s.last }

// clockSteady: nothing sets the clock of the stamps (arrivalClock).
func (s *darwinSock) clockSteady() bool { return true }

// queued is the length of the first message in the socket's receive queue
// (SO_NREAD), 0 when the queue is empty: an ICMP message has 8 bytes at least.
func (s *darwinSock) queued() (int, error) {
	var n int
	var ierr error
	if err := s.rc.Control(func(fd uintptr) { n, ierr = unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_NREAD) }); err != nil {
		return 0, err // closed
	}
	if ierr != nil {
		return 0, errors.Join(ErrSyncUnsupported, ierr)
	}
	return n, nil
}

// read waits in the poller until a message is there and reads it with
// recvmsg; see linuxSock.read for what it tells the Demux.
func (s *darwinSock) read(b []byte) (n int, from netip.Addr, at, userAt time.Time, kernel bool, err error) {
	var oobn, flags int
	var sa unix.Sockaddr
	var rerr error
	err = s.rc.Read(func(fd uintptr) bool {
		for {
			s.hooks.begins()
			n, oobn, flags, sa, rerr = unix.Recvmsg(int(fd), b, s.oob, 0)
			if rerr == nil {
				return true
			}
			s.hooks.tookNone()
			if rerr == unix.EAGAIN { // nothing there yet: wait in the poller
				s.hooks.parked()
				return false
			}
			if rerr != unix.EINTR {
				return true
			}
		}
	})
	userAt = time.Now()
	if err == nil {
		err = rerr
	}
	if err != nil {
		return 0, netip.Addr{}, time.Time{}, time.Time{}, false, err
	}
	switch a := sa.(type) {
	case *unix.SockaddrInet4:
		from = netip.AddrFrom4(a.Addr)
	case *unix.SockaddrInet6:
		from = netip.AddrFrom16(a.Addr).Unmap()
	}
	at = userAt
	s.last = readInfo{} // the drops are not told
	if s.stamps.Load() {
		if t, ok := rxstamp.Parse(s.oob[:oobn], flags); ok {
			if at, kernel = rxstamp.Adjust(userAt, t); kernel {
				s.last.arrival = arrivalClock(at)
			}
		}
	}
	return min(n, len(b)), from, at, userAt, kernel, nil
}
