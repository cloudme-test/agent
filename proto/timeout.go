package proto

import "time"

// TaskTimeout is the single-node timeout of a task with normalized params p.
// The agent stops the probe after it; the center sets Task.DeadlineUnixMs to
// the test's creation time plus TaskTimeout plus 15 s.
//
//	http                 params.timeout_ms (≤ 30 s, redirects included)
//	ping, tcping         count × 1 s + 5 s
//	dns, pollution_probe 10 s
//	trace                60 s
//	mtr                  rounds × 1 s + 30 s
//	ping/tcping streams  duration_sec + 5 s
//	doh, dot, doq        params.timeout_ms (≤ 15 s, every query included)
//	tls                  params.timeout_ms (≤ 30 s, every handshake included)
//	api                  params.timeout_ms (≤ 30 s, redirects included)
func TaskTimeout(p Params) time.Duration {
	sec := func(n int) time.Duration { return time.Duration(n) * time.Second }
	switch v := p.(type) {
	case *HTTPParams:
		return time.Duration(v.TimeoutMs) * time.Millisecond
	case *DoHParams:
		return time.Duration(v.TimeoutMs) * time.Millisecond
	case *DoTParams:
		return time.Duration(v.TimeoutMs) * time.Millisecond
	case *TLSParams:
		return time.Duration(v.TimeoutMs) * time.Millisecond
	case *APIParams:
		return time.Duration(v.TimeoutMs) * time.Millisecond
	case *PingParams:
		return sec(v.Count + 5)
	case *TCPingParams:
		return sec(v.Count + 5)
	case *PingStreamParams:
		return sec(v.DurationSec + 5)
	case *TCPingStreamParams:
		return sec(v.DurationSec + 5)
	case *DNSParams, *PollutionParams:
		return DNSTimeoutMs * time.Millisecond
	case *TraceParams:
		return TraceTimeoutMs * time.Millisecond
	case *MTRParams:
		return sec(v.Rounds + 30)
	}
	return HTTPTimeoutMs * time.Millisecond
}
