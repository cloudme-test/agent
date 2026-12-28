package proto

import (
	"encoding/json"
	"math"
	"slices"
)

// Platform is where the agent runs.
type Platform string

const (
	PlatformLinux   Platform = "linux"
	PlatformDocker  Platform = "docker"
	PlatformOpenWrt Platform = "openwrt"
	PlatformMerlin  Platform = "merlin"
	// PlatformAndroid is a rooted Android phone (v1.5): the linux server build,
	// started by a Magisk module.
	PlatformAndroid Platform = "android"
	// PlatformMacOS is a Mac with macOS 13 or later: a darwin build of its own
	// (arm64 or amd64), started by launchd. Hello.OS is "darwin" there.
	PlatformMacOS Platform = "macos"
)

// Arch is the canonical name of the agent build's CPU architecture. The names
// cover every build target (including the MIPS float ABI and ARM version, which
// GOARCH alone does not tell) and are part of the signed upgrade message, so each
// spelling is fixed here.
//
// The agent never derives its Arch from runtime.GOARCH: the string is injected
// at build time into agent/version (-ldflags "-X go.cloud.me/test-agent/version.Arch=mipsle_softfloat")
// and sent verbatim in Hello.Arch and RegisterRequest.Arch.
type Arch string

const (
	ArchAMD64    Arch = "amd64"
	ArchARM64    Arch = "arm64"
	ArchARMv7    Arch = "armv7"
	ArchARMv6    Arch = "armv6"
	ArchMIPS     Arch = "mips_softfloat"
	ArchMIPSLE   Arch = "mipsle_softfloat"
	ArchMIPS64   Arch = "mips64"
	ArchMIPS64LE Arch = "mips64le"
	ArchRISCV64  Arch = "riscv64"
	Arch386      Arch = "386"
)

// AllArches lists every canonical architecture name.
func AllArches() []Arch {
	return []Arch{ArchAMD64, ArchARM64, ArchARMv7, ArchARMv6, ArchMIPS, ArchMIPSLE,
		ArchMIPS64, ArchMIPS64LE, ArchRISCV64, Arch386}
}

// Valid reports whether a is a canonical architecture name.
func (a Arch) Valid() bool {
	for _, x := range AllArches() {
		if a == x {
			return true
		}
	}
	return false
}

// Capability is a feature the agent can use on this host.
type Capability string

const (
	CapICMP4     Capability = "icmp4"
	CapICMP6     Capability = "icmp6"
	CapIPv4      Capability = "ipv4"
	CapIPv6      Capability = "ipv6"
	CapRawSocket Capability = "raw_socket" // needed by trace and mtr for every probe protocol (ICMP answers are read from a raw socket)
	CapHTTP3     Capability = "http3"
	CapDNSTCP    Capability = "dns_tcp"
	// CapDoH and CapDoT say the agent has the encrypted DNS probes (1.2.0 and
	// later report both on every host). They act as the version gate of
	// KindDoH and KindDoT through RequiredCapabilities.
	CapDoH Capability = "doh"
	CapDoT Capability = "dot"
	// CapDoQ says the agent has the DNS over QUIC probe: only builds with the
	// http3 tag (the server builds) have it. It is the version and build gate
	// of KindDoQ through RequiredCapabilities.
	CapDoQ Capability = "doq"
	// CapDNSSynthetic says the agent reports a system resolver's answer from
	// a fake-IP range with its records and DNSResult.Synthetic instead of
	// failing (agents 1.3.0 and later, every build). The center sends a full
	// recursion DNS task on the system resolver only to agents that report
	// it: an older agent fails such a task where the one-time name answers
	// from that range.
	CapDNSSynthetic Capability = "dns_synthetic"
)

// MaxBufferedTaskIDs bounds Hello.BufferedTasks.
const MaxBufferedTaskIDs = 256

