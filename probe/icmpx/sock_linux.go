//go:build linux

package icmpx

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/unix"

	"go.cloud.me/test-agent/probe/rxstamp"
)

// pingMode, errorLead and arrivalClock: see sock_darwin.go. Here a ping socket
// is one, a packet is queued before its error shows (Demux.Sync), and arrivals
// are stamped with the real-time clock.
const (
	pingMode  = ModePing
	errorLead = 0
)

func arrivalClock(t time.Time) int64 { return t.UnixNano() }

// linuxSock is an ICMP socket the agent opened itself (the ones x/net/icmp
// opens do not give their file descriptor away) and reads with recvmsg
// through the Go runtime's poller, so that a read can carry the kernel's
// receive stamp (package rxstamp).
type linuxSock struct {
	oob     []byte // the reader's control buffer (one reader per socket: the Demux); from make, so aligned
	pc      net.PacketConn
	rc      syscall.RawConn
	p4      *ipv4.PacketConn // TTL (IPv4)
	p6      *ipv6.PacketConn // hop limit (IPv6)
	stripV4 bool             // a raw IPv4 socket: recvmsg returns the IP header too
	stamps  atomic.Bool
	// arrivals: the kernel stamped every packet on arrival since this socket
	// asked for stamps (rxstamp.On), so a stamp at or after the start of a read
	// is an arrival during the read, not the read's own time.
	arrivals atomic.Bool
	// onAtOpen: the kernel was already stamping on arrival (rxstamp.On) before
	// the socket was opened, so no packet on it was queued unstamped
	// (enableStamps).
	onAtOpen bool
	hooks    readHooks // set before the reader starts
	// last is what the message the last read returned carried (lastRead); the
	// reader's only.
	last readInfo
	// ovfl: the kernel puts the socket's drop count on every message
	// (SO_RXQ_OVFL), so last.drops is known.
	ovfl bool
	// stepFD watches the real-time clock (clockSteady); -1 when it could not
	// be armed or the socket is closed. offset0 is the real-time clock's
	// offset from the monotonic one (clockOffset) when the socket was opened.
	stepMu  sync.Mutex
	stepFD  int
	stepped bool
	offset0 int64
	// offset reads clockOffset; tests replace it.
	offset func() int64
}

// monoBase anchors clockOffset's monotonic readings.
var monoBase = time.Now()

// clockOffset is the real-time clock less the monotonic one, in ns. Only a
// setting of the real-time clock changes it (NTP's slewing moves both).
// time.Now reads the real-time clock first and the monotonic one after it,
// so a thread held up between the two makes the offset look smaller, never
// larger: the largest of three readings is the closest.
func clockOffset() int64 {
	best := int64(math.MinInt64)
	for range 3 {
		t := time.Now()
		best = max(best, t.UnixNano()-int64(t.Sub(monoBase)))
	}
	return best
}

// offsetSlack is how far clockOffset may move before clockSteady takes it
// for a setting of the clock. A reading held up between its two clocks makes
// a smaller offset, never one that passes for no change: a false alarm only
// turns the stamps off.
const offsetSlack = 100 * time.Microsecond

// listenSock opens network ("udp4"/"udp6": a ping socket, "ip4:icmp" or
// "ip6:ipv6-icmp": a raw socket; see networks).
func listenSock(fam int, network string) (sock, error) {
	// Before the socket, so that every packet on it arrives after them: the
	// watch of the real-time clock and its offset (clockSteady), and whether
	// the kernel stamps on arrival (enableStamps).
	stepFD, offset0 := watchClockSteps(), clockOffset()
	onAtOpen := rxstamp.On()
	closeWatch := func() {
		if stepFD >= 0 {
			unix.Close(stepFD)
		}
	}
	var pc net.PacketConn
	var err error
	switch network {
	case "udp4", "udp6":
		pc, err = pingSocket(fam)
	default:
		pc, err = withNetRaw(func() (net.PacketConn, error) { return net.ListenPacket(network, "") })
	}
	if err != nil {
		closeWatch()
		return nil, err
	}
	sc, ok := pc.(syscall.Conn)
	if !ok {
		pc.Close()
		closeWatch()
		return nil, errors.New("icmpx: socket without a file descriptor")
	}
	rc, err := sc.SyscallConn()
	if err != nil {
		pc.Close()
		closeWatch()
		return nil, err
	}
	// Room for the stamp and the drop count (SO_RXQ_OVFL) together.
	s := &linuxSock{pc: pc, rc: rc, stripV4: fam == 4 && network != "udp4", oob: make([]byte, rxstamp.OOBSize+unix.CmsgSpace(4)),
		stepFD: stepFD, offset0: offset0, offset: clockOffset, onAtOpen: onAtOpen}
	if fam == 6 {
		s.p6 = ipv6.NewPacketConn(pc)
	} else {
		s.p4 = ipv4.NewPacketConn(pc)
	}
	_ = rc.Control(func(fd uintptr) { s.ovfl = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RXQ_OVFL, 1) == nil })
	return s, nil
}

