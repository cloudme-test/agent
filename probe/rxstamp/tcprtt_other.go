//go:build !linux

package rxstamp

import (
	"net"
	"time"
)

// ConnectRTT reports no sample: only Linux gives one worth recording. macOS
// tells its round trip of a connect in whole milliseconds (TCP_CONNECTION_INFO's
// tcpi_srtt and tcpi_rttcur), which is coarser than the agent's own time, so
// there it counts as not measured.
func ConnectRTT(net.Conn, time.Duration) (int64, bool) { return 0, false }