// Hello is the first frame of a session.
type Hello struct {
	ProtocolVersion int      `json:"protocol_version"`
	NodeID          string   `json:"node_id"`
	AgentVersion    string   `json:"agent_version"`
	Platform        Platform `json:"platform"`
	OS              string   `json:"os"`
	Arch            Arch     `json:"arch"` // build-time constant, see Arch
	// Channel is the release channel the owner chose (CMT_CHANNEL, default
	// stable). The gateway offers upgrades by it right after welcome: a stable
	// node gets stable releases, a beta node the newer of beta and stable.
	Channel      string       `json:"channel" jsonschema:"enum=stable,enum=beta"`
	CPUModel     string       `json:"cpu_model,omitempty"`
	MemTotalMB   int          `json:"mem_total_mb"`
	Capabilities []Capability `json:"capabilities"`
	// BufferedTasks lists task IDs whose results the agent still holds without a
	// result_ack (produced while disconnected, or sent but not confirmed), oldest
	// first and at most MaxBufferedTaskIDs of them, so the hello stays far below
	// the 16 KiB a gateway reads before the handshake. Only results the agent
	// still holds are listed: not acknowledged, not expired (task deadline plus
	// 10 minutes) and not dropped because the buffer was full (the oldest go
	// first). IDs longer than 40 bytes or containing characters outside
	// [0-9A-Za-z_-] are not listed (the hello must stay below 16 KiB and need no
	// escaping); they are still resent after welcome.
	// Right after welcome the agent resends every unconfirmed result once, also
	// those beyond the listed ones. Delivery is at-least-once, so gateways and
	// consumers must de-duplicate results by task_id.
	BufferedTasks []string `json:"buffered_tasks,omitempty"`
	// LastUpgrade reports an upgrade that did not stick (download or verification
	// failed, the channel did not match, or the new version was rolled back). The
	// agent repeats it in every hello until a session reaches welcome, then
	// forgets it. Omitted otherwise.
	LastUpgrade *UpgradeReport `json:"last_upgrade,omitempty"`
	// NetType is the transport of the network the node runs over as the node
	// sees it (v1.5, platform android only, from Android's connectivity
	// service): cellular, wifi, ethernet or other. Other platforms omit it. The
	// center stores it to show it and decides nothing by it (nor by Emulator): a
	// node's type, rate and selection follow the ASN class of its address, for a
	// phone as for every node. A receiver treats a value that is not ValidNetType
	// as absent and keeps the session (v1.6 may add values).
	NetType string `json:"net_type,omitempty" jsonschema:"enum=cellular,enum=wifi,enum=ethernet,enum=other"`
	// Emulator says whether the Android build describes itself as an emulator
	// (v1.5, platform android only; a signal, not a proof). Omitted elsewhere.
	Emulator *bool `json:"emulator,omitempty"`
	// ReleaseKeys lists the release public keys the node currently accepts to
	// verify an upgrade (since v1.5), by fingerprint: each entry is the
	// lowercase hex SHA-256 of the 32-byte raw Ed25519 public key (64
	// characters, ValidKeyFingerprint). The head of the key chain (the newest
	// key) comes first, older keys still accepted follow; revoked keys are
	// never listed. Agents before v1.5 do not send it, and it is omitted when
	// empty.
	//
	// At most MaxReleaseKeys entries, and no fingerprint twice: a sender with
	// more accepted keys lists the first MaxReleaseKeys (the head, then the
	// newest of the older keys) and drops the rest, and hello.json allows no
	// more. A receiver that gets an array of strings with more than
	// MaxReleaseKeys entries, an entry that is not ValidKeyFingerprint or a
	// fingerprint twice ignores the whole list as if the hello had none and
	// keeps the session: the list only informs the center, and the session is
	// how a node gets the upgrade that would fix it. That holds for an array of
	// strings only: a release_keys that is not an array, or has an element that
	// is not a string, fails the decoding of the whole hello (encoding/json),
	// like any mistyped hello field; JSON null decodes as no list, and a null
	// element as "", an invalid entry. Senders encode a []string and never
	// produce any of these.
	ReleaseKeys []string `json:"release_keys,omitempty" jsonschema:"maxItems=4,pattern=^[0-9a-f]{64}$"`
	// Features lists the protocol features the agent supports beyond protocol
	// Version (since v1.5), such as FeatureHandshakePark. They are not
	// Capabilities, which are measurement abilities stored with the node and
	// shown in the public API. At most MaxFeatures entries, each 1 to
	// MaxFeatureBytes printable bytes (no space or control character; hello.json
	// says maxItems 16 and maxLength 32). A receiver ignores a feature it does
	// not know; a gateway of v1.4 or older ignores the whole field (it decodes
	// the hello without DisallowUnknownFields and checkHello does not look at
	// it). Agents before v1.5 do not send it, and it is omitted when empty.
	Features []string `json:"features,omitempty" jsonschema:"maxItems=16,maxLength=32"`
	// PackageVersion is the version of the operating system package the agent
	// program belongs to (since v1.5): the version only, without the package
	// name, such as 1.5.0-1 (ipk) or 1.5.0-r1 (apk), the one line packaging
	// writes to /usr/share/cloudme-test/package-version. AgentVersion is the
	// program running now; this is what the node goes back to: the RAM package
	// (cloudme-test-agent-tmp) fetches the program with the package's fetch.sh
	// at every boot, and the flash package (cloudme-test-agent) runs the
	// package's program again after a reboot. So a node whose package is still
	// v1.4 shows here before a release key change strands it. Both packages
	// send it and the field does not tell them apart (counted alike).
	//
	// In v1.5 only the OpenWrt packages send it (the agent reads the file on
	// platform openwrt only); nodes not installed from a system package
	// (linux, docker, android and the others) never send it. A sender whose
	// file is missing or unreadable, or whose line without its trailing
	// newline is not ValidPackageVersion, omits the field: it never sends an
	// invalid value. A receiver treats a value that is not ValidPackageVersion
	// as absent and keeps the session, never aborting the handshake for it (as
	// for ReleaseKeys); a gateway of v1.4 or older ignores the whole field (it
	// decodes the hello without DisallowUnknownFields and checkHello does not
	// look at it). That holds for a string only: a package_version of another
	// JSON type fails the decoding of the whole hello (encoding/json), like any
	// mistyped hello field, and JSON null decodes as absent; senders encode a
	// string and never produce either. hello.json says maxLength 32 and the
	// pattern of ValidPackageVersion. At most MaxPackageVersionBytes bytes, it
	// keeps the hello far below its 16 KiB and does not change how the agent
	// trims a hello that is too large (buffered_tasks first, then last_upgrade).
	PackageVersion string `json:"package_version,omitempty" jsonschema:"maxLength=32,pattern=^[0-9][0-9A-Za-z.+~_-]{0\\,31}$"`
	// ContainerEngine is the container engine the agent runs under
	// (platform.Container): ContainerDocker or ContainerPodman. The
	// platform stays docker for both (it means the container image, whatever
	// engine runs it); this field tells the engines apart for the member
	// center and the console, which show it and decide nothing by it. Omitted
	// outside a container and by agents before the field. A receiver treats a
	// value that is not ValidContainerEngine as absent and keeps the session
	// (a later version may add engines); a gateway that does not know the
	// field ignores it (it decodes the hello without DisallowUnknownFields and
	// checkHello does not look at it). Only the container image (platform
	// docker) sends it, and the directory keeps it for that platform only.
	ContainerEngine string `json:"container_engine,omitempty" jsonschema:"enum=docker,enum=podman"`
	// ContainerRootless says whether the container runs without root: true for
	// a rootless Podman container, false for any other container (rootless
	// Docker is not told apart: what it cannot do shows in Capabilities, as it
	// does for rootless Podman, which has no raw_socket). Sent with
	// ContainerEngine; omitted with it, and when a Podman agent could not tell.
	ContainerRootless *bool `json:"container_rootless,omitempty"`
	// RealLineOut is why the node was offline before this session, when that was
	// for want of the Mac's own line (platform macos, only with the owner's option
	// to use that line although a VPN is on): no_line (no Ethernet or Wi-Fi with a
	// way to the Internet), covered (a VPN's routes cover it), blocked (our
	// servers answer by the VPN and not by the line: a kill switch, a firewall or
	// the provider), no_resolver (the line has no name
	// server of its own), managed (an organisation manages the Mac), unchecked
	// (that could not be told) or old_program (the installed program does not know
	// the option). It names neither the line
	// nor the VPN. Sent in every hello until a session reaches welcome, then
	// forgotten; omitted otherwise. A receiver treats a value it does not know as
	// absent and keeps the session; a gateway that does not know the field ignores
	// it (it decodes the hello without DisallowUnknownFields).
	RealLineOut string `json:"real_line_out,omitempty" jsonschema:"enum=no_line,enum=covered,enum=blocked,enum=no_resolver,enum=managed,enum=unchecked,enum=old_program"`
}

