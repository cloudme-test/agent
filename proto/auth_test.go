package proto

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestAuthMessageFormat(t *testing.T) {
	got := string(AuthMessage("nAbc", "NONCE"))
	if got != "cmt-auth-v1\nnAbc\nNONCE" {
		t.Fatalf("AuthMessage = %q", got)
	}
}

func TestSignVerify(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	if len(nonce) < 40 {
		t.Fatalf("nonce too short: %q", nonce)
	}
	a := Auth{NodeID: "nAbc", Nonce: nonce, Signature: SignAuth(priv, "nAbc", nonce)}
	if !VerifyAuth(pub, a) {
		t.Fatal("valid signature rejected")
	}
	for name, bad := range map[string]Auth{
		"other node":  {NodeID: "nXyz", Nonce: nonce, Signature: a.Signature},
		"other nonce": {NodeID: "nAbc", Nonce: nonce + "x", Signature: a.Signature},
		"garbage sig": {NodeID: "nAbc", Nonce: nonce, Signature: "!!!"},
		"empty sig":   {NodeID: "nAbc", Nonce: nonce},
	} {
		if VerifyAuth(pub, bad) {
			t.Errorf("%s: accepted", name)
		}
	}
	if VerifyAuth(nil, a) {
		t.Error("nil public key accepted")
	}
}

func TestNoncesDiffer(t *testing.T) {
	a, _ := NewNonce()
	b, _ := NewNonce()
	if a == b {
		t.Fatal("two nonces are equal")
	}
}

// The probe path and the probe signature are byte for byte those of the
// center (bus.ProbeAuthMessage; golden values copied from its test of the
// same name), and a probe signature and a session signature are never
// interchangeable.
func TestProbeAuthIsDomainSeparated(t *testing.T) {
	if RTTProbePath != "/v1/rtt-probe" {
		t.Fatalf("RTTProbePath = %q", RTTProbePath)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const node, nonce = "nAbc", "1800000000123.hk.Zm9v"
	if got := string(ProbeAuthMessage(node, nonce)); got != "cmt-rtt-probe-v1\nnAbc\n1800000000123.hk.Zm9v" {
		t.Fatalf("ProbeAuthMessage = %q", got)
	}
	probeSig := SignProbeAuth(priv, node, nonce)
	sessionSig := SignAuth(priv, node, nonce)
	if !VerifyProbeAuth(pub, node, nonce, probeSig) {
		t.Fatal("a probe signature does not verify as a probe")
	}
	if VerifyProbeAuth(pub, node, nonce, sessionSig) {
		t.Fatal("a session signature verifies as a probe")
	}
	if VerifyAuth(pub, Auth{NodeID: node, Nonce: nonce, Signature: probeSig}) {
		t.Fatal("a probe signature verifies as a session login")
	}
	// The same, spelled out with the raw messages: a signature over one message
	// never verifies against the other.
	if ed25519.Verify(pub, AuthMessage(node, nonce), ed25519.Sign(priv, ProbeAuthMessage(node, nonce))) ||
		ed25519.Verify(pub, ProbeAuthMessage(node, nonce), ed25519.Sign(priv, AuthMessage(node, nonce))) {
		t.Fatal("the probe and session messages are interchangeable")
	}
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	for name, ok := range map[string]bool{
		"another key":      VerifyProbeAuth(otherPub, node, nonce, probeSig),
		"another node":     VerifyProbeAuth(pub, "nXyz", nonce, probeSig),
		"another nonce":    VerifyProbeAuth(pub, node, nonce+"x", probeSig),
		"not base64":       VerifyProbeAuth(pub, node, nonce, "%%%"),
		"short signature":  VerifyProbeAuth(pub, node, nonce, base64.StdEncoding.EncodeToString(make([]byte, 32))),
		"short public key": VerifyProbeAuth(pub[:16], node, nonce, probeSig),
		"nil public key":   VerifyProbeAuth(nil, node, nonce, probeSig),
		"empty signature":  VerifyProbeAuth(pub, node, nonce, ""),
	} {
		if ok {
			t.Errorf("%s verified", name)
		}
	}
}

// Review D3: the node ID and the nonce are single-line tokens of a fixed
// alphabet and length, so that no two (nodeID, nonce) pairs give the same
// message. Signing refuses other inputs (an empty signature, which never
// verifies), and verifying refuses them even with a signature over the raw
// message. The limits never refuse what the center sends: node IDs are at most
// 40 alphanumerics, challenge nonces "<ms>.<gateway>.<base64url>" at most 160
// bytes (server bus.AuthNonce).
func TestAuthInputsAreSingleLineTokens(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	random, _ := NewNonce()
	good := []struct{ node, nonce string }{
		{"nAbc", random},
		{"nAbc", "1800000000123.hk.Zm9v-_x"},
		{"n" + strings.Repeat("a", 63), strings.Repeat("a", 160)}, // the limits: 64 and 160 bytes
	}
	for _, g := range good {
		sig := SignAuth(priv, g.node, g.nonce)
		if sig == "" || !VerifyAuth(pub, Auth{NodeID: g.node, Nonce: g.nonce, Signature: sig}) {
			t.Errorf("session %q %q: valid input refused", g.node, g.nonce)
		}
		if p := SignProbeAuth(priv, g.node, g.nonce); p == "" || !VerifyProbeAuth(pub, g.node, g.nonce, p) {
			t.Errorf("probe %q %q: valid input refused", g.node, g.nonce)
		}
	}
	bad := map[string]struct{ node, nonce string }{
		"newline in node":   {"a\nb", "c"},
		"newline in nonce":  {"a", "b\nc"},
		"empty node":        {"", random},
		"empty nonce":       {"nAbc", ""},
		"long node":         {strings.Repeat("n", 65), random},
		"long nonce":        {"nAbc", strings.Repeat("a", 161)},
		"space in nonce":    {"nAbc", "a b"},
		"dot in node":       {"n.Abc", random},
		"non-ASCII in node": {"nä", random},
		"NUL in nonce":      {"nAbc", "a\x00b"},
	}
	for name, b := range bad {
		if sig := SignAuth(priv, b.node, b.nonce); sig != "" {
			t.Errorf("%s: SignAuth signed it", name)
		}
		if sig := SignProbeAuth(priv, b.node, b.nonce); sig != "" {
			t.Errorf("%s: SignProbeAuth signed it", name)
		}
		raw := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, AuthMessage(b.node, b.nonce)))
		if VerifyAuth(pub, Auth{NodeID: b.node, Nonce: b.nonce, Signature: raw}) {
			t.Errorf("%s: VerifyAuth accepted it", name)
		}
		rawProbe := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, ProbeAuthMessage(b.node, b.nonce)))
		if VerifyProbeAuth(pub, b.node, b.nonce, rawProbe) {
			t.Errorf("%s: VerifyProbeAuth accepted it", name)
		}
	}
	// The ambiguity itself: these two pairs have the same bytes.
	if string(AuthMessage("a\nb", "c")) != string(AuthMessage("a", "b\nc")) {
		t.Fatal("test premise: the messages should collide")
	}
}

