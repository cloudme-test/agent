package proto

// Paths of the agent endpoints on the center (https://www.cloud.me).
const (
	RegisterPath  = "/api/agent/register"
	BootstrapPath = "/api/agent/bootstrap"
)

// Query parameters of BootstrapPath.
const (
	QueryPlatform = "platform"
	QueryArch     = "arch"
	QueryVersion  = "version"
	QueryChannel  = "channel"
)

// RegisterRequest is POSTed by a new agent to https://www.cloud.me/api/agent/register.
// PublicKey is the base64 (standard encoding) Ed25519 public key generated on first start.
type RegisterRequest struct {
	Token        string   `json:"token"`
	PublicKey    string   `json:"public_key"`
	AgentVersion string   `json:"agent_version"`
	Platform     Platform `json:"platform"`
	OS           string   `json:"os"`
	Arch         Arch     `json:"arch"` // build-time constant, see Arch
}

// RegisterResponse returns the node ID assigned by the center.
type RegisterResponse struct {
	NodeID string `json:"node_id"`
}

// Bootstrap is returned by
//
//	GET https://www.cloud.me/api/agent/bootstrap?platform=&arch=&version=&channel=
//
// where platform and arch are the agent's Platform and Arch, version its
// AgentVersion and channel its release channel (stable | beta).
//
// The agent measures latency to every listed gateway and tries them in this
// order: every gateway's domain URL (fastest first), then every gateway's
// IP-direct address (GatewayInfo.Addrs, fastest first, certificate pinned by
// GatewayInfo.CertPin), then FallbackURL (proxied by Cloudflare). The list
// holds the currently active gateways only and can change at any time; the
// agent must not assume a fixed set of IDs.
//
// Bootstrap is also how an agent that is too old to speak the current protocol
// gets upgraded: it cannot talk to a gateway at all after a protocol bump, so no
// upgrade frame can reach it. When the caller's version is below the
// recommended or minimum version, the response carries MinAgentVersion and
// Upgrade, a signed upgrade for the caller's own platform, arch and channel.
// If the agent's version is below MinAgentVersion it must apply Upgrade before
// it connects to a gateway. It verifies Upgrade with VerifyUpgrade against the
// release public keys it accepts (the one built into the agent and, from v1.5,
// the keys the release key transition chain hands its trust on to; see
// Hello.ReleaseKeys) and installs it only when Upgrade.Version is strictly
// greater than the running version; an upgrade that fails either check is
// ignored. A bootstrap Upgrade is always a normal signed upgrade (Rollback is
// never set). After a protocol_version error from a gateway the agent fetches
// bootstrap again (see the package comment).
type Bootstrap struct {
	Gateways    []GatewayInfo `json:"gateways"`
	FallbackURL string        `json:"fallback_url"` // wss://agent.cloud.me/v1/ws
	// MinAgentVersion is the lowest agent version the center still accepts. Omitted
	// when the center sets no minimum.
	MinAgentVersion string `json:"min_agent_version,omitempty"`
	// Upgrade is present when the caller is older than the recommended or minimum
	// version and a build for its platform, arch and channel exists.
	Upgrade *Upgrade `json:"upgrade,omitempty"`
}

// GatewayInfo describes one regional gateway. The center returns only the
// ACTIVE gateways of its gateway registry, plus FallbackURL. The initial
// registry is hk, eu, us, sg and la, but IDs are lowercase alphanumeric slugs
// (e.g. "hk", "jp") and the list may grow or shrink at any time.
type GatewayInfo struct {
	ID     string `json:"id"`     // lowercase alphanumeric slug, e.g. "hk", "jp"
	URL    string `json:"url"`    // e.g. "wss://gw-hk.cloud.me/v1/ws"
	Region string `json:"region"` // informational, e.g. "hk"
	// Addrs are the gateway's IP-direct endpoints "IP:port" (IPv6 in brackets,
	// e.g. "[2001:db8::1]:8443"; port 8443 in production). The agent dials
	// wss://<addr>/v1/ws without SNI and accepts only a certificate whose public
	// key matches CertPin; it uses them after every domain URL failed.
	Addrs []string `json:"addrs,omitempty"`
	// CertPin is the standard base64 (with padding) of the SHA-256 of the
	// IP-direct certificate's SubjectPublicKeyInfo (DER). Without a pin the agent
	// never uses Addrs.
	CertPin string `json:"cert_pin,omitempty"`
}

// Normalized returns b with a nil Gateways slice replaced by an empty one.
func (b Bootstrap) Normalized() Bootstrap {
	if b.Gateways == nil {
		b.Gateways = []GatewayInfo{}
	}
	return b
}
