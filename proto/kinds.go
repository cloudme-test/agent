package proto

// Kind is a measurement the agent itself can execute. CDN and hijack tests are
// composed by the center from these kinds and are not agent kinds.
type Kind string

const (
	KindHTTP         Kind = "http"
	KindPing         Kind = "ping"
	KindTCPing       Kind = "tcping"
	KindDNS          Kind = "dns"
	KindTrace        Kind = "trace"
	KindMTR          Kind = "mtr"
	KindPingStream   Kind = "ping_stream"
	KindTCPingStream Kind = "tcping_stream"
	KindPollution    Kind = "pollution_probe"
	// KindDoH and KindDoT query a resolver over DNS over HTTPS (RFC 8484) and
	// DNS over TLS (RFC 7858). Their target is the resolver; the query name and
	// type are parameters (EncQuery). Agents 1.2.0 and later run them and
	// report the capabilities CapDoH and CapDoT.
	KindDoH Kind = "doh"
	KindDoT Kind = "dot"
	// KindDoQ queries a resolver over DNS over QUIC (RFC 9250). Its target is
	// "host[:port]" as for KindDoT (UDP, default port DefaultDoTPort), it
	// takes the parameters of KindDoT (DoTParams) and reports the result of
	// the encrypted DNS kinds (EncDNSResult). Agents that have the probe
	// report CapDoQ (builds with the http3 tag). A default kind since v1.3.
	KindDoQ Kind = "doq"
)

// AllKinds lists every agent kind: DefaultKinds, OptInKinds and
// OfficialOnlyKinds together.
func AllKinds() []Kind {
	return []Kind{KindHTTP, KindPing, KindTCPing, KindDNS, KindTrace, KindMTR,
		KindPingStream, KindTCPingStream, KindPollution, KindDoH, KindDoT, KindDoQ, KindTLS, KindAPI}
}

// The three classes of kinds (v1.2) decide which kinds a node runs when its
// owner has not listed the kinds it accepts (nodes.limits.allowed_kinds empty):
//
//   - DefaultKinds run on every node whose owner did not restrict the kinds.
//     A kind added here later reaches such nodes as soon as they run an agent
//     that has it (the center picks nodes by capability). An owner who listed
//     the kinds explicitly keeps exactly that list: a new kind is off until
//     the owner ticks it.
//   - OptInKinds run on a community node only when its owner listed them
//     explicitly (heavy kinds: more traffic or cost for the owner).
//   - OfficialOnlyKinds never run on community nodes.
//
// Official nodes run every kind. The center's BuildNodeConfig sends a node
// the kinds of its class; the agent itself does not know its class and checks
// NodeConfig.Allows (an older agent ignores kinds it does not know). So a node
// runs an official-only kind only when its config names it.

// DefaultKinds lists the kinds a community node runs when its owner did not
// restrict the kinds. KindDoQ is one: community nodes get a new kind on
// upgrade; its capability keeps router builds and older agents out.
func DefaultKinds() []Kind {
	return []Kind{KindHTTP, KindPing, KindTCPing, KindDNS, KindTrace, KindMTR,
		KindPingStream, KindTCPingStream, KindPollution, KindDoH, KindDoT, KindDoQ, KindTLS}
}

// OptInKinds lists the kinds a community node runs only when its owner listed
// them explicitly. None yet.
func OptInKinds() []Kind { return []Kind{} }

// OfficialOnlyKinds lists the kinds that never run on community nodes. Tasks
// that must stay on official nodes for their parameters (a DoH URL with
// credentials, an HTTP request with credentials) are routed by the center per
// task, not by kind.
//
// A new kind starts here and stays out of DefaultKinds until it is offered:
// no community node is configured for it and no owner can list it, and
// official nodes, which are configured for every kind, get its tasks only
// once their agent reports the kind's capability. The center's API refuses
// the kind on its own until then (apitypes.TestKind.Available).
//
// KindAPI is one for good: it can carry its caller's credentials.
func OfficialOnlyKinds() []Kind { return []Kind{KindAPI} }

// Valid reports whether k is an agent kind.
func (k Kind) Valid() bool {
	for _, x := range AllKinds() {
		if k == x {
			return true
		}
	}
	return false
}

// Status is the final state of one task on one node.
type Status string

const (
	StatusOK        Status = "ok"
	StatusFailed    Status = "failed"
	StatusTimeout   Status = "timeout"
	StatusCancelled Status = "cancelled"
	StatusRejected  Status = "rejected" // refused before running (policy, limits, params)
)

// ErrorCode explains a non-ok Status or a session error.
type ErrorCode string

const (
	// Task-level codes.
	CodeTimeout         ErrorCode = "timeout"
	CodeDNSFailed       ErrorCode = "dns_failed"
	CodeConnectRefused  ErrorCode = "connect_refused"
	CodeConnectFailed   ErrorCode = "connect_failed"
	CodeTLSFailed       ErrorCode = "tls_failed"
	CodeHTTPFailed      ErrorCode = "http_failed"
	CodeBlockedByPolicy ErrorCode = "blocked_by_policy"
	CodeInvalidParams   ErrorCode = "invalid_params"
	CodeNodeBusy        ErrorCode = "node_busy"
	CodeNodeLimit       ErrorCode = "node_limit_reached"
	CodeUnsupported     ErrorCode = "unsupported"
	CodeInternal        ErrorCode = "internal"
	// CodeNodeOffline is produced by the center's test lifecycle, never by an
	// agent or a gateway: no result for the task arrived by its deadline plus a
	// reconnect grace period (2 minutes, the center's NodeOfflineGrace). A
	// disconnect alone is not node_offline: the agent buffers results while
	// disconnected and resends them after reconnecting.
	CodeNodeOffline ErrorCode = "node_offline"
	// Session-level codes (sent in an error frame before closing).
	CodeAuthFailed       ErrorCode = "auth_failed"
	CodeProtocolVersion  ErrorCode = "protocol_version"
	CodeDuplicateSession ErrorCode = "duplicate_session"
	CodeNodeDisabled     ErrorCode = "node_disabled"
)

// TaskErrorCodes lists every task-level code, i.e. every code a non-ok result can
// carry. Session-level codes are not included. Each needs a UI text under
// resultCodes.<code> in ui/locales.
func TaskErrorCodes() []ErrorCode {
	return []ErrorCode{CodeTimeout, CodeDNSFailed, CodeConnectRefused, CodeConnectFailed,
		CodeTLSFailed, CodeHTTPFailed, CodeBlockedByPolicy, CodeInvalidParams, CodeNodeBusy,
		CodeNodeLimit, CodeUnsupported, CodeInternal, CodeNodeOffline, CodeStaleTask}
}
