//go:build linux || darwin

package dnsprobe

import (
	"time"

	"golang.org/x/sys/unix"
)

// readMsg reads one datagram with recvmsg through the poller (deadlines
// apply), and returns pre, the time just before the recvmsg that read it
// (rxstamp.Use).
func (c *stampConn) readMsg(b []byte) (n, oobn, flags int, pre time.Time, err error) {
	var rerr error
	err = c.rc.Read(func(fd uintptr) bool {
		for {
			pre = time.Now()
			n, oobn, flags, _, rerr = unix.Recvmsg(int(fd), b, c.oob, 0)
			if rerr != unix.EINTR {
				return rerr != unix.EAGAIN // EAGAIN: nothing there yet, wait in the poller
			}
		}
	})
	if err == nil {
		err = rerr
	}
	if err != nil {
		return 0, 0, 0, pre, err
	}
	return min(n, len(b)), oobn, flags, pre, nil
}
