package proto

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

const authDomain = "cmt-auth-v1"

// MaxIDBytes bounds a node, task or test ID (ValidID). The center's IDs are at
// most 40 characters.
const MaxIDBytes = 64

// MaxNonceBytes bounds a challenge nonce (ValidNonce). The center's nonces are
// "<unix ms>.<gateway ID>.<43 characters of base64url>", at most 160 bytes.
const MaxNonceBytes = 160

// ValidID reports whether s can be a node, task or test ID: 1 to MaxIDBytes
// bytes of [0-9A-Za-z_-].
func ValidID(s string) bool { return token(s, MaxIDBytes, false) }

// ValidNonce reports whether s can be a challenge nonce: 1 to MaxNonceBytes
// bytes of [0-9A-Za-z._-] (base64url and dots).
func ValidNonce(s string) bool { return token(s, MaxNonceBytes, true) }

func token(s string, max int, dot bool) bool {
	if len(s) == 0 || len(s) > max {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '_', c == '-':
		case c == '.' && dot:
		default:
			return false
		}
	}
	return true
}

// # Challenge nonces
//
// The nonce of a challenge is part of the protocol:
//
//	nonce   = issued "." gateway "." random
//	issued  = the issue time, unix milliseconds in decimal: 1 to 15 digits, > 0
//	gateway = the issuing gateway's ID as the bootstrap lists it
//	          (GatewayInfo.ID): 2 to 40 characters of [0-9A-Za-z]
//	random  = at least one character of [0-9A-Za-z_-] (NewNonce: 43 characters
//	          of unpadded base64url)
//
// at most MaxNonceBytes in all. The agent signs the nonce, so the gateway and
// the issue time are inside its signature. The center accepts a signature only
// through the gateway the nonce names, within two minutes of the issue time,
// and once. And the agent signs only a nonce that names the gateway it dialed,
// so that a compromised gateway cannot pass the node another gateway's
// challenge and log in there as the node; see ParseNonce. The center's
// bus.AuthNonce produces this format (a server test checks that it matches
// FormatNonce byte for byte).

// FormatNonce returns the challenge nonce that the gateway gatewayID issues at
// issued, random being NewNonce().
func FormatNonce(issued time.Time, gatewayID, random string) string {
	return strconv.FormatInt(issued.UnixMilli(), 10) + "." + gatewayID + "." + random
}

// ParseNonce returns the issue time (unix milliseconds) and the gateway ID of a
// challenge nonce in the format above; ok is false for any other string.
func ParseNonce(nonce string) (issuedMs int64, gatewayID string, ok bool) {
	if !ValidNonce(nonce) {
		return 0, "", false
	}
	issued, rest, ok1 := strings.Cut(nonce, ".")
	gw, random, ok2 := strings.Cut(rest, ".")
	if !ok1 || !ok2 || len(issued) == 0 || len(issued) > 15 || len(gw) < 2 || len(gw) > 40 ||
		random == "" || strings.Contains(random, ".") {
		return 0, "", false
	}
	for i := 0; i < len(issued); i++ {
		if issued[i] < '0' || issued[i] > '9' {
			return 0, "", false
		}
	}
	for i := 0; i < len(gw); i++ {
		switch c := gw[i]; {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		default:
			return 0, "", false
		}
	}
	ms, err := strconv.ParseInt(issued, 10, 64)
	if err != nil || ms <= 0 {
		return 0, "", false
	}
	return ms, gw, true
}

// AuthMessage is the exact byte string an agent signs to answer a challenge.
// The node ID and the nonce are single-line tokens (ValidID, ValidNonce), so no
// two pairs give the same message; SignAuth and VerifyAuth refuse others.
func AuthMessage(nodeID, nonce string) []byte {
	return []byte(authDomain + "\n" + nodeID + "\n" + nonce)
}

// SignAuth signs a challenge for nodeID. It returns "" (which never verifies)
// when nodeID is not ValidID or nonce is not ValidNonce.
func SignAuth(priv ed25519.PrivateKey, nodeID, nonce string) string {
	if !ValidID(nodeID) || !ValidNonce(nonce) {
		return ""
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, AuthMessage(nodeID, nonce)))
}

// VerifyAuth checks an Auth frame against the node's registered public key. It
// checks the signature only. To stop replays the caller must also check that
// a.Nonce is the nonce issued on this connection and has not been accepted
// before, and that a.NodeID equals the node_id of this session's hello (the
// center's gateway checks the first and last, its node directory verifies the
// signature and that the nonce is used once). Probe connections (the gateway's
// rtt-probe endpoint, RTTProbePath) sign a different message, ProbeAuthMessage
// below, and are checked with VerifyProbeAuth; VerifyAuth must never accept them.
//
// A node ID that is not ValidID or a nonce that is not ValidNonce never
// verifies.
func VerifyAuth(pub ed25519.PublicKey, a Auth) bool {
	if len(pub) != ed25519.PublicKeySize || !ValidID(a.NodeID) || !ValidNonce(a.Nonce) {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(a.Signature)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(pub, AuthMessage(a.NodeID, a.Nonce), sig)
}

// RTTProbePath is the URL path of the RTT probe connection on a gateway's
// domain listener and on its IP-direct listener. An agent builds the URL from
// an entry of Bootstrap.Gateways: its url with the trailing /v1/ws replaced by
// RTTProbePath, or wss://<addr>/v1/rtt-probe for an IP-direct address (checked
// against cert_pin). The fallback (FallbackURL) serves no probes.
const RTTProbePath = "/v1/rtt-probe"

// probeAuthDomain separates probe signatures from session signatures.
const probeAuthDomain = "cmt-rtt-probe-v1"

// ProbeAuthMessage is the exact byte string an agent signs to answer the
// challenge of an RTT probe connection:
//
//	"cmt-rtt-probe-v1\n" + nodeID + "\n" + nonce
//
// A probe is answered with the same auth frame as a session (Auth: node_id,
// nonce, signature), but the signature is Ed25519 over ProbeAuthMessage, not
// over AuthMessage. The two messages differ in their first line, so a probe
// signature never logs a session in and a session signature never answers a
// probe: a gateway that collects the probe answers of every node gains
// nothing it could use to put a node online elsewhere. The center verifies
// probes with VerifyProbeAuth and sessions with VerifyAuth. The bytes are the
// same as the center's bus.ProbeAuthMessage.
func ProbeAuthMessage(nodeID, nonce string) []byte {
	return []byte(probeAuthDomain + "\n" + nodeID + "\n" + nonce)
}

// SignProbeAuth signs the challenge of a probe connection for nodeID (base64,
// standard encoding), like SignAuth does for a session, and refuses the same
// inputs ("").
func SignProbeAuth(priv ed25519.PrivateKey, nodeID, nonce string) string {
	if !ValidID(nodeID) || !ValidNonce(nonce) {
		return ""
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, ProbeAuthMessage(nodeID, nonce)))
}

// VerifyProbeAuth checks a probe answer against the node's registered public
// key, with the same key, input and signature checks as VerifyAuth.
func VerifyProbeAuth(pub ed25519.PublicKey, nodeID, nonce, sigB64 string) bool {
	if len(pub) != ed25519.PublicKeySize || !ValidID(nodeID) || !ValidNonce(nonce) {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(pub, ProbeAuthMessage(nodeID, nonce), sig)
}

// NewNonce returns 32 random bytes encoded as unpadded base64url (43 chars).
func NewNonce() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
