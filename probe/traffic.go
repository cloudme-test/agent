package probe

import (
	"encoding/json"
	"strings"

	"go.cloud.me/test-agent/probe/dnsprobe"
	"go.cloud.me/test-agent/proto"
)

// Per-packet and per-exchange sizes used by EstimateBytes (IP + transport
// headers included, rounded up).
const (
	packetOverhead  = 64
	dnsExchange     = 2 * 512
	httpExchange    = 1 << 10 // request line, headers, TCP handshake
	tlsHandshake    = 6 << 10 // certificates dominate
	encQuery        = 1 << 10 // one DoH or DoT query and its answer, framing and HTTP headers included
	startTLSSession = 2 << 10 // a STARTTLS plain-text session: greeting, capabilities, the command, goodbye

	// traceUnseenQueries is what a DNS trace is assumed to have asked beyond
	// its steps: one name server looked up from the root without glue, and a
	// silent server or two. The whole is never more than the trace's budget,
	// dnsprobe.MaxTraceQueries.
	//
	// How far this can under-estimate: the estimate is (steps + 8) × 1 KB, at
	// most 40 KB. A trace sends at most MaxTraceQueries (40) exchanges, each a
	// UDP query and, when its answer is truncated, a TCP retry whose answer
	// can be 64 KB: about 40 × 65 KB ≈ 2.6 MB in the worst case, a hostile
	// server truncating every answer and padding it over TCP. That is the
	// bound of what one trace task can cost beyond its estimate; a normal
	// trace (a handful of UDP exchanges of about 1 KB) is over-estimated.
	traceUnseenQueries = 8
)

// EstimateBytes estimates the traffic (both directions) a finished task
// caused, for the hoster's traffic caps that the runtime enforces. It is
// derived from the result, so it costs nothing while probing; it is an
// estimate, not a measurement. A task refused before it sent anything
// (rejected, or blocked_by_policy, invalid_params or unsupported without data)
// costs nothing. Traffic the result does not show is counted rather than left
// out: a DNS trace as its steps plus traceUnseenQueries, at most its budget
// (the name servers it looks up on the way and the servers that did not answer
// are not among its steps), and a task that ended without data at what its
// parameters allow (maxBytes).
func EstimateBytes(task proto.Task, r proto.Result) int64 {
	if r.Status == proto.StatusRejected || (len(r.Data) == 0 && refusedUnsent(r.Code)) {
		return 0
	}
	p, err := proto.ParamsFor(task.Kind, "", task.Params)
	if err != nil {
		return 0
	}
	if dp, ok := p.(*proto.DNSParams); ok && dp.Trace {
		var v proto.DNSResult
		_ = json.Unmarshal(r.Data, &v) // no data or no trace: no steps
		return int64(min(len(v.Trace)+traceUnseenQueries, dnsprobe.MaxTraceQueries)) * dnsExchange
	}
	if len(r.Data) == 0 {
		return maxBytes(p, r.Code)
	}
	switch task.Kind {
	case proto.KindHTTP:
		var v proto.HTTPResult
		if json.Unmarshal(r.Data, &v) != nil {
			return 0
		}
		return httpBytes(v)
	case proto.KindAPI:
		var v proto.APIResult
		if json.Unmarshal(r.Data, &v) != nil {
			return 0
		}
		if v.HTTP.URL == "" { // it ended before the first connection
			if refusedUnsent(r.Code) {
				return 0
			}
			return maxBytes(p, r.Code)
		}
		n := httpBytes(v.HTTP)
		if v.Sent {
			n += requestBytes(p.(*proto.APIParams))
		}
		return n
	case proto.KindPing:
		var v proto.PingResult
		if json.Unmarshal(r.Data, &v) != nil {
			return 0
		}
		return int64(v.Stats.Sent+v.Stats.Received) * int64(p.(*proto.PingParams).SizeBytes+packetOverhead)
	case proto.KindPingStream:
		var v proto.StreamResult
		if json.Unmarshal(r.Data, &v) != nil {
			return 0
		}
		return int64(v.Stats.Sent+v.Stats.Received) * int64(p.(*proto.PingStreamParams).SizeBytes+packetOverhead)
	case proto.KindTCPing, proto.KindTCPingStream:
		var v struct {
			Stats proto.RTTStats `json:"stats"`
		}
		if json.Unmarshal(r.Data, &v) != nil {
			return 0
		}
		return int64(v.Stats.Sent) * 5 * packetOverhead // SYN, SYN-ACK, ACK, FIN pair
	case proto.KindDNS:
		var v proto.DNSResult
		if json.Unmarshal(r.Data, &v) != nil {
			return 0
		}
		return int64(1+len(v.Trace)) * dnsExchange
	case proto.KindPollution:
		return dnsExchange
	case proto.KindDoH, proto.KindDoT, proto.KindDoQ: // a QUIC handshake costs about what a TLS one does
		var v proto.EncDNSResult
		if json.Unmarshal(r.Data, &v) != nil {
			return 0
		}
		return encBytes(v)
	case proto.KindTLS:
		var v proto.TLSCheckResult
		if json.Unmarshal(r.Data, &v) != nil {
			return 0
		}
		return tlsBytes(v)
	case proto.KindTrace:
		var v proto.TraceResult
		if json.Unmarshal(r.Data, &v) != nil {
			return 0
		}
		var n int64
		for _, h := range v.Hops {
			n += int64(len(h.RTTs)) * 2 * packetOverhead
		}
		return n
	case proto.KindMTR:
		var v proto.MTRResult
		if json.Unmarshal(r.Data, &v) != nil {
			return 0
		}
		var n int64
		for _, h := range v.Hops {
			n += int64(h.Sent) * 2 * packetOverhead
		}
		return n
	}
	return 0
}

