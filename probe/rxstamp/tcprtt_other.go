//go:build !linux

package rxstamp

import (
	"net"
	"time"
)

// ConnectRTT reports no sample: only Linux is read here (the agent runs on
// Linux).
func ConnectRTT(net.Conn, time.Duration) (int64, bool) { return 0, false }
