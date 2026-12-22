//go:build cmt_testkey

package keys

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func TestTestKeyReplacesReleaseKey(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	old := TestKey
	t.Cleanup(func() { TestKey = old })
	TestKey = base64.StdEncoding.EncodeToString(pub)
	if k := ReleasePublicKey(); !k.Equal(pub) {
		t.Fatalf("ReleasePublicKey() = %x, want the test key", k)
	}
	TestKey = "!!!"
	if ReleasePublicKey() != nil {
		t.Fatal("malformed test key must give nil")
	}
}

// A test build that trusts TestKey commits to TestNextKey (nothing when
// unset), never to the committed next key of the release key.
func TestTestNextKeyGoesWithTestKey(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	next, _, _ := ed25519.GenerateKey(rand.Reader)
	oldKey, oldNext := TestKey, TestNextKey
	t.Cleanup(func() { TestKey, TestNextKey = oldKey, oldNext })
	embedded := Fingerprint(parseKeyOrNil(string(nextReleaseKey)))

	TestKey, TestNextKey = "", base64.StdEncoding.EncodeToString(next)
	if got := NextReleaseKeyFingerprint(); got != embedded {
		t.Fatalf("without TestKey: %q, want the committed next key %q", got, embedded)
	}
	TestKey, TestNextKey = base64.StdEncoding.EncodeToString(pub), ""
	if got := NextReleaseKeyFingerprint(); got != "" {
		t.Fatalf("TestKey without TestNextKey commits to %q, want nothing", got)
	}
	TestNextKey = base64.StdEncoding.EncodeToString(next)
	if r := EmbeddedRoot(); !r.Key.Equal(pub) || r.Next != Fingerprint(next) {
		t.Fatalf("EmbeddedRoot() = %x %q", r.Key, r.Next)
	}
	TestNextKey = "!!!"
	if got := NextReleaseKeyFingerprint(); got == "" || lowerHex64(got) {
		t.Fatalf("a malformed TestNextKey gives %q: it must commit to no key", got)
	}
}

func parseKeyOrNil(s string) ed25519.PublicKey {
	k, _ := ParseReleaseKey(s)
	return k
}