// httpBytes estimates an HTTP task from its result: the last response, and a
// request and a handshake for every hop.
func httpBytes(v proto.HTTPResult) int64 {
	n := v.BodyBytes
	for k, vals := range v.Headers {
		n += int64(len(k) + len(strings.Join(vals, ", ")) + 4)
	}
	urls := []string{v.URL}
	for _, h := range v.Hops {
		urls = append(urls, h.URL)
	}
	for _, u := range urls {
		n += httpExchange
		if strings.HasPrefix(u, "https://") {
			n += tlsHandshake
		}
	}
	return n
}

// requestBytes is the size of the headers and the body the caller gave an API
// check, which httpExchange does not include.
func requestBytes(p *proto.APIParams) int64 {
	n := len(p.Body)
	for _, h := range p.Headers {
		n += len(h.Name) + len(h.Value) + 4
	}
	return int64(n)
}

// encBytes estimates an encrypted DNS task from its result: a TLS handshake
// for the first connection and for every query on a new one (Reused false),
// encQuery per query, and the first answer's size for every answered query.
// The DoH response of the first query (HTTP) was read whatever its status, so
// its body counts also when the query failed (an error page, an answer too
// large). Without a TLS session no query was sent.
func encBytes(v proto.EncDNSResult) int64 {
	if v.TLS == nil {
		return 0
	}
	var answer int64
	if v.HTTP != nil {
		answer = v.HTTP.BodyBytes
	} else if v.DNS != nil {
		answer = int64(v.DNS.Bytes)
	}
	n := int64(tlsHandshake) // also a handshake whose certificate did not verify
	for i, q := range v.Queries {
		n += encQuery
		if i > 0 && !q.Reused {
			n += tlsHandshake
		}
		if q.Ms >= 0 || i == 0 && v.HTTP != nil {
			n += answer
		}
	}
	return n
}

// tlsBytes estimates a TLS inspection from its result: a handshake for the
// main connection and for every version check (each version other than the
// main session's; those skipped for lack of time are counted too), and a
// plain-text session of a few lines before each with STARTTLS. A main
// connection that failed counts what it got to: its plain-text session, and
// a handshake once one was tried; one refused at connecting sent nothing.
func tlsBytes(v proto.TLSCheckResult) int64 {
	var plain int64
	if v.StartTLS != "" {
		plain = startTLSSession
	}
	if v.TLS == nil {
		var n int64
		if v.Timing.StartTLSMs > 0 {
			n += plain
		}
		if v.Timing.TLSMs > 0 {
			n += tlsHandshake
		}
		return n
	}
	return int64(max(len(v.Versions), 1)) * (tlsHandshake + plain)
}

// refusedUnsent reports whether a task that ended with code and no data was
// refused before it sent anything.
func refusedUnsent(code proto.ErrorCode) bool {
	switch code {
	case proto.CodeBlockedByPolicy, proto.CodeInvalidParams, proto.CodeUnsupported:
		return true
	}
	return false
}

// maxBytes bounds the traffic of a task that ended without data and was not
// refused before sending (refusedUnsent). One whose target name did not
// resolve sent only the lookup. Otherwise the parameters bound it: every probe
// sent and answered, a DNS query tried twice over UDP and once over TCP, an
// HTTP request that got as far as the handshake (a request that got a response
// has data).
func maxBytes(p proto.Params, code proto.ErrorCode) int64 {
	switch p.(type) {
	case *proto.DNSParams:
		return 3 * dnsExchange
	case *proto.PollutionParams:
		return dnsExchange
	}
	if code == proto.CodeDNSFailed {
		return dnsExchange
	}
	switch v := p.(type) {
	case *proto.HTTPParams:
		if strings.HasPrefix(v.URL, "https://") {
			return httpExchange + tlsHandshake
		}
		return httpExchange
	case *proto.APIParams:
		n := httpExchange + requestBytes(v)
		if strings.HasPrefix(v.URL, "https://") {
			n += tlsHandshake
		}
		return n
	case *proto.PingParams:
		return int64(2*v.Count) * int64(v.SizeBytes+packetOverhead)
	case *proto.TCPingParams:
		return int64(v.Count) * 5 * packetOverhead
	case *proto.TraceParams:
		return int64(v.MaxHops*v.Queries) * 2 * packetOverhead
	case *proto.MTRParams:
		return int64(v.MaxHops*v.Rounds) * 2 * packetOverhead
	case *proto.DoHParams:
		return tlsHandshake + int64(v.Count)*encQuery
	case *proto.DoTParams:
		return tlsHandshake + int64(v.Count)*encQuery
	case *proto.TLSParams:
		return tlsHandshake + startTLSSession
	}
	return 0 // streams always carry data
}
