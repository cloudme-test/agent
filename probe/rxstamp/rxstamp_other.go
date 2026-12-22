//go:build !linux

package rxstamp

import (
	"net"
	"syscall"
	"time"
)

// Enable reports false: only Linux stamps here (the agent runs on Linux).
func Enable(syscall.RawConn, Mode) bool { return false }

// Parse reports no stamp.
func Parse([]byte, int) (time.Time, bool) { return time.Time{}, false }

func warm(*net.UDPConn) bool { return false }
