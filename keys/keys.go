// Package keys holds the public keys of the Cloud.me Test release process.
//
// release-ed25519.pub is the Ed25519 key that signs agent upgrades
// (proto.UpgradeMessage); its private key is kept offline by the operator. The
// file holds the standard base64 encoding of the 32-byte key on one line. Until
// the release key has been generated the file is empty and ReleasePublicKey
// returns nil, so the agent refuses every upgrade.
//
// release-ed25519-next.pub (since v1.5) is the public key of the release key
// that comes next, in the same form. It is kept offline and signs nothing yet:
// the agent only commits to it, by fingerprint (NextReleaseKeyFingerprint), so
// that a key transition link from the release key is followed only to that key
// (chain.go, Walk). release-chain.json is the key transition chain itself,
// published at /dl/keys/release-chain.json; the agent fetches it from there when
// needed and does not embed it.
//
// The other files in this directory are the public keys of the package
// repositories (cloudme-test-packages.asc for APT and RPM, cloudme-test-opkg.pub
// for opkg, cloudme-test-apk.pem for apk); they are published under
// https://www.cloud.me/dl/keys/ and are not used by the agent itself.
//
// Test builds (-tags cmt_testkey, see testkey.go) may replace the release key
// with TestKey (and its commitment with TestNextKey). Release builds never carry
// that tag, and the embedded keys are []byte so that a linker -X cannot
// overwrite them either (see releaseKey).
package keys

import (
	"crypto/ed25519"
	_ "embed"
	"encoding/base64"
	"fmt"
	"strings"
)

// releaseKey is deliberately a []byte and not a string: the linker's -X flag
// can overwrite any package-level string variable, including one filled by
// go:embed, but refuses every other type. As a []byte the embedded release key
// cannot be replaced by a build flag; the only way to trust another key is the
// cmt_testkey hook (testkey.go), which release builds never carry.
//
//go:embed release-ed25519.pub
var releaseKey []byte

// nextReleaseKey is the committed next release key (a []byte for the same
// reason as releaseKey).
//
//go:embed release-ed25519-next.pub
var nextReleaseKey []byte

// testKey and testNextKey are set only by testkey.go (build tag cmt_testkey);
// nil otherwise.
var testKey, testNextKey func() string

// noCommitment is NextReleaseKeyFingerprint's answer for a next key that does
// not parse: a commitment no key matches, so nothing is linked from the
// release key (fail closed; TestEmbeddedNextReleaseKey keeps the committed
// file valid).
const noCommitment = "invalid"

// ParseReleaseKey decodes the text form of an Ed25519 public key: standard
// base64 of the 32 key bytes, surrounding whitespace ignored.
func ParseReleaseKey(s string) (ed25519.PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return nil, fmt.Errorf("keys: release key: %w", err)
	}
	if len(b) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("keys: release key: %d bytes, want %d", len(b), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(b), nil
}

// ReleasePublicKey returns the embedded release key (or, in a cmt_testkey
// build, a non-empty TestKey), or nil when none has been committed yet. A
// malformed key also gives nil (and fails TestEmbeddedReleaseKey in CI).
func ReleasePublicKey() ed25519.PublicKey {
	src := string(releaseKey)
	if testKey != nil {
		if k := strings.TrimSpace(testKey()); k != "" {
			src = k
		}
	}
	if strings.TrimSpace(src) == "" {
		return nil
	}
	k, err := ParseReleaseKey(src)
	if err != nil {
		return nil
	}
	return k
}

// NextReleaseKeyFingerprint returns the fingerprint (Fingerprint) of the
// committed next release key: the only key a link from the release key may
// hand on to. It is "" when none is committed (any key may then be linked) and
// a value no key matches when the committed one does not parse.
//
// In a cmt_testkey build that trusts a non-empty TestKey, the commitment is
// TestNextKey's ("" when unset) instead: the committed next key belongs to the
// committed release key.
func NextReleaseKeyFingerprint() string {
	src := string(nextReleaseKey)
	if testKey != nil && strings.TrimSpace(testKey()) != "" {
		src = ""
		if testNextKey != nil {
			src = testNextKey()
		}
	}
	if strings.TrimSpace(src) == "" {
		return ""
	}
	k, err := ParseReleaseKey(src)
	if err != nil {
		return noCommitment
	}
	return Fingerprint(k)
}

// EmbeddedRoot is where this build's key chain walk starts (Walk): the release
// key and the fingerprint of the key it commits to. Its Key is nil when the
// build has no release key.
func EmbeddedRoot() Root {
	return Root{Key: ReleasePublicKey(), Next: NextReleaseKeyFingerprint()}
}
