package session

import "time"

// SetParkTimes shortens the park times of the handshake for a test and returns
// the function that restores them.
func SetParkTimes(grace, connCap, handshake time.Duration) (restore func()) {
	g, c, h := parkGrace, parkConnCap, parkHandshake
	parkGrace, parkConnCap, parkHandshake = grace, connCap, handshake
	return func() { parkGrace, parkConnCap, parkHandshake = g, c, h }
}
