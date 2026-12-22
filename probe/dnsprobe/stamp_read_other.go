//go:build !linux

package dnsprobe

import "time"

// readMsg reads one datagram; no stamps here (rxstamp is Linux only).
func (c *stampConn) readMsg(b []byte) (n, oobn, flags int, pre time.Time, err error) {
	pre = time.Now()
	n, err = c.UDPConn.Read(b)
	return n, 0, 0, pre, err
}
