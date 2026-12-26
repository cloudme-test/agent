//go:build !linux && !darwin

package rxstamp

import (
	"net"
	"syscall"
	"time"
)

// monotonic: see rxstamp.go.
const monotonic = false

// Enable reports false: only Linux and macOS stamp here, the systems the agent
// runs on.
func Enable(syscall.RawConn, Mode) bool { return false }

// Parse reports no stamp.
func Parse([]byte, int) (time.Time, bool) { return time.Time{}, false }

func warm(*net.UDPConn) bool { return false }
