package proto

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
)

const testSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func testUpgrade() Upgrade {
	return Upgrade{
		Version: "v1.2.3", Channel: "stable",
		URL:    "https://www.cloud.me/dl/agent/v1.2.3/cloudme-test-agent-v1.2.3-router-mipsle_softfloat",
		SHA256: testSHA, Size: 4096,
	}
}

func TestUpgradeMessageFormat(t *testing.T) {
	got := string(UpgradeMessage(testUpgrade(), PlatformOpenWrt, ArchMIPSLE))
	want := "cmt-upgrade-v1\nv1.2.3\nstable\nopenwrt\nmipsle_softfloat\n" + testSHA + "\n4096"
	if got != want {
		t.Fatalf("UpgradeMessage = %q, want %q", got, want)
	}
}

func TestUpgradeSignVerify(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	u := testUpgrade()
	u.Signature, err = SignUpgrade(priv, u, PlatformLinux, ArchAMD64)
	if err != nil {
		t.Fatal(err)
	}
	want := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, UpgradeMessage(u, PlatformLinux, ArchAMD64)))
	if u.Signature != want {
		t.Fatal("SignUpgrade must sign exactly UpgradeMessage")
	}
	if !VerifyUpgrade(pub, u, PlatformLinux, ArchAMD64) {
		t.Fatal("valid upgrade signature rejected")
	}
	if VerifyUpgrade(pub, u, PlatformOpenWrt, ArchAMD64) || VerifyUpgrade(pub, u, PlatformLinux, ArchMIPS) {
		t.Fatal("signature accepted for another platform or arch")
	}

	// Every signed field must be bound by the signature.
	mutations := map[string]func(Upgrade, Platform, Arch) (Upgrade, Platform, Arch){
		"version":  func(u Upgrade, p Platform, a Arch) (Upgrade, Platform, Arch) { u.Version = "v1.2.4"; return u, p, a },
		"channel":  func(u Upgrade, p Platform, a Arch) (Upgrade, Platform, Arch) { u.Channel = "beta"; return u, p, a },
		"platform": func(u Upgrade, p Platform, a Arch) (Upgrade, Platform, Arch) { return u, PlatformDocker, a },
		"arch":     func(u Upgrade, p Platform, a Arch) (Upgrade, Platform, Arch) { return u, p, ArchARM64 },
		"sha256": func(u Upgrade, p Platform, a Arch) (Upgrade, Platform, Arch) {
			u.SHA256 = strings.Repeat("f", 64)
			return u, p, a
		},
		"size": func(u Upgrade, p Platform, a Arch) (Upgrade, Platform, Arch) { u.Size++; return u, p, a },
	}
	for name, mutate := range mutations {
		bu, bp, ba := mutate(u, PlatformLinux, ArchAMD64)
		if ValidateUpgrade(bu) != nil {
			t.Fatalf("mutation %s produced an invalid upgrade; the test must change only signed data", name)
		}
		if VerifyUpgrade(pub, bu, bp, ba) {
			t.Errorf("changed %s: accepted", name)
		}
	}

	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	if VerifyUpgrade(otherPub, u, PlatformLinux, ArchAMD64) {
		t.Error("different public key accepted")
	}
	if VerifyUpgrade(nil, u, PlatformLinux, ArchAMD64) {
		t.Error("nil public key accepted")
	}
	for name, sig := range map[string]string{
		"garbage": "!!!", "short": base64.StdEncoding.EncodeToString([]byte("too short")), "empty": "",
	} {
		bad := u
		bad.Signature = sig
		if VerifyUpgrade(pub, bad, PlatformLinux, ArchAMD64) {
			t.Errorf("%s signature accepted", name)
		}
	}
}

func TestVerifyUpgradeRejectsRollback(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	u := testUpgrade()
	if u.Signature, err = SignUpgrade(priv, u, PlatformLinux, ArchAMD64); err != nil {
		t.Fatal(err)
	}
	u.Rollback = true // rollbacks are unsigned by design and must never pass VerifyUpgrade
	if VerifyUpgrade(pub, u, PlatformLinux, ArchAMD64) {
		t.Fatal("rollback upgrade passed VerifyUpgrade")
	}
}