// watchClockSteps arms a timer on CLOCK_REALTIME, the clock of the kernel's
// receive stamps, that the kernel cancels whenever that clock is set rather
// than slewed (settimeofday, clock_settime, an adjtimex step, a leap second:
// TFD_TIMER_CANCEL_ON_SET, Linux 3.0); a read then fails with ECANCELED. It
// returns -1 when it cannot (the caller then trusts no stamp for Sync).
func watchClockSteps() int {
	fd, err := unix.TimerfdCreate(unix.CLOCK_REALTIME, unix.TFD_NONBLOCK|unix.TFD_CLOEXEC)
	if err != nil {
		return -1
	}
	var now unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_REALTIME, &now); err != nil {
		unix.Close(fd)
		return -1
	}
	// A day ahead and then daily (32-bit time_t stays far from 2038): the timer
	// only has to stay armed; its going off is no step.
	spec := unix.ItimerSpec{Value: unix.Timespec{Sec: now.Sec + 86400}, Interval: unix.Timespec{Sec: 86400}}
	if err := unix.TimerfdSettime(fd, unix.TFD_TIMER_ABSTIME|unix.TFD_TIMER_CANCEL_ON_SET, &spec, nil); err != nil {
		unix.Close(fd)
		return -1
	}
	return fd
}

// clockSteady reports whether the real-time clock has run without being set
// since the socket was opened, so that its kernel receive stamps and a
// reading of time.Now compare in the order of the events (Demux.Sync). It is
// false once a step was seen, and when the socket cannot tell. Two checks,
// both started before the socket was opened: the timerfd the kernel cancels
// when the clock is set, and the clock's offset from the monotonic clock.
// The offset catches what the timerfd hears late: the kernel changes the
// time first and tells timerfds after, in a work queue for a leap second or
// a resume from suspend.
func (s *linuxSock) clockSteady() bool {
	s.stepMu.Lock()
	defer s.stepMu.Unlock()
	if s.stepped || s.stepFD < 0 {
		return false
	}
	if d := s.offset() - s.offset0; d > int64(offsetSlack) || d < -int64(offsetSlack) {
		s.stepped = true
		return false
	}
	var b [8]byte
	switch _, err := unix.Read(s.stepFD, b[:]); err {
	case unix.EAGAIN, nil: // not due, or the daily expiry: no step
		return true
	default: // ECANCELED: the clock was set; anything else: cannot tell
		s.stepped = true
		return false
	}
}

func (s *linuxSock) lastRead() readInfo { return s.last }

// pingSocket opens an unprivileged ping socket (SOCK_DGRAM, IPPROTO_ICMP or
// IPPROTO_ICMPV6) bound to the unspecified address, as x/net/icmp does.
func pingSocket(fam int) (net.PacketConn, error) {
	af, proto, sa := unix.AF_INET, unix.IPPROTO_ICMP, unix.Sockaddr(&unix.SockaddrInet4{})
	if fam == 6 {
		af, proto, sa = unix.AF_INET6, unix.IPPROTO_ICMPV6, &unix.SockaddrInet6{}
	}
	fd, err := unix.Socket(af, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, proto)
	if err != nil {
		return nil, os.NewSyscallError("socket", err)
	}
	if err := unix.Bind(fd, sa); err != nil {
		unix.Close(fd)
		return nil, os.NewSyscallError("bind", err)
	}
	f := os.NewFile(uintptr(fd), "icmp ping socket")
	pc, err := net.FilePacketConn(f) // a duplicate of fd, close-on-exec and non-blocking
	f.Close()
	return pc, err
}

func (s *linuxSock) writeTo(b []byte, to net.Addr) error {
	_, err := s.pc.WriteTo(b, to)
	return err
}

func (s *linuxSock) setTTL(fam, ttl int) error {
	if fam == 6 {
		return s.p6.SetHopLimit(ttl)
	}
	return s.p4.SetTTL(ttl)
}

