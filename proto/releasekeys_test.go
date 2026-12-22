package proto

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

// hello.release_keys lists the fingerprints of the release keys the node
// accepts, the head of the chain first. It is omitted when empty (agents
// before v1.5 never send it), keeps its order on the wire, and every entry is
// the lowercase hex SHA-256 of a 32-byte raw public key.
func TestHelloReleaseKeys(t *testing.T) {
	if MaxReleaseKeys != 4 {
		t.Fatalf("MaxReleaseKeys = %d: hello.json's maxItems (the jsonschema tag on Hello.ReleaseKeys) must change with it", MaxReleaseKeys)
	}
	for name, keys := range map[string][]string{"nil": nil, "empty": {}} {
		b, err := json.Marshal(Hello{Channel: ChannelStable, Capabilities: []Capability{}, ReleaseKeys: keys})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "release_keys") {
			t.Errorf("%s release keys are on the wire: %s", name, b)
		}
	}

	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(pub) // the 32-byte raw public key
	head := hex.EncodeToString(sum[:])
	older := strings.Repeat("0", 64)
	b, err := json.Marshal(Hello{Channel: ChannelStable, Capabilities: []Capability{}, ReleaseKeys: []string{head, older}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `"release_keys":["` + head + `","` + older + `"]`; !strings.Contains(string(b), want) {
		t.Fatalf("missing %s in %s", want, b)
	}
	var back Hello
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if len(back.ReleaseKeys) != 2 || back.ReleaseKeys[0] != head || back.ReleaseKeys[1] != older {
		t.Fatalf("round trip = %q", back.ReleaseKeys)
	}
	// As the field's documentation says: only an array of strings can be
	// ignored by a receiver; anything else fails the whole hello's decoding
	// (null aside: encoding/json decodes it as no list, or as "" in the list).
	for _, bad := range []string{`"` + head + `"`, `[1]`, `[true]`, `[["a"]]`, `{"a":"b"}`} {
		var h Hello
		if err := json.Unmarshal([]byte(`{"channel":"stable","capabilities":[],"release_keys":`+bad+`}`), &h); err == nil {
			t.Errorf("release_keys %s decoded: %q", bad, h.ReleaseKeys)
		}
	}
	var withNull Hello
	if err := json.Unmarshal([]byte(`{"release_keys":["`+head+`",null]}`), &withNull); err != nil ||
		len(withNull.ReleaseKeys) != 2 || ValidKeyFingerprint(withNull.ReleaseKeys[1]) {
		t.Errorf("a null entry: %q, %v; want it decoded as an invalid entry", withNull.ReleaseKeys, err)
	}

	for _, ok := range []string{head, older, strings.Repeat("f", 64), "0123456789abcdef" + strings.Repeat("a", 48)} {
		if !ValidKeyFingerprint(ok) {
			t.Errorf("%q not valid", ok)
		}
	}
	for name, bad := range map[string]string{
		"empty":          "",
		"63 characters":  head[:63],
		"65 characters":  head + "0",
		"upper case":     strings.ToUpper(strings.Repeat("ab", 32)),
		"one upper case": "A" + head[1:],
		"not hex":        "g" + head[1:],
		"0x prefix":      "0x" + head[2:],
		"space":          " " + head[1:],
		"newline":        head[:63] + "\n",
		"64 bytes utf-8": strings.Repeat("é", 32),
		"base64 key":     base64.StdEncoding.EncodeToString(pub),
		"sha512 hex":     strings.Repeat("a", 128),
	} {
		if ValidKeyFingerprint(bad) {
			t.Errorf("%s: %q valid", name, bad)
		}
	}
}

// A hello of a v1.4 agent (none of the v1.5 fields) decodes into the v1.5
// Hello without error and leaves those fields at their zero values; a field
// this package does not know is ignored, as v1.4 does for v1.5's.
func TestHelloV14ShapeDecodes(t *testing.T) {
	v14 := `{"protocol_version":1,"node_id":"nA","agent_version":"1.4.1","platform":"openwrt","os":"linux","arch":"mipsle_softfloat",` +
		`"channel":"stable","cpu_model":"MT7621","mem_total_mb":128,"capabilities":["ipv4"],"buffered_tasks":["kA"],` +
		`"last_upgrade":{"from_version":"1.4.0","to_version":"1.4.1","outcome":"failed","reason":"download_failed","at_unix_ms":1}}`
	f, err := Decode([]byte(`{"t":"hello","seq":1,"d":` + v14 + `}`))
	if err != nil {
		t.Fatal(err)
	}
	h, err := Payload[Hello](f)
	if err != nil {
		t.Fatalf("v1.4 hello: %v", err)
	}
	if h.NetType != "" || h.Emulator != nil || h.ReleaseKeys != nil {
		t.Fatalf("v1.5 fields not zero: net_type %q emulator %v release_keys %q", h.NetType, h.Emulator, h.ReleaseKeys)
	}
	if h.NodeID != "nA" || h.Platform != PlatformOpenWrt || h.Channel != ChannelStable || len(h.BufferedTasks) != 1 ||
		h.LastUpgrade == nil || h.LastUpgrade.Reason != "download_failed" {
		t.Fatalf("v1.4 fields lost: %+v", h)
	}

	newer := strings.TrimSuffix(v14, "}") + `,"release_keys":["` + strings.Repeat("a", 64) + `"],"future_field":{"x":[1]}}`
	if err := json.Unmarshal([]byte(newer), &h); err != nil {
		t.Fatalf("hello with an unknown field: %v", err)
	}
	if len(h.ReleaseKeys) != 1 {
		t.Fatalf("release_keys = %q", h.ReleaseKeys)
	}
}

// The release key reasons of UpgradeReport (v1.5) are wire words: short
// printable words like the others, so a v1.4 gateway keeps them (its
// checkUpgradeReport takes any printable reason of at most 64 bytes).
func TestReleaseKeyReasons(t *testing.T) {
	for want, got := range map[string]string{
		"release_key_conflict": UpgradeReasonReleaseKeyConflict,
		"release_key_revoked":  UpgradeReasonReleaseKeyRevoked,
	} {
		if got != want {
			t.Errorf("reason %q, want %q", got, want)
		}
		rep := UpgradeReport{FromVersion: "1.5.0", ToVersion: "1.5.1", Outcome: UpgradeFailed, Reason: got, AtUnixMs: 1}
		b, err := json.Marshal(rep)
		if err != nil {
			t.Fatal(err)
		}
		var back UpgradeReport
		if err := json.Unmarshal(b, &back); err != nil || back != rep {
			t.Errorf("round trip of %s: %+v %v", got, back, err)
		}
	}
}