// What SignUpgrade refuses: a malformed key, a rollback, an unknown platform
// or arch, and every field ValidateUpgrade rejects.
func TestSignUpgradeRejects(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	with := func(f func(*Upgrade)) Upgrade { u := testUpgrade(); f(&u); return u }
	cases := []struct {
		name     string
		priv     ed25519.PrivateKey
		u        Upgrade
		platform Platform
		arch     Arch
	}{
		{"short key", priv[:10], testUpgrade(), PlatformLinux, ArchAMD64},
		{"rollback", priv, with(func(u *Upgrade) { u.Rollback = true }), PlatformLinux, ArchAMD64},
		{"unknown platform", priv, testUpgrade(), Platform("windows"), ArchAMD64},
		{"platform newline", priv, testUpgrade(), Platform("linux\nx"), ArchAMD64},
		{"unknown arch", priv, testUpgrade(), PlatformLinux, Arch("x86_64")},
		{"arch newline", priv, testUpgrade(), PlatformLinux, Arch("amd64\n")},
		{"channel", priv, with(func(u *Upgrade) { u.Channel = "nightly" }), PlatformLinux, ArchAMD64},
		{"empty version", priv, with(func(u *Upgrade) { u.Version = "" }), PlatformLinux, ArchAMD64},
		{"newline in version", priv, with(func(u *Upgrade) { u.Version = "v1.2.3\nstable" }), PlatformLinux, ArchAMD64},
		{"DEL in version", priv, with(func(u *Upgrade) { u.Version = "v1.2.3\x7f" }), PlatformLinux, ArchAMD64},
		{"uppercase sha256", priv, with(func(u *Upgrade) { u.SHA256 = strings.Repeat("AB", 32) }), PlatformLinux, ArchAMD64},
		{"short sha256", priv, with(func(u *Upgrade) { u.SHA256 = "ab12" }), PlatformLinux, ArchAMD64},
		{"zero size", priv, with(func(u *Upgrade) { u.Size = 0 }), PlatformLinux, ArchAMD64},
		{"empty hostname", priv, with(func(u *Upgrade) { u.URL = "https://:443/dl/x" }), PlatformLinux, ArchAMD64},
	}
	for _, c := range cases {
		if _, err := SignUpgrade(c.priv, c.u, c.platform, c.arch); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
}

func TestValidateUpgrade(t *testing.T) {
	if err := ValidateUpgrade(func() Upgrade { u := testUpgrade(); u.Signature = "x"; return u }()); err != nil {
		t.Fatalf("valid upgrade rejected: %v", err)
	}
	if err := ValidateUpgrade(Upgrade{Version: "v1.0.0", Rollback: true}); err != nil {
		t.Fatalf("rollback needs only a version: %v", err)
	}
	bad := map[string]func(*Upgrade){
		"version newline":    func(u *Upgrade) { u.Version = "v1.2.3\nbeta" },
		"version not semver": func(u *Upgrade) { u.Version = "latest" },
		"channel":            func(u *Upgrade) { u.Channel = "nightly" },
		"channel control":    func(u *Upgrade) { u.Channel = "stable\x00" },
		"http url":           func(u *Upgrade) { u.URL = "http://www.cloud.me/dl/x" },
		"relative url":       func(u *Upgrade) { u.URL = "/dl/x" },
		"empty hostname":     func(u *Upgrade) { u.URL = "https://:443/dl/x" },
		"empty host":         func(u *Upgrade) { u.URL = "https:///dl/x" },
		"url credentials":    func(u *Upgrade) { u.URL = "https://a:b@www.cloud.me/dl/x" },
		"url control":        func(u *Upgrade) { u.URL = "https://www.cloud.me/dl/x\r\n" },
		"sha upper":          func(u *Upgrade) { u.SHA256 = strings.ToUpper(testSHA) },
		"sha short":          func(u *Upgrade) { u.SHA256 = "ab12" },
		"size zero":          func(u *Upgrade) { u.Size = 0 },
		"size huge":          func(u *Upgrade) { u.Size = MaxUpgradeBytes + 1 },
		"no signature":       func(u *Upgrade) { u.Signature = "" },
	}
	for name, mutate := range bad {
		u := testUpgrade()
		u.Signature = "x"
		mutate(&u)
		if ValidateUpgrade(u) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if ValidateUpgrade(Upgrade{Version: "v1.0.0\n", Rollback: true}) == nil {
		t.Error("rollback with a control character in Version accepted")
	}
}

func TestUpgradeRollbackWire(t *testing.T) {
	b, err := Encode(TypeUpgrade, 0, Upgrade{Version: "v1.0.0", Rollback: true})
	if err != nil {
		t.Fatal(err)
	}
	f, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	u, err := Payload[Upgrade](f)
	if err != nil {
		t.Fatal(err)
	}
	if !u.Rollback || u.Version != "v1.0.0" {
		t.Fatalf("upgrade = %+v", u)
	}
	// rollback is omitted when false so older gateways/agents see no new key.
	b, err = Encode(TypeUpgrade, 0, testUpgrade())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "rollback") {
		t.Fatalf("rollback key present on a normal upgrade: %s", b)
	}
}

// v1.5: rooted Android phones run the linux server builds as platform android;
// an upgrade signed for them is valid for android only.
func TestUpgradeSignVerifyAndroid(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	u := testUpgrade()
	if u.Signature, err = SignUpgrade(priv, u, PlatformAndroid, ArchARM64); err != nil {
		t.Fatalf("android not signable: %v", err)
	}
	if !VerifyUpgrade(pub, u, PlatformAndroid, ArchARM64) {
		t.Fatal("valid android upgrade rejected")
	}
	if VerifyUpgrade(pub, u, PlatformLinux, ArchARM64) {
		t.Fatal("an android signature must not verify for linux")
	}
	if string(PlatformAndroid) != "android" {
		t.Fatalf("PlatformAndroid = %q", PlatformAndroid)
	}
}

// macOS has builds of its own: an upgrade signed for them is valid for macos
// only, and for one architecture only.
func TestUpgradeSignVerifyMacOS(t *testing.T) {
	if string(PlatformMacOS) != "macos" {
		t.Fatalf("PlatformMacOS = %q", PlatformMacOS)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, arch := range []Arch{ArchARM64, ArchAMD64} {
		u := testUpgrade()
		if u.Signature, err = SignUpgrade(priv, u, PlatformMacOS, arch); err != nil {
			t.Fatalf("macos %s not signable: %v", arch, err)
		}
		if !VerifyUpgrade(pub, u, PlatformMacOS, arch) {
			t.Fatalf("valid macos %s upgrade rejected", arch)
		}
		other := map[Arch]Arch{ArchARM64: ArchAMD64, ArchAMD64: ArchARM64}[arch]
		if VerifyUpgrade(pub, u, PlatformLinux, arch) || VerifyUpgrade(pub, u, PlatformMacOS, other) {
			t.Fatalf("a macos %s signature must not verify for linux or for %s", arch, other)
		}
	}
	u := testUpgrade()
	if _, err := SignUpgrade(priv, u, Platform("darwin"), ArchARM64); err == nil {
		t.Fatal("the platform word is macos, not darwin")
	}
}