// The challenge nonce has a fixed format, part of the protocol, because the
// agent reads the issuing gateway out of it before it signs:
//
//	<issue time: unix ms, 1-15 digits, > 0> "." <gateway ID: 2-40 of [0-9A-Za-z]> "." <random: [0-9A-Za-z_-]+>
//
// at most MaxNonceBytes. The center's bus.AuthNonce produces it (checked by a
// server test that imports this package).
func TestNonceFormat(t *testing.T) {
	random, _ := NewNonce()
	issued := time.UnixMilli(1800000000123)
	n := FormatNonce(issued, "hk", random)
	if n != "1800000000123.hk."+random {
		t.Fatalf("FormatNonce = %q", n)
	}
	if ms, gw, ok := ParseNonce(n); !ok || ms != 1800000000123 || gw != "hk" || !ValidNonce(n) {
		t.Fatalf("ParseNonce(%q) = %d %q %v", n, ms, gw, ok)
	}
	long := FormatNonce(time.UnixMilli(999999999999999), strings.Repeat("G", 40), random)
	if _, gw, ok := ParseNonce(long); !ok || gw != strings.Repeat("G", 40) || len(long) > MaxNonceBytes {
		t.Fatalf("the longest nonce (%d bytes) does not parse", len(long))
	}
	for _, bad := range []string{
		"", random, "1800000000123.hk", "1800000000123..abc", ".hk.abc", "x1.hk.abc", "-1.hk.abc", "0.hk.abc",
		"1800000000123.h.abc", "1800000000123." + strings.Repeat("g", 41) + ".abc", "1800000000123.h-k.abc",
		"1800000000123.hk.a.b", "1800000000123.hk.a b", "1800000000123.hk.", "1234567890123456.hk.abc",
		"1800000000123.hk." + strings.Repeat("a", MaxNonceBytes),
	} {
		if _, gw, ok := ParseNonce(bad); ok {
			t.Errorf("ParseNonce(%q) accepted it (gateway %q)", bad, gw)
		}
	}
}