// MaxPackageVersionBytes bounds Hello.PackageVersion; hello.json says the
// same (maxLength, and a pattern of at most 32 characters).
const MaxPackageVersionBytes = 32

// ValidPackageVersion reports whether s is a Hello.PackageVersion: 1 to
// MaxPackageVersionBytes bytes, a digit first and only [0-9A-Za-z.+~_-]
// after it, which is hello.json's pattern ^[0-9][0-9A-Za-z.+~_-]{0,31}$ (all
// ASCII, so bytes and characters count the same). A sender checks its file's
// line without the trailing newline; a receiver treats anything else as no
// package version.
func ValidPackageVersion(s string) bool {
	if len(s) == 0 || len(s) > MaxPackageVersionBytes || s[0] < '0' || s[0] > '9' {
		return false
	}
	for i := 1; i < len(s); i++ {
		switch c := s[i]; {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z',
			c == '.', c == '+', c == '~', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

// Hello.Features bounds; hello.json says the same (maxItems, and maxLength
// per entry).
const (
	MaxFeatures     = 16
	MaxFeatureBytes = 32
)

// Hello.Features values.
const (
	// FeatureHandshakePark: the agent understands park frames and the second
	// challenge of a handshake (see Park). A gateway sends park only to an
	// agent that declared it.
	FeatureHandshakePark = "handshake_park"
)

// MaxReleaseKeys bounds Hello.ReleaseKeys; hello.json says the same
// (maxItems).
const MaxReleaseKeys = 4

// ValidKeyFingerprint reports whether s is a release key fingerprint as
// Hello.ReleaseKeys carries it: exactly 64 lowercase hexadecimal characters
// (the SHA-256 of a 32-byte raw public key).
func ValidKeyFingerprint(s string) bool { return lowerHex64(s) }

// Hello.NetType values.
const (
	NetCellular = "cellular"
	NetWiFi     = "wifi"
	NetEthernet = "ethernet"
	NetOther    = "other"
)

// ValidNetType reports whether v is a Hello.NetType value.
func ValidNetType(v string) bool {
	switch v {
	case NetCellular, NetWiFi, NetEthernet, NetOther:
		return true
	}
	return false
}

// Hello.ContainerEngine values.
const (
	ContainerDocker = "docker"
	ContainerPodman = "podman"
)

// ValidContainerEngine reports whether v is a Hello.ContainerEngine value.
func ValidContainerEngine(v string) bool { return v == ContainerDocker || v == ContainerPodman }

// Outcomes of UpgradeReport.
const (
	UpgradeFailed     = "failed"      // checking, downloading or test-running the new binary failed
	UpgradeRolledBack = "rolled_back" // the new binary was installed and then rolled back
)

// Reasons of an UpgradeReport with outcome failed that concern the release key
// chain (agents of v1.5 and later). The other words are listed on
// UpgradeReport only.
const (
	// UpgradeReasonReleaseKeyConflict: the release key transition chain
	// fetched from the center forks from the chain the node has stored (one
	// key handed on to two different keys); the node keeps its own chain and
	// refuses the upgrade.
	UpgradeReasonReleaseKeyConflict = "release_key_conflict"
	// UpgradeReasonReleaseKeyRevoked: the key that signed this upgrade has been
	// revoked.
	UpgradeReasonReleaseKeyRevoked = "release_key_revoked"
)

// UpgradeReport tells the center about an upgrade that did not stick. Reason is
// a short machine-readable word: for failed bad_signature, sha256_mismatch,
// size_mismatch, download_failed, version_mismatch, bad_origin, no_arch,
// no_release_key, channel_mismatch, unsafe_bin_dir (the bin directory cannot be
// created or is writable by another local user; older agents report
// download_failed), router_restart (nothing is installed or rolled back while the
// agent would not be started again: OpenWrt 21.02 on a router that has been up
// for weeks), release_key_conflict and release_key_revoked (agents of
// v1.5 and later, UpgradeReasonReleaseKeyConflict and
// UpgradeReasonReleaseKeyRevoked); for rolled_back no_welcome, crash_loop,
// health_timeout, requested. A newer agent may send a word this list does not
// have yet: receivers keep it as sent.
type UpgradeReport struct {
	FromVersion string `json:"from_version"`
	ToVersion   string `json:"to_version"`
	Outcome     string `json:"outcome"`
	Reason      string `json:"reason"`
	// AtUnixMs is the agent's own wall clock, which may be inaccurate (routers
	// before the clock is trusted); treat it as informational only.
	AtUnixMs int64 `json:"at_unix_ms"`
}

// Challenge asks the agent to sign Nonce.
type Challenge struct {
	Nonce        string `json:"nonce"`
	ServerTimeMs int64  `json:"server_time_ms"`
}

// MinParkMs is the smallest Park.MaxMs a gateway sends; park.json says the
// same (minimum).
const MinParkMs = 1000

// Park tells an agent that the gateway holds its handshake while the center
// cannot be reached (since v1.5). A gateway sends park only to an agent whose
// hello declared FeatureHandshakePark, at two points only: after the hello
// instead of the challenge, and after the auth instead of the welcome. A held
// handshake goes on in the same connection once the center answers again;
// when the budget runs out first the gateway goes on as it would have without
// parking (after the hello: a challenge; after the auth: error internal and
// close 1013).
//
// MaxMs is the park budget this connection has left, in milliseconds: at least
// MinParkMs, and never larger than the MaxMs of an earlier park on the same
// connection. While the handshake stays held the gateway repeats park every
// 5 s with the smaller budget left (keep-alive; none once less than 1 s is
// left). Within MaxMs of a park the gateway sends a challenge or an error
// frame (keep-alive parks may come in between).
//
// After the auth, a park is followed by a second challenge with a new nonce
// and server time (or by an error frame), never by a welcome: the agent signs
// the new nonce and answers with a second auth of seq 3, and the gateway
// accepts only that nonce, then asks the directory again. A connection has at
// most one second challenge and no park after it.
//
// The agent (rules of the node, TA):
//   - It extends its handshake deadline only when it receives a park: to the
//     time of receipt plus MaxMs plus a grace of 3 s, and never beyond 25 s
//     plus 3 s of parking on this connection in total, nor beyond what is left
//     of its 25 s park budget for one round over the gateways. A later park
//     can only shorten the deadline. Without a park its deadlines are those of
//     an agent that does not declare the feature.
//   - Only on a connection that received a park does a challenge restart the
//     wait for the welcome (15 s).
//   - Protocol errors, on which the agent closes the connection: a park whose
//     max_ms is missing or below MinParkMs, a park whose MaxMs is larger than
//     the previous one's, a park after the second challenge, a challenge after
//     the auth without a park before it, and a second challenge twice.
//   - Once a round has spent its 25 s park budget, the agent no longer declares
//     FeatureHandshakePark to the remaining gateways of that round.
type Park struct {
	MaxMs int64 `json:"max_ms" jsonschema:"minimum=1000"`
}

// Auth answers a Challenge. Signature is base64 (standard encoding) of
// ed25519.Sign(priv, AuthMessage(NodeID, Nonce)).
type Auth struct {
	NodeID    string `json:"node_id"`
	Nonce     string `json:"nonce"`
	Signature string `json:"signature"`
}

// Welcome confirms authentication.
type Welcome struct {
	SessionID string     `json:"session_id"`
	GatewayID string     `json:"gateway_id"`
	Config    NodeConfig `json:"config"`
}

// NodeConfig is pushed in welcome and in config frames; each push replaces the
// previous config completely (BlockedCIDRs included: the list is small and a
// full replacement keeps the agent stateless; PolicyVersion lets the agent skip
// recompiling an unchanged list).
//
// Zero values mean "use the agent default": HeartbeatSec 0 = 25 s,
// MaxConcurrency 0 = 16 on servers / 4 on routers, MemLimitMB 0 = 48 MiB on
// routers / none on servers. An empty AllowedKinds allows every kind but the
// OfficialOnlyKinds: those run only on a node whose config names them (Allows).
//
// The owner limits set in the member center travel here too, so nodes without a
// local settings page (Asuswrt-Merlin) still honour them. The agent combines
// them with its local settings and always applies the stricter value.
// MemLimitMB is not such a limit but the Go memory limit (GOMEMLIMIT), a GC
// setting: a local setting (CMT_MEM_LIMIT_MB) replaces the center's value
// whether it is larger or smaller, and the center's value is held to
// 32..4096 MiB (on routers at most 192 MiB) before it is used.
// Senders call Normalized before encoding (required arrays must be [] not null).
type NodeConfig struct {
	HeartbeatSec   int      `json:"heartbeat_sec"`
	MaxConcurrency int      `json:"max_concurrency"`
	MemLimitMB     int      `json:"mem_limit_mb"`
	AllowedKinds   []Kind   `json:"allowed_kinds"`
	PolicyVersion  int64    `json:"policy_version"`
	BlockedCIDRs   []string `json:"blocked_cidrs"` // center blocklist, applied after resolution
	UserAgent      string   `json:"user_agent"`    // e.g. "CloudMeTest/1.0 (+https://www.cloud.me/bot)"

	// TrafficDayMB and TrafficMonthMB cap the traffic of measurements per local
	// day and calendar month in MiB; 0 = no cap. Day and month are those of the
	// node's local time zone (the owner setting CMT_TZ_OFFSET, else the system
	// zone), not WindowUTCOffsetMin, which applies only to ActiveWindows.
	// Community nodes get a default monthly cap of 30720 from the center.
	TrafficDayMB   int64 `json:"traffic_day_mb,omitempty"`
	TrafficMonthMB int64 `json:"traffic_month_mb,omitempty"`
	// ActiveWindows lists the daily windows in which the node accepts tasks,
	// evaluated at UTC offset WindowUTCOffsetMin; empty = always.
	ActiveWindows      []TimeWindow `json:"active_windows,omitempty"`
	WindowUTCOffsetMin int          `json:"window_utc_offset_min,omitempty"`

	// GatewaysRev identifies the center's current gateway list (a hash of its
	// content); empty when the center does not send one. It is sent in welcome
	// and in config frames. When it differs from the revision the agent last
	// acted on, the agent re-fetches bootstrap in the background and, if its
	// gateway left the active list or a much faster gateway appeared, moves to
	// another gateway at a random time.
	GatewaysRev string `json:"gateways_rev,omitempty"`
}

// Allows reports whether the center lets the node run kind k: AllowedKinds names
// it, or is empty and k is none of OfficialOnlyKinds.
func (c NodeConfig) Allows(k Kind) bool {
	if len(c.AllowedKinds) == 0 {
		return !slices.Contains(OfficialOnlyKinds(), k)
	}
	return slices.Contains(c.AllowedKinds, k)
}

// Normalized returns c with nil required slices replaced by empty ones.
func (c NodeConfig) Normalized() NodeConfig {
	if c.AllowedKinds == nil {
		c.AllowedKinds = []Kind{}
	}
	if c.BlockedCIDRs == nil {
		c.BlockedCIDRs = []string{}
	}
	return c
}

// TimeWindow is a daily window [StartMin, EndMin) in minutes after midnight.
// EndMin < StartMin wraps past midnight; StartMin == EndMin is the whole day.
type TimeWindow struct {
	StartMin int `json:"start_min"`
	EndMin   int `json:"end_min"`
}

// Valid reports whether both ends are within 0..1439.
func (w TimeWindow) Valid() bool {
	return w.StartMin >= 0 && w.StartMin < 1440 && w.EndMin >= 0 && w.EndMin < 1440
}

// Contains reports whether minuteOfDay (0..1439) falls inside the window.
func (w TimeWindow) Contains(minuteOfDay int) bool {
	switch {
	case w.StartMin == w.EndMin:
		return true
	case w.StartMin < w.EndMin:
		return minuteOfDay >= w.StartMin && minuteOfDay < w.EndMin
	default:
		return minuteOfDay >= w.StartMin || minuteOfDay < w.EndMin
	}
}

// Values of Heartbeat.LimitedBy.
const (
	LimitTrafficDay   = "traffic_day"
	LimitTrafficMonth = "traffic_month"
	LimitOffHours     = "off_hours"
)

// Heartbeat reports node health. MemUsedMB is the host's used memory
// (MemTotal - MemAvailable), comparable with Hello.MemTotalMB.
//
// TrafficDayBytes and TrafficMonthBytes count the traffic of measurements in the
// current local day and month, in the node's local time zone (the owner setting
// CMT_TZ_OFFSET, else the system zone; see NodeConfig.TrafficDayMB). LimitedBy is
// set while the node refuses new tasks because of an owner limit; schedulers skip
// such nodes.
type Heartbeat struct {
	Load1             float64 `json:"load1"`
	MemUsedMB         int     `json:"mem_used_mb"`
	RunningTasks      int     `json:"running_tasks"`
	BufferedBytes     int     `json:"buffered_bytes"`
	UptimeSec         int64   `json:"uptime_sec"`
	TrafficDayBytes   int64   `json:"traffic_day_bytes,omitempty"`
	TrafficMonthBytes int64   `json:"traffic_month_bytes,omitempty"`
	LimitedBy         string  `json:"limited_by,omitempty"`
	// Perf is the agent's latest self-measurement (agents 1.2 and later): sent
	// in the first heartbeat after each measurement and in the first heartbeat
	// of a session that follows one, omitted otherwise. Gateways that do not
	// know it ignore it.
	Perf *Perf `json:"perf,omitempty"`
	// DNS is the state of the node's own name servers (agents 2.4.0 and later): sent
	// in the first heartbeat of a session, after each change and about hourly,
	// omitted otherwise. Omitted says nothing about the servers. Gateways that do not
	// know it ignore it.
	DNS *DNSState `json:"dns,omitempty"`
}

// DNSStateV1 is the version of DNSState this agent sends.
const DNSStateV1 = 1

// MaxDNSServers bounds DNSState.Servers.
const MaxDNSServers = 8

// Words of a DNSServer.
const (
	DNSNetLoopback = "loopback"
	DNSNetPrivate  = "private"
	DNSNetPublic   = "public"

	DNSStateOK     = "ok"     // it answers
	DNSStateLossy  = "lossy"  // it answers, but 5 percent or more of at least 20 questions were lost
	DNSStateSilent = "silent" // it does not answer
)

// DNSState is the state of the name servers the node uses. The privacy page names
// everything it holds; whatever is added here has to be named there first. It has no
// address, not even a public one, and none of the names that were looked up.
type DNSState struct {
	Version int         `json:"v"`
	Servers []DNSServer `json:"servers"`
}

// DNSServer is one of the name servers. N is its position in the list, from 1; Net
// says whether it is on the machine itself, in a private network or public. Asked and
// Lost are the questions of the last hour and those without an answer; Ms is the
// median time of an answer, omitted when there was none.
type DNSServer struct {
	N     int     `json:"n"`
	Net   string  `json:"net" jsonschema:"enum=loopback,enum=private,enum=public"`
	State string  `json:"state" jsonschema:"enum=ok,enum=lossy,enum=silent"`
	Asked int64   `json:"asked"`
	Lost  int64   `json:"lost"`
	Ms    float64 `json:"ms,omitempty"`
}

// Bounds of a believable DNSState (WellFormed).
const (
	maxDNSCount = 10_000_000
	maxDNSMs    = 60_000
)

// WellFormed reports whether d is a state of a known version: known words, at most
// MaxDNSServers servers, each at its position, and numbers within bounds. The agent
// is not trusted: receivers drop a DNSState that is not well formed, never the frame
// that carries it.
func (d DNSState) WellFormed() bool {
	if d.Version != DNSStateV1 || len(d.Servers) > MaxDNSServers {
		return false
	}
	for i, s := range d.Servers {
		if s.N != i+1 || s.Lost < 0 || s.Lost > s.Asked || s.Asked > maxDNSCount || !(s.Ms >= 0 && s.Ms <= maxDNSMs) || // NaN fails
			!slices.Contains([]string{DNSNetLoopback, DNSNetPrivate, DNSNetPublic}, s.Net) ||
			!slices.Contains([]string{DNSStateOK, DNSStateLossy, DNSStateSilent}, s.State) {
			return false
		}
	}
	return true
}

// The versions of the self-measurement (Perf.Version). A receiver uses only
// the versions it knows: another version may measure something else under the
// same names.
//
//   - PerfV1 (agents 1.2): every field but the tail of the wake-up delay.
//   - PerfV2 (agents 1.3): the fields of v1 with the same meanings, and the
//     tail of the wake-up delay (WakeP99Micros, WakeOver1msShare), so that
//     the estimate can cover the tail where a probe still reads its answers
//     through the poller.
//
// Receivers take both (WellFormed); the centers do so before any agent sends
// v2, and PerfVersion becomes PerfV2 with the agent that measures the tail.
const (
	PerfV1 = 1
	PerfV2 = 2
	// PerfVersion is the version this agent sends (T5: v2, with the tail).
	PerfVersion = PerfV2
)

// Perf is the agent's measurement of how much its own processing adds to the
// times it reports (v1.2). The agent measures at start and about hourly,
// preferably while no task runs (a node that is never idle measures after
// at most 15 minutes of waiting), in a few hundred milliseconds, the CPU part
// at a low priority. Durations are microseconds.
//
//   - TLSMicros: CPU time of the client side of one TLS 1.3 handshake as the
//     agent's HTTP client makes it: an X25519MLKEM768 key exchange (plus the
//     X25519 share sent with it), the check of an ECDSA P-256 signature (the
//     server's CertificateVerify), parsing and checking a two-certificate
//     chain signed with RSA-2048 keys, and the handshake's key schedule and
//     record decryption; the least of several runs.
//   - ParseMicros: CPU time of reading one HTTP/1.1 response header of 16
//     lines; the least of several runs.
//   - WakeMicros, WakeP90Micros: how late the agent notices that data has
//     arrived: from the moment a kernel timer makes a file descriptor
//     readable (on macOS: from the moment a thread writes to a socket) to
//     the return of the read a parked goroutine had waiting on it, through
//     the same poller every socket read uses; median and 90th percentile.
//   - SleepP90Micros: how much later than asked a 1 ms sleep ends, 90th
//     percentile.
//   - CPUs: the CPUs the agent may run on (its CPU affinity), the scope of
//     the host's 1-minute load; Load1: that load when the measurement
//     started.
//
// Version 2 adds (zero and omitted in version 1):
//
//   - WakeP99Micros: the 99th percentile of the wake-up delay, not below
//     WakeP90Micros.
//   - WakeOver1msShare: the share of the wake-up samples later than 1 ms,
//     0 to 1.
//
// A part the platform cannot measure is 0: the wake-up delay needs macOS, or
// Linux with high-resolution timers (CLOCK_MONOTONIC at 100 µs or finer).
type Perf struct {
	Version          int     `json:"v"`
	CPUs             int     `json:"cpus"`
	TLSMicros        int64   `json:"tls_us"`
	ParseMicros      int64   `json:"parse_us"`
	WakeMicros       int64   `json:"wake_us"`
	WakeP90Micros    int64   `json:"wake_p90_us"`
	SleepP90Micros   int64   `json:"sleep_p90_us"`
	Load1            float64 `json:"load1"`
	WakeP99Micros    int64   `json:"wake_p99_us,omitempty"`
	WakeOver1msShare float64 `json:"wake_over_1ms_share,omitempty"`
}

// Bounds of a believable Perf (WellFormed). A part above MaxPerfMicros (10 s)
// is not a measurement of a working agent.
const (
	MaxPerfCPUs   = 4096
	MaxPerfMicros = 10_000_000
)

// WellFormed reports whether p is a measurement of a known version whose
// values are within bounds: Version is PerfV1 or PerfV2, CPUs is
// 1..MaxPerfCPUs, every duration is 0..MaxPerfMicros, the p90 is not below
// the median, and Load1 is a finite number ≥ 0; in version 2 the p99 is not
// below the p90 and WakeOver1msShare is 0..1, in version 1 both are 0. The
// agent is not trusted: receivers drop a Perf that is not well formed, never
// the frame that carries it.
func (p Perf) WellFormed() bool {
	switch p.Version {
	case PerfV1:
		if p.WakeP99Micros != 0 || p.WakeOver1msShare != 0 {
			return false
		}
	case PerfV2:
		if p.WakeP99Micros < p.WakeP90Micros || !(p.WakeOver1msShare >= 0 && p.WakeOver1msShare <= 1) { // NaN fails
			return false
		}
	default:
		return false
	}
	if p.CPUs < 1 || p.CPUs > MaxPerfCPUs || p.WakeP90Micros < p.WakeMicros {
		return false
	}
	for _, v := range []int64{p.TLSMicros, p.ParseMicros, p.WakeMicros, p.WakeP90Micros, p.SleepP90Micros, p.WakeP99Micros} {
		if v < 0 || v > MaxPerfMicros {
			return false
		}
	}
	return p.Load1 >= 0 && p.Load1 <= math.MaxFloat32 // NaN fails both
}

// MaxRefBytes bounds Task.Ref.
const MaxRefBytes = 64

// Task asks the agent to run one measurement. Params holds the kind-specific
// struct from params.go, already normalized and validated by the center.
//
// TestID, Kind and Ref identify the task for the center. The agent never
// interprets them: it echoes test_id, kind and ref verbatim on every ack,
// progress and result frame of the task. That lets the center attribute a
// result to its test even after a reconnect or a gateway restart, when the
// gateway no longer holds the task in memory.
//
// DeadlineUnixMs is center time. The agent does not trust its own wall clock:
// it records Challenge.ServerTimeMs together with the local monotonic instant
// the challenge arrived, derives "center now" from the monotonic clock,
// converts the deadline into a remaining duration once and then times the task
// with the monotonic clock. Result.StartedUnixMs and FinishedUnixMs are
// reported in center time too.
type Task struct {
	TaskID string `json:"task_id"`
	TestID string `json:"test_id"`
	Kind   Kind   `json:"kind"`
	// Ref is an opaque marker set by the center (for example a target index or a
	// sub-task marker), at most MaxRefBytes bytes. Empty when unused.
	Ref            string          `json:"ref,omitempty"`
	IPVersion      int             `json:"ip_version"` // 0 = any, 4 or 6
	Params         json.RawMessage `json:"params"`
	DeadlineUnixMs int64           `json:"deadline_unix_ms"`
}

// Validate checks the envelope of a task: task_id and test_id are set, Kind is an
// agent kind, Ref is at most MaxRefBytes bytes and the deadline is set. Params
// are validated separately with ParamsFor.
func (t Task) Validate() error {
	if t.TaskID == "" {
		return perr("task_id", "must not be empty")
	}
	if t.TestID == "" {
		return perr("test_id", "must not be empty")
	}
	if !t.Kind.Valid() {
		return perr("kind", "unknown kind %q", t.Kind)
	}
	if len(t.Ref) > MaxRefBytes {
		return perr("ref", "longer than %d bytes", MaxRefBytes)
	}
	if t.DeadlineUnixMs <= 0 {
		return perr("deadline_unix_ms", "must be positive")
	}
	return nil
}

// Ack tells whether the agent accepted a task. A refusal (Accepted false, Code
// set) is immediately followed by a Result with StatusRejected and the same Code,
// so every task still ends with exactly one result. "Immediately" means the
// agent sends no other frame for that task in between; frames of other tasks
// and heartbeats may be interleaved.
//
// TestID, Kind and Ref are echoed verbatim from the Task (see Task).
type Ack struct {
	TaskID   string    `json:"task_id"`
	TestID   string    `json:"test_id"`
	Kind     Kind      `json:"kind"`
	Ref      string    `json:"ref,omitempty"`
	Accepted bool      `json:"accepted"`
	Code     ErrorCode `json:"code,omitempty"`
}

// Progress streams intermediate data: a TraceHop, an MTRRound or a Sample.
//
// Progress frames are live-only: the gateway forwards them to browsers on a best
// effort basis and nobody persists them. Everything that must survive is in the
// final Result (for stream kinds StreamResult.Samples holds every sample).
//
// TestID, Kind and Ref are echoed verbatim from the Task (see Task).
type Progress struct {
	TaskID string          `json:"task_id"`
	TestID string          `json:"test_id"`
	Kind   Kind            `json:"kind"`
	Ref    string          `json:"ref,omitempty"`
	Step   int             `json:"step"`
	Data   json.RawMessage `json:"data"`
}

// Result is the final frame for a task. Every task the agent receives ends with
// exactly one Result, including refused tasks (StatusRejected) and cancelled
// ones (StatusCancelled). Data holds the kind-specific result struct from
// results.go when Status is ok and may hold partial data otherwise; for stream
// kinds it always holds a StreamResult with the samples taken so far, whatever
// the status (ok, cancelled, timeout, failed), and only a rejected result has
// no data.
//
// StatusRejected is reserved for a task the agent refused before accepting it
// (ack accepted:false, then this result with the same code). An accepted task
// never ends rejected: a target found blocked after acceptance (a name that
// resolves to a private address, a redirect into the node's LAN, glue that
// points into a private network) ends with StatusFailed and
// CodeBlockedByPolicy, and stream kinds still carry their samples ([] when
// none).
//
// TestID, Kind and Ref are echoed verbatim from the Task (see Task), also on a
// refusal and also when the kind is one the agent does not know.
//
// The agent keeps a result until it receives a ResultAck for it, or until its
// bounded buffer is full (the oldest unconfirmed results are dropped first), or
// until the task deadline plus 10 minutes has passed (the center no longer
// accepts the result then). It resends unconfirmed results once after the next
// welcome; delivery is at-least-once, so receivers de-duplicate by TaskID.
//
// Reason (agents 1.0.1 and later) refines Code on a failed or timed-out
// result: TLS handshake reset by the peer, name not found, and so on (see
// FailReason). It is optional and never changes what Code means; it is empty
// when nothing more specific than the code is known, and on every other
// status. Receivers keep a WellFormed reason they do not know and drop a
// malformed one, never the result.
type Result struct {
	TaskID         string          `json:"task_id"`
	TestID         string          `json:"test_id"`
	Kind           Kind            `json:"kind"`
	Ref            string          `json:"ref,omitempty"`
	Status         Status          `json:"status"`
	Code           ErrorCode       `json:"code,omitempty"`
	Reason         FailReason      `json:"reason,omitempty"`
	Message        string          `json:"message,omitempty"`
	StartedUnixMs  int64           `json:"started_unix_ms"`
	FinishedUnixMs int64           `json:"finished_unix_ms"`
	Load1          float64         `json:"load1"`
	Data           json.RawMessage `json:"data,omitempty"`
}

// Cancel stops a running task; the agent still sends exactly one result with
// StatusCancelled. A cancel for an unknown or already finished task is ignored
// silently (no error frame, no result).
type Cancel struct {
	TaskID string `json:"task_id"`
}

// ResultAck tells the agent that the gateway has finished with the result of
// TaskID: it stored the result durably (JetStream acknowledged it; a result that
// JetStream reports as a duplicate counts as stored) or it refused the result
// permanently (an invalid payload, a node that is not a member of the test, a
// result later than the deadline plus grace). The agent drops the result on
// receiving it. A temporary failure (JetStream or the directory unavailable)
// gets no ack: the agent keeps the result and resends it after the next welcome.
type ResultAck struct {
	TaskID string `json:"task_id"`
}

// Upgrade asks the agent to install another version.
//
// Normal upgrade (Rollback false): the agent installs only if Version is
// strictly greater than the running version (semantic version comparison, done
// by the agent runtime), downloads URL, checks SHA256 and Size, and verifies
// Signature with VerifyUpgrade against the release public keys it accepts:
// the one built into the agent and, from v1.5, the keys the release key
// transition chain hands its trust on to (the agent lists them in
// Hello.ReleaseKeys). Signature is base64 (standard encoding) of
// ed25519.Sign(releaseKey, UpgradeMessage(u, platform, arch)) for one such key.
//
// Rollback (Rollback true): the agent switches back to the previous binary it
// kept locally, and only if that binary's version equals Version. Nothing is
// downloaded then, and URL, SHA256, Size and Signature may be left out (the JSON
// Schema requires only version when rollback is true). They name the signed build
// of Version for an agent that has lost the kept binary with a restart (OpenWrt,
// the program in memory; agents from 2.2.0 on): it downloads that build again,
// with the checks of an upgrade. A rollback frame is not signed, so the agent
// accepts it only within 7 days of installing the version it undoes, only back to
// the version that one came from, and at most once per version: a version undone
// by a rollback frame is never undone by one again.
// A release pulled later is replaced by a newer release.
//
// The download URL is not part of the signed message either: a download that
// fails blocks the version from that URL only, for an hour, so that a wrong
// URL cannot keep the release itself off the node.
type Upgrade struct {
	Version   string `json:"version"`
	Channel   string `json:"channel"` // stable | beta
	URL       string `json:"url"`
	SHA256    string `json:"sha256"` // hex
	Signature string `json:"signature"`
	Size      int64  `json:"size"`
	Rollback  bool   `json:"rollback,omitempty"`
}

// ErrorFrame is sent before the sender closes the session.
type ErrorFrame struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message,omitempty"`
}
