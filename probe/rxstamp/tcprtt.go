package rxstamp

import "time"

// The kernel's round trip of a TCP connect.
//
// A TCP connect has no receive stamp: the SYN-ACK never reaches the agent, the
// connect just returns, as late as the netpoller wakes the dialing goroutine.
// The kernel measures the round trip itself: TCP_INFO's tcpi_rtt, read right
// after the connect, is the smoothed RTT after its first and only sample, the
// time from the SYN leaving to the SYN-ACK arriving, in whole microseconds.
// ConnectRTT reads it (Linux); the probes record it next to their own time.
//
// What tcpi_rtt holds is not this connect's round trip, and ConnectRTT
// reports none, when:
//   - the SYN was retransmitted (tcpi_total_retrans > 0): by Karn's rule the
//     kernel takes no sample from it, or one in milliseconds from the TCP
//     timestamps, of the retransmission only;
//   - it is 0: the kernel has no sample;
//   - it is longer than the agent's own time for the connect, which runs from
//     before the SYN left to after the connect returned and so contains it;
//   - the kernel is older than 3.15 (minRTTKernel), which kept the RTT in
//     jiffies: 1–10 ms steps on routers (Merlin's 2.6.36 and 3.10 kernels).
//
// The kernel's TCP clock (local_clock or the monotonic clock, by version) and
// Go's monotonic time run at the same rate, so the two durations compare.

// minRTTKernel is the oldest kernel (major, minor) whose tcpi_rtt is taken.
var minRTTKernel = [2]int{3, 15}

// connectSample is the kernel's round trip in microseconds from tcpi_rtt and
// tcpi_total_retrans read right after a connect that took user by the agent's
// clock; ok is false when it is not this connect's round trip (see above).
func connectSample(rttUs, totalRetrans uint32, user time.Duration) (us int64, ok bool) {
	if rttUs == 0 || totalRetrans != 0 {
		return 0, false
	}
	if limit := (user + time.Microsecond - 1) / time.Microsecond; int64(rttUs) > int64(limit) {
		return 0, false
	}
	return int64(rttUs), true
}

// releaseAtLeast reports whether a kernel release string (uname -r: "6.6.73",
// "4.1.27", "2.6.36.4brcmarm", "5.15.0-91-generic") is at least major.minor;
// false when it does not start with two numbers.
func releaseAtLeast(release string, major, minor int) bool {
	num := func(s string) (int, string, bool) {
		n, i := 0, 0
		for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
			if n < 1e6 { // saturates: only the comparison matters
				n = n*10 + int(s[i]-'0')
			}
		}
		return n, s[i:], i > 0
	}
	ma, rest, ok := num(release)
	if !ok || len(rest) == 0 || rest[0] != '.' {
		return false
	}
	mi, _, ok := num(rest[1:])
	if !ok {
		return false
	}
	return ma > major || (ma == major && mi >= minor)
}
