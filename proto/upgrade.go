package proto

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net/url"
	"strconv"

	"go.cloud.me/test-agent/version"
)

const upgradeDomain = "cmt-upgrade-v1"

// MaxUpgradeBytes bounds the size of an agent binary offered by an upgrade.
const MaxUpgradeBytes = 64 << 20

// Release channels.
const (
	ChannelStable = "stable"
	ChannelBeta   = "beta"
)

// UpgradeMessage is the exact byte string a release key signs for an upgrade
// of an agent running on platform and arch (the build-time Arch of the agent,
// never runtime.GOARCH). It binds every field that decides which binary is
// installed where, so a signature cannot be replayed for another version,
// channel, platform, architecture or file:
//
//	"cmt-upgrade-v1\n" Version "\n" Channel "\n" platform "\n" arch "\n" SHA256 "\n" Size
//
// Size is formatted in decimal. SHA256 is the hex string as carried in u.
// ValidateUpgrade guarantees that no field contains a newline.
func UpgradeMessage(u Upgrade, platform Platform, arch Arch) []byte {
	return []byte(upgradeDomain + "\n" + u.Version + "\n" + u.Channel + "\n" +
		string(platform) + "\n" + string(arch) + "\n" + u.SHA256 + "\n" +
		strconv.FormatInt(u.Size, 10))
}

// ValidateUpgrade checks the fields of u. A rollback needs only a valid Version;
// the agent ignores its other fields. A normal upgrade needs a semantic Version
// (version.Parse: only [0-9A-Za-z.-]), Channel stable or beta, an absolute https
// URL with a host name (a port alone, as in "https://:443/x", is not one) and
// without credentials or control characters, a 64-character lowercase hex
// SHA256, 0 < Size <= MaxUpgradeBytes and a non-empty Signature. Gateways (plan
// P3) call it before forwarding an upgrade; agents call it before anything else.
func ValidateUpgrade(u Upgrade) error { return validateUpgrade(u, true) }

func validateUpgrade(u Upgrade, needSignature bool) error {
	if _, err := version.Parse(u.Version); err != nil {
		return perr("version", "not a semantic version")
	}
	if u.Rollback {
		return nil
	}
	if u.Channel != ChannelStable && u.Channel != ChannelBeta {
		return perr("channel", "must be stable or beta")
	}
	if len(u.URL) > maxURLLen || hasControl(u.URL) {
		return perr("url", "too long or contains control characters")
	}
	pu, err := url.Parse(u.URL)
	// Hostname, not Host: "https://:443/x" has Host ":443" but no host name.
	if err != nil || pu.Scheme != "https" || pu.Hostname() == "" || pu.User != nil {
		return perr("url", "must be an absolute https URL without credentials")
	}
	if !lowerHex64(u.SHA256) {
		return perr("sha256", "must be 64 lowercase hex characters")
	}
	if u.Size <= 0 || u.Size > MaxUpgradeBytes {
		return perr("size", "must be 1..%d", MaxUpgradeBytes)
	}
	if needSignature && u.Signature == "" {
		return perr("signature", "must not be empty")
	}
	return nil
}

func hasControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func lowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !(s[i] >= '0' && s[i] <= '9' || s[i] >= 'a' && s[i] <= 'f') {
			return false
		}
	}
	return true
}

func validPlatform(p Platform) bool {
	switch p {
	case PlatformLinux, PlatformDocker, PlatformOpenWrt, PlatformMerlin, PlatformAndroid, PlatformMacOS:
		return true
	}
	return false
}

// SignUpgrade returns the base64 (standard encoding) release signature of u
// for an agent running on platform and arch: the value of u.Signature that
// VerifyUpgrade accepts. Only the release tooling (server/internal/release)
// calls it; the release private key is kept offline. It refuses rollbacks
// (which are unsigned by design), an unknown platform or arch, and every field
// ValidateUpgrade rejects (except the missing signature).
func SignUpgrade(priv ed25519.PrivateKey, u Upgrade, platform Platform, arch Arch) (string, error) {
	if u.Rollback {
		return "", errors.New("proto: rollback upgrades are not signed")
	}
	if len(priv) != ed25519.PrivateKeySize {
		return "", errors.New("proto: invalid release private key")
	}
	if err := validateUpgrade(u, false); err != nil {
		return "", err
	}
	if !validPlatform(platform) || !arch.Valid() {
		return "", errors.New("proto: invalid platform or arch")
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, UpgradeMessage(u, platform, arch))), nil
}

// VerifyUpgrade checks u.Signature against one release public key, pub, for an
// agent running on platform and arch (an agent tries each key it accepts, see
// Upgrade). It returns false for rollbacks (they carry no
// signature and are handled without downloading anything), for any upgrade
// whose fields fail ValidateUpgrade, and for an unknown platform or arch.
func VerifyUpgrade(pub ed25519.PublicKey, u Upgrade, platform Platform, arch Arch) bool {
	if u.Rollback || len(pub) != ed25519.PublicKeySize {
		return false
	}
	if ValidateUpgrade(u) != nil || !validPlatform(platform) || !arch.Valid() {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(u.Signature)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(pub, UpgradeMessage(u, platform, arch), sig)
}
