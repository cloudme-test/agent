package rxstamp

import (
	"net"
	"sync"
	"time"
)

// HoldIdle is how long the holder socket stays open after its last user
// released it.
var HoldIdle = time.Minute

// The kernel stamps received packets only while some socket asks for stamps
// (the netstamp_needed_key static key; every flip of it patches kernel code on
// every CPU, and a packet queued before it was on gets the time of the read as
// its stamp, see Use). A probe socket lives for one task, so tasks one after
// the other would flip it each time. The holder is one UDP socket with stamps
// on that ping and DNS tasks take (Hold) before they open their own sockets:
// stamping is on before their first packet and stays on between tasks, until
// the holder has been idle for HoldIdle.
var holder struct {
	mu    sync.Mutex
	users int
	gen   uint64 // +1 at every Hold: an idle timer from before a Hold does nothing
	conn  *net.UDPConn
	on    bool // conn saw the kernel stamp a packet on arrival (warm)
	idle  *time.Timer
}

// Hold makes sure the kernel stamps received packets until release is
// called (and HoldIdle after the last release). It never fails: without a
// holder socket (no loopback, stamps refused) the probe sockets ask for
// stamps on their own. release may be called more than once. On macOS every
// socket has its own stamps, and there is nothing to hold.
func Hold() (release func()) {
	if monotonic {
		return func() {}
	}
	h := &holder
	h.mu.Lock()
	h.users++
	h.gen++
	if h.idle != nil {
		h.idle.Stop()
		h.idle = nil
	}
	if h.conn == nil {
		h.conn, h.on = openHolder()
	}
	h.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.users--; h.users == 0 && h.conn != nil {
				gen := h.gen
				h.idle = time.AfterFunc(HoldIdle, func() { closeIdleHolder(gen) })
			}
		})
	}
}

// closeIdleHolder closes the holder when nobody took it since the release
// that started the idle timer (gen): a timer that had fired but waited for the
// lock while a Hold and its release came and went does nothing.
func closeIdleHolder(gen uint64) {
	h := &holder
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.users == 0 && h.gen == gen && h.conn != nil {
		h.conn.Close()
		h.conn, h.on, h.idle = nil, false, nil
	}
}

// On reports whether the kernel is known to stamp every packet on arrival
// right now: the holder is open and has seen it do so. The kernel stamps while
// any socket asks for stamps, so a socket that asked for its own while On was
// true (call On after Enable) keeps the kernel stamping for as long as it
// lives, holder or not, and every stamp it reads is the arrival of its packet:
// one at or after the start of the read (Use's rejection) is a packet that
// arrived while the read was under way, which a burst of answers often does,
// and Adjust takes it. Always so on macOS.
func On() bool {
	if monotonic {
		return true
	}
	holder.mu.Lock()
	defer holder.mu.Unlock()
	return holder.conn != nil && holder.on
}

// holding reports whether the holder socket is open (tests).
func holding() bool {
	holder.mu.Lock()
	defer holder.mu.Unlock()
	return holder.conn != nil
}

// openHolder opens the holder socket: UDP on the loopback address, with
// stamps on, read only by warm, and whether warm saw a stamp from a
// packet's arrival. nil when that is not possible.
func openHolder() (*net.UDPConn, bool) {
	for _, a := range []*net.UDPAddr{{IP: net.IPv4(127, 0, 0, 1)}, {IP: net.IPv6loopback}} {
		c, err := net.ListenUDP("udp", a)
		if err != nil {
			continue
		}
		if rc, err := c.SyscallConn(); err == nil && Enable(rc, Auto) {
			return c, warm(c)
		}
		c.Close()
		return nil, false
	}
	return nil, false
}
