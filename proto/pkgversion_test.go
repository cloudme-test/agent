package proto

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// packageVersionPattern is hello.json's pattern for package_version (the
// jsonschema tag on Hello.PackageVersion); schemacheck's
// TestV15PackageVersionSchema checks the schema file itself against
// ValidPackageVersion.
var packageVersionPattern = regexp.MustCompile(`^[0-9][0-9A-Za-z.+~_-]{0,31}$`)

// ValidPackageVersion takes 1 to 32 bytes, a digit first and only
// [0-9A-Za-z.+~_-] after it, exactly what hello.json's pattern takes.
func TestValidPackageVersion(t *testing.T) {
	if MaxPackageVersionBytes != 32 {
		t.Fatalf("MaxPackageVersionBytes = %d: hello.json's maxLength and pattern (the jsonschema tag on Hello.PackageVersion) must change with it",
			MaxPackageVersionBytes)
	}
	longest := "1" + strings.Repeat("a", MaxPackageVersionBytes-1)
	badChar := "1" + strings.Repeat("a", MaxPackageVersionBytes-3) + "/a" // 32 bytes, one not allowed
	if len(longest) != MaxPackageVersionBytes || len(badChar) != MaxPackageVersionBytes {
		t.Fatalf("the 32-byte cases have %d and %d bytes", len(longest), len(badChar))
	}
	for name, c := range map[string]struct {
		s  string
		ok bool
	}{
		"plain":                     {"1.5.0", true},
		"apk revision (OpenWrt)":    {"1.5.0-r1", true},
		"ipk revision (OpenWrt)":    {"1.5.0-1", true},
		"one digit":                 {"0", true},
		"32 bytes":                  {longest, true},
		"empty":                     {"", false},
		"33 allowed bytes":          {longest + "a", false}, // the length bound only
		"32 bytes, one not allowed": {badChar, false},       // the characters only
		"v first":                   {"v1.5.0", false},
		"letter first":              {"r1", false},
		"dot first":                 {".1.5", false},
		"dash first":                {"-1.5.0", false},
		"space inside":              {"1.5.0 r1", false},
		"space first":               {" 1.5.0", false},
		"space last":                {"1.5.0 ", false},
		"slash":                     {"1.5/0", false},
		"newline last":              {"1.5.0\n", false},
		"newline inside":            {"1.5.0\n1.4.0", false},
		"carriage return":           {"1.5.0\r", false},
		"tab":                       {"1.5.0\t", false},
		"nul":                       {"1.5.0\x00", false},
		"colon (epoch)":             {"1:1.5.0", false},
		"package name":              {"cloudme-test-agent 1.5.0", false},
		"non-ASCII letter":          {"1.5.0é", false},
		"non-ASCII digit first":     {"١.5.0", false},
		"full-width digit first":    {"１.5.0", false},
		"invalid UTF-8":             {"1.5.0\xff", false},
	} {
		if got := ValidPackageVersion(c.s); got != c.ok {
			t.Errorf("%s: ValidPackageVersion(%q) = %v, want %v", name, c.s, got, c.ok)
		}
		if got := packageVersionPattern.MatchString(c.s); got != c.ok {
			t.Errorf("%s: the schema pattern on %q = %v, want %v", name, c.s, got, c.ok)
		}
	}

	// Every byte, first and second: the rule (a digit first, then
	// [0-9A-Za-z.+~_-]), ValidPackageVersion and the schema pattern agree.
	const rest = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz.+~_-"
	for i := 0; i < 256; i++ {
		b := string([]byte{byte(i)})
		for _, c := range []struct {
			pos string
			s   string
			ok  bool
		}{
			{"first", b + "1", i >= '0' && i <= '9'},
			{"second", "1" + b + "1", i < 0x80 && strings.IndexByte(rest, byte(i)) >= 0},
		} {
			if got := ValidPackageVersion(c.s); got != c.ok {
				t.Errorf("byte 0x%02x %s: ValidPackageVersion(%q) = %v, want %v", i, c.pos, c.s, got, c.ok)
			}
			if got := packageVersionPattern.MatchString(c.s); got != c.ok {
				t.Errorf("byte 0x%02x %s: the schema pattern on %q = %v, want %v", i, c.pos, c.s, got, c.ok)
			}
		}
	}
}

// hello.package_version is omitted when empty (agents before v1.5 and nodes
// not installed from a system package never send it), carries the value as is
// on the wire, and a v1.4 hello decodes with it empty. Decoding does not check
// the value: a receiver tests ValidPackageVersion and treats anything else as
// absent.
func TestHelloPackageVersion(t *testing.T) {
	b, err := json.Marshal(Hello{Channel: ChannelStable, Capabilities: []Capability{}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "package_version") {
		t.Errorf("an empty package version is on the wire: %s", b)
	}

	b, err = Encode(TypeHello, 1, Hello{ProtocolVersion: Version, NodeID: "nA", AgentVersion: "1.5.0", Platform: PlatformOpenWrt,
		OS: "linux", Arch: ArchMIPSLE, Channel: ChannelStable, Capabilities: []Capability{}, PackageVersion: "1.5.0-r1"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"package_version":"1.5.0-r1"`) {
		t.Fatalf("package_version not on the wire: %s", b)
	}
	f, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Payload[Hello](f)
	if err != nil || back.PackageVersion != "1.5.0-r1" || back.Platform != PlatformOpenWrt {
		t.Fatalf("round trip = %+v, %v", back, err)
	}

	// A v1.4 hello has none.
	v14 := `{"protocol_version":1,"node_id":"nA","agent_version":"1.4.1","platform":"openwrt","os":"linux","arch":"mipsle_softfloat",` +
		`"channel":"stable","mem_total_mb":128,"capabilities":["ipv4"]}`
	var h Hello
	if err := json.Unmarshal([]byte(v14), &h); err != nil || h.PackageVersion != "" {
		t.Fatalf("v1.4 hello: package_version %q, %v", h.PackageVersion, err)
	}

	hello := func(v string) string { return strings.TrimSuffix(v14, "}") + `,"package_version":` + v + `}` }
	// An invalid string decodes as sent; ValidPackageVersion is how a receiver
	// drops it.
	for _, bad := range []string{"v1.4.0", "1.5.0 r1", "1.5.0\n", strings.Repeat("1", MaxPackageVersionBytes+1)} {
		q, _ := json.Marshal(bad)
		var h Hello
		if err := json.Unmarshal([]byte(hello(string(q))), &h); err != nil || h.PackageVersion != bad || ValidPackageVersion(h.PackageVersion) {
			t.Errorf("package_version %q: decoded %q, %v; want it as sent and not valid", bad, h.PackageVersion, err)
		}
	}
	// As the field's documentation says: JSON null decodes as absent, any
	// other JSON type fails the whole hello's decoding.
	var withNull Hello
	if err := json.Unmarshal([]byte(hello(`null`)), &withNull); err != nil || withNull.PackageVersion != "" {
		t.Errorf("package_version null: %q, %v; want absent", withNull.PackageVersion, err)
	}
	for _, bad := range []string{`150`, `1.5`, `true`, `["1.5.0"]`, `{"v":"1.5.0"}`} {
		var h Hello
		if err := json.Unmarshal([]byte(hello(bad)), &h); err == nil {
			t.Errorf("package_version %s decoded: %q", bad, h.PackageVersion)
		}
	}
}
