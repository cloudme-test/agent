package keys

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

// Builds since v1.5 commit to the release key that comes after the embedded
// one, K2, which is kept offline. release-ed25519-next.pub holds K2's public
// key (standard base64 of the 32 bytes, one line).
const (
	// k1Fingerprint is the fingerprint of the release key committed on
	// 2026-12-03 (release-ed25519.pub), k2Fingerprint the one of K2.
	k1Fingerprint = "55502d3163c30dad4204b1b1e25773b83fd73c7b3add957de1562dc327893f9b"
	k2Fingerprint = "d9594033df088d8eec0ea49cc24df6abdc6eb654b34ae4d1cd82f0b1903f55b4"
)

func fingerprintOf(t *testing.T, text string) string {
	t.Helper()
	k, err := ParseReleaseKey(text)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(k)
	return hex.EncodeToString(sum[:])
}

// The committed next key is one valid key on one line, never the release key
// itself, and while the release key is K1 it is K2.
func TestNextReleaseKeyFile(t *testing.T) {
	b, err := os.ReadFile("release-ed25519-next.pub")
	if err != nil {
		t.Fatalf("agent/keys/release-ed25519-next.pub: %v", err)
	}
	text := string(b)
	if text != strings.TrimSpace(text)+"\n" || strings.Count(text, "\n") != 1 {
		t.Fatalf("release-ed25519-next.pub must be one line with one newline, got %q", text)
	}
	next := fingerprintOf(t, text)
	if strings.TrimSpace(string(releaseKey)) == "" {
		t.Fatal("a next release key without a release key")
	}
	rel := fingerprintOf(t, string(releaseKey))
	if next == rel {
		t.Fatal("release-ed25519-next.pub is the release key itself")
	}
	if rel == k1Fingerprint && next != k2Fingerprint {
		t.Fatalf("release-ed25519-next.pub has fingerprint %s; while the release key is K1 it must be K2 (%s)", next, k2Fingerprint)
	}
}

// The build commits to the committed next key (TestKey unset): the agent
// follows a link from the release key only to K2.
func TestEmbeddedNextReleaseKey(t *testing.T) {
	b, err := os.ReadFile("release-ed25519-next.pub")
	if err != nil {
		t.Fatal(err)
	}
	want := fingerprintOf(t, string(b))
	if got := NextReleaseKeyFingerprint(); got != want {
		t.Fatalf("NextReleaseKeyFingerprint() = %q, want %q", got, want)
	}
	r := EmbeddedRoot()
	if r.Next != want || !r.Key.Equal(ReleasePublicKey()) {
		t.Fatalf("EmbeddedRoot() = %x %q", r.Key, r.Next)
	}
	if fingerprintOf(t, string(releaseKey)) == k1Fingerprint && r.Next != k2Fingerprint {
		t.Fatalf("the K1 build commits to %s, not K2", r.Next)
	}
}