// enableStamps asks for the kernel's receive stamps. Every stamp is an
// arrival (arrivals) only if the kernel stamped on arrival before the socket
// was opened (onAtOpen) and still does once this socket asked (rxstamp.On
// after Enable: the socket now keeps it stamping too). A packet queued on the
// socket while the kernel did not stamp gets its stamp when it is read, which
// would pass for a late arrival (rxstamp.Adjust, Demux.Sync). The callers
// take the rxstamp holder before they open the socket; the check does not
// rely on it.
func (s *linuxSock) enableStamps(m rxstamp.Mode) bool {
	ok := rxstamp.Enable(s.rc, m)
	s.arrivals.Store(ok && s.onAtOpen && rxstamp.On())
	s.stamps.Store(ok)
	return ok
}

func (s *linuxSock) close() error {
	s.stepMu.Lock()
	if s.stepFD >= 0 {
		unix.Close(s.stepFD)
		s.stepFD = -1
	}
	s.stepMu.Unlock()
	return s.pc.Close()
}

func (s *linuxSock) hook(h readHooks) { s.hooks = h }

// queued asks the kernel for the length of the first message in the
// socket's receive queue (SIOCINQ; Demux.Sync). A raw socket answers, 0 when
// the queue is empty; a ping socket refuses with ENOTTY.
func (s *linuxSock) queued() (int, error) {
	var n uint32
	var ierr error
	if err := s.rc.Control(func(fd uintptr) { n, ierr = unix.IoctlGetUint32(int(fd), unix.SIOCINQ) }); err != nil {
		return 0, err // closed
	}
	if ierr != nil {
		return 0, fmt.Errorf("%w (SIOCINQ: %w)", ErrSyncUnsupported, ierr)
	}
	return int(n), nil
}

// read waits in the poller until a message is there and reads it with
// recvmsg. A closed socket gives an error that is net.ErrClosed. Every
// recvmsg is announced to the Demux (readHooks.begin), and one that took no
// message is ended at once (readHooks.none); the Demux ends one that took a
// message once it has handed it on.
func (s *linuxSock) read(b []byte) (n int, from netip.Addr, at, userAt time.Time, kernel bool, err error) {
	var oobn, flags int
	var sa unix.Sockaddr
	var rerr error
	var pre time.Time // just before the recvmsg that read the message (rxstamp.Use)
	err = s.rc.Read(func(fd uintptr) bool {
		for {
			s.hooks.begins()
			pre = time.Now()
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
	n = min(n, len(b)) // a longer message was cut to b (MSG_TRUNC)
	if s.stripV4 {
		n = stripIPv4Header(n, b)
	}
	at = userAt
	s.last = readInfo{}
	if s.stamps.Load() {
		if t, ok := rxstamp.Parse(s.oob[:oobn], flags); ok {
			at, kernel = s.receiveTime(pre, userAt, t)
			if s.arrivals.Load() {
				s.last.arrival = t.UnixNano() // stamped on arrival, not by this read
			}
		}
	}
	if s.ovfl && flags&unix.MSG_CTRUNC == 0 {
		s.last.drops, s.last.dropsKnown = dropCount(s.oob[:oobn]), true
	}
	return n, from, at, userAt, kernel, nil
}

// dropCount is the socket's drop count in oob (SO_RXQ_OVFL), which the kernel
// adds to a message only when the count was not 0 when it queued it.
func dropCount(oob []byte) uint32 {
	for len(oob) > 0 {
		h, data, rest, err := unix.ParseOneSocketControlMessage(oob)
		if err != nil {
			return 0
		}
		if h.Level == unix.SOL_SOCKET && h.Type == unix.SO_RXQ_OVFL && len(data) >= 4 {
			return binary.NativeEndian.Uint32(data)
		}
		oob = rest
	}
	return 0
}

// receiveTime is the receive time of a message read by a recvmsg that started
// at pre and returned at userAt, with the kernel's stamp t: rxstamp.Use, or
// rxstamp.Adjust when every stamp is an arrival (arrivals). Answers to probes
// sent together (traceroute's queries, MTR's TTLs) arrive in bursts, and one
// of them often arrives while the reader is still reading the one before.
func (s *linuxSock) receiveTime(pre, userAt, t time.Time) (time.Time, bool) {
	if s.arrivals.Load() {
		return rxstamp.Adjust(userAt, t)
	}
	return rxstamp.Use(pre, userAt, t)
}

// stripIPv4Header removes the IPv4 header a raw IPv4 socket returns with
// every message, as the net package does for its own reads of such a socket
// (net.IPConn.ReadFrom).
func stripIPv4Header(n int, b []byte) int {
	if n < 20 || b[0]>>4 != 4 {
		return n
	}
	l := int(b[0]&0x0f) << 2
	if l < 20 || l > n {
		return n
	}
	copy(b, b[l:n])
	return n - l
}
