package schemacheck

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.cloud.me/test-agent/proto"
)

// v1.5: hello.json carries the optional net_type, emulator and release_keys. A
// hello of a v1.4 agent (none of them) stays valid, a v1.5 hello with all of
// them is valid, and release_keys is held to proto.MaxReleaseKeys fingerprints
// of 64 lowercase hex characters.
func TestV15HelloSchema(t *testing.T) {
	v14 := `{"protocol_version":1,"node_id":"nA","agent_version":"1.4.1","platform":"linux","os":"linux","arch":"amd64",` +
		`"channel":"stable","cpu_model":"x","mem_total_mb":1024,"capabilities":["ipv4","icmp4"],"buffered_tasks":["kA"],` +
		`"last_upgrade":{"from_version":"1.4.0","to_version":"1.4.1","outcome":"failed","reason":"download_failed","at_unix_ms":1}}`
	if err := ValidateFile("hello.json", []byte(v14)); err != nil {
		t.Fatalf("v1.4 hello rejected: %v", err)
	}

	fp := func(c string) string { return strings.Repeat(c, 64) }
	keys := func(n int) string {
		list := make([]string, n)
		for i := range list {
			list[i] = `"` + fp(string("0123456789abcdef"[i])) + `"`
		}
		return "[" + strings.Join(list, ",") + "]"
	}
	v15 := func(releaseKeys string) string {
		return `{"protocol_version":1,"node_id":"nA","agent_version":"1.5.0","platform":"android","os":"linux","arch":"arm64",` +
			`"channel":"stable","mem_total_mb":4096,"capabilities":[],` +
			`"last_upgrade":{"from_version":"1.5.0","to_version":"1.5.1","outcome":"failed","reason":"` + proto.UpgradeReasonReleaseKeyRevoked + `","at_unix_ms":1},` +
			`"net_type":"cellular","emulator":false,"release_keys":` + releaseKeys + `}`
	}
	for n := 0; n <= proto.MaxReleaseKeys; n++ {
		if err := ValidateFile("hello.json", []byte(v15(keys(n)))); err != nil {
			t.Errorf("v1.5 hello with %d release keys rejected: %v", n, err)
		}
	}
	// The same through the frame validator the contract tests use.
	yes := true
	b, err := proto.Encode(proto.TypeHello, 1, proto.Hello{ProtocolVersion: 1, NodeID: "nA", AgentVersion: "1.5.0",
		Platform: proto.PlatformAndroid, OS: "linux", Arch: proto.ArchARM64, Channel: proto.ChannelBeta,
		Capabilities: []proto.Capability{}, NetType: proto.NetWiFi, Emulator: &yes, ReleaseKeys: []string{fp("a"), fp("0")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateAgentFrame(b); err != nil {
		t.Errorf("v1.5 hello frame: %v", err)
	}

	bad := map[string]string{
		"five release keys":      v15(keys(proto.MaxReleaseKeys + 1)),
		"upper case hex":         v15(`["` + fp("A") + `"]`),
		"not hex":                v15(`["` + fp("g") + `"]`),
		"63 characters":          v15(`["` + fp("a")[:63] + `"]`),
		"65 characters":          v15(`["` + fp("a") + `0"]`),
		"fingerprint with space": v15(`["` + fp("a")[:63] + ` "]`),
		"base64 key":             v15(`["AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="]`),
		"empty entry":            v15(`[""]`),
		"number entry":           v15(`[1]`),
		"null":                   v15(`null`),
		"not an array":           v15(`"` + fp("a") + `"`),
		"bad net_type":           strings.Replace(v15(keys(1)), `"net_type":"cellular"`, `"net_type":"5g"`, 1),
		"string emulator":        strings.Replace(v15(keys(1)), `"emulator":false`, `"emulator":"false"`, 1),
		"unknown field":          strings.Replace(v15(keys(1)), `"emulator":false`, `"emulator":false,"future_field":1`, 1),
	}
	for name, doc := range bad {
		if err := ValidateFile("hello.json", []byte(doc)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// maxItems and pattern as schemacheck implements them for hello.release_keys:
// maxItems counts array items only, pattern applies to strings only and, as
// in JSON Schema, is not anchored unless the pattern says so.
func TestMaxItemsAndPattern(t *testing.T) {
	v, err := Compile("inline", []byte(`{"type":"array","maxItems":2,"items":{"type":"string","pattern":"^[0-9a-f]{2}$"}}`))
	if err != nil {
		t.Fatal(err)
	}
	for doc, ok := range map[string]bool{
		`[]`: true, `["0a"]`: true, `["0a","ff"]`: true,
		`["0a","ff","00"]`: false, `["0A"]`: false, `["0a0"]`: false, `["x0a"]`: false, `[""]`: false,
	} {
		if err := v.Validate([]byte(doc)); (err == nil) != ok {
			t.Errorf("%s: err = %v, want ok %v", doc, err, ok)
		}
	}
	unanchored, _ := Compile("inline", []byte(`{"pattern":"b"}`))
	for doc, ok := range map[string]bool{`"abc"`: true, `"ac"`: false, `1`: true, `["ac"]`: true} {
		if err := unanchored.Validate([]byte(doc)); (err == nil) != ok {
			t.Errorf("unanchored %s: err = %v, want ok %v", doc, err, ok)
		}
	}
	zero, _ := Compile("inline", []byte(`{"maxItems":0}`))
	if zero.Validate([]byte(`[]`)) != nil || zero.Validate([]byte(`[1]`)) == nil || zero.Validate([]byte(`{"a":1}`)) != nil {
		t.Error("maxItems 0")
	}
}

// hello.features (at most proto.MaxFeatures entries of at most
// proto.MaxFeatureBytes characters) and the park frame (gateway → agent, seq
// 0, max_ms required and at least proto.MinParkMs).
func TestV15FeaturesAndParkSchemas(t *testing.T) {
	hello := func(features string) string {
		return `{"protocol_version":1,"node_id":"nA","agent_version":"1.5.0","platform":"linux","os":"linux","arch":"amd64",` +
			`"channel":"stable","mem_total_mb":1,"capabilities":[],"features":` + features + `}`
	}
	list := func(n, size int) string {
		items := make([]string, n)
		for i := range items {
			items[i] = `"` + strings.Repeat("f", size) + `"`
		}
		return "[" + strings.Join(items, ",") + "]"
	}
	for name, doc := range map[string]string{
		"handshake_park":                 hello(`["` + proto.FeatureHandshakePark + `"]`),
		"an unknown feature":             hello(`["handshake_park","future_feature"]`),
		"empty list":                     hello(`[]`),
		"MaxFeatures of MaxFeatureBytes": hello(list(proto.MaxFeatures, proto.MaxFeatureBytes)),
	} {
		if err := ValidateFile("hello.json", []byte(doc)); err != nil {
			t.Errorf("%s rejected: %v", name, err)
		}
	}
	for name, doc := range map[string]string{
		"one feature too many": hello(list(proto.MaxFeatures+1, 1)),
		"one byte too long":    hello(list(1, proto.MaxFeatureBytes+1)),
		"not a string":         hello(`[1]`),
		"null entry":           hello(`[null]`),
		"null list":            hello(`null`),
		"not a list":           hello(`"handshake_park"`),
	} {
		if err := ValidateFile("hello.json", []byte(doc)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}

	park := func(seq uint64, payload string) []byte {
		frame := `{"t":"park"`
		if seq != 0 {
			frame += fmt.Sprintf(`,"seq":%d`, seq)
		}
		return []byte(frame + `,"d":` + payload + `}`)
	}
	b, err := proto.Encode(proto.TypePark, 0, proto.Park{MaxMs: proto.MinParkMs})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateGatewayFrame(b); err != nil {
		t.Errorf("park at MinParkMs: %v", err)
	}
	if _, err := ValidateGatewayFrame(park(0, `{"max_ms":20000}`)); err != nil {
		t.Errorf("park of 20 s: %v", err)
	}
	for name, raw := range map[string][]byte{
		"max_ms missing":    park(0, `{}`),
		"max_ms below 1000": park(0, `{"max_ms":999}`),
		"max_ms zero":       park(0, `{"max_ms":0}`),
		"max_ms negative":   park(0, `{"max_ms":-20000}`),
		"max_ms a string":   park(0, `{"max_ms":"20000"}`),
		"max_ms a fraction": park(0, `{"max_ms":1000.5}`),
		"max_ms null":       park(0, `{"max_ms":null}`),
		"an unknown field":  park(0, `{"max_ms":20000,"x":1}`),
		"no payload":        []byte(`{"t":"park"}`),
		"a gateway seq":     park(1, `{"max_ms":20000}`),
	} {
		if _, err := ValidateGatewayFrame(raw); err == nil {
			t.Errorf("park with %s accepted: %s", name, raw)
		}
	}
	if _, err := ValidateAgentFrame(park(1, `{"max_ms":20000}`)); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Errorf("park from an agent: err = %v, want a direction error", err)
	}
}

// maxLength and minimum as schemacheck implements them for hello.features and
// park.max_ms: maxLength counts characters (not bytes) of strings only,
// minimum compares numbers exactly and ignores other values.
func TestMaxLengthAndMinimum(t *testing.T) {
	l, err := Compile("inline", []byte(`{"maxLength":2}`))
	if err != nil {
		t.Fatal(err)
	}
	for doc, ok := range map[string]bool{`""`: true, `"ab"`: true, `"éé"`: true, `"abc"`: false, `"ééé"`: false, `123`: true, `["abc"]`: true} {
		if err := l.Validate([]byte(doc)); (err == nil) != ok {
			t.Errorf("maxLength 2, %s: err = %v, want ok %v", doc, err, ok)
		}
	}
	m, err := Compile("inline", []byte(`{"type":"number","minimum":1000}`))
	if err != nil {
		t.Fatal(err)
	}
	for doc, ok := range map[string]bool{
		`1000`: true, `1000.0`: true, `1e3`: true, `20000`: true, `999`: false, `-1`: false,
		`999.99999999999999999999`: false, // a float64 comparison would round this to 1000
	} {
		if err := m.Validate([]byte(doc)); (err == nil) != ok {
			t.Errorf("minimum 1000, %s: err = %v, want ok %v", doc, err, ok)
		}
	}
	other, _ := Compile("inline", []byte(`{"minimum":1000}`))
	if err := other.Validate([]byte(`"1"`)); err != nil {
		t.Errorf("minimum on a string: %v", err)
	}
	for name, schema := range map[string]string{
		"maxLength as string": `{"maxLength":"2"}`,
		"maxLength negative":  `{"maxLength":-1}`,
		"maxLength fraction":  `{"maxLength":0.5}`,
		"minimum as string":   `{"minimum":"1000"}`,
		"minimum as null":     `{"minimum":null}`,
	} {
		v, err := Compile("inline", []byte(schema))
		if err != nil {
			t.Errorf("%s: Compile must succeed, got %v", name, err)
			continue
		}
		if err := v.Validate([]byte(`"a"`)); err == nil || !strings.Contains(err.Error(), "unsupported") {
			t.Errorf("%s: err = %v, want unsupported", name, err)
		}
	}
}

// hello.package_version is an optional string that hello.json holds to the
// rule of proto.ValidPackageVersion (maxLength 32 and its pattern, each of
// which refuses on its own); a hello without it stays valid.
func TestV15PackageVersionSchema(t *testing.T) {
	hello := func(v string) string {
		return `{"protocol_version":1,"node_id":"nA","agent_version":"1.5.0","platform":"openwrt","os":"linux","arch":"mipsle_softfloat",` +
			`"channel":"stable","mem_total_mb":128,"capabilities":[],"package_version":` + v + `}`
	}
	longest := "1" + strings.Repeat("a", proto.MaxPackageVersionBytes-1)
	badChar := "1" + strings.Repeat("a", proto.MaxPackageVersionBytes-3) + "/a" // 32 bytes, one not allowed
	for name, c := range map[string]struct {
		v  string
		ok bool
	}{
		"plain":                       {"1.5.0", true},
		"apk revision (OpenWrt)":      {"1.5.0-r1", true},
		"ipk revision (OpenWrt)":      {"1.5.0-1", true},
		"every symbol and both cases": {"1.5.0+git~rc_1-r2.Ab", true},
		"32 bytes":                    {longest, true},
		"33 allowed characters":       {longest + "a", false},
		"32 bytes, one not allowed":   {badChar, false},
		"empty":                       {"", false},
		"v first":                     {"v1.5.0", false},
		"space":                       {"1.5.0 r1", false},
		"slash":                       {"1.5/0", false},
		"newline last":                {"1.5.0\n", false},
		"non-ASCII":                   {"1.5.0é", false},
		"non-ASCII digit":             {"١.5.0", false},
		"colon":                       {"1:1.5.0", false},
	} {
		q, err := json.Marshal(c.v)
		if err != nil {
			t.Fatal(err)
		}
		if got := proto.ValidPackageVersion(c.v); got != c.ok {
			t.Fatalf("%s: proto.ValidPackageVersion(%q) = %v, want %v", name, c.v, got, c.ok)
		}
		if err := ValidateFile("hello.json", []byte(hello(string(q)))); (err == nil) != c.ok {
			t.Errorf("%s: package_version %s: err = %v, want ok %v", name, q, err, c.ok)
		}
	}

	// Each keyword of hello.json's package_version refuses on its own. Its
	// maxLength alone refuses 33 allowed characters (the pattern's {0,31}
	// bounds the length as well, so the full schema refuses them twice over);
	// its pattern alone refuses 32 bytes with one character not allowed, which
	// the maxLength accepts.
	raw, err := os.ReadFile(filepath.Join(Dir(), "hello.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties map[string]map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	pv := schema.Properties["package_version"]
	if pv["type"] != "string" || pv["maxLength"] != float64(proto.MaxPackageVersionBytes) || pv["pattern"] != `^[0-9][0-9A-Za-z.+~_-]{0,31}$` {
		t.Fatalf("hello.json package_version = %v", pv)
	}
	only := func(kw string) *Validator {
		t.Helper()
		b, err := json.Marshal(map[string]any{"type": "string", kw: pv[kw]})
		if err != nil {
			t.Fatal(err)
		}
		v, err := Compile("package_version "+kw, b)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	maxLength, pattern := only("maxLength"), only("pattern")
	for _, c := range []struct {
		name               string
		v                  string
		maxLengthOK, patOK bool
	}{
		{"32 bytes", longest, true, true},
		{"33 allowed characters", longest + "a", false, false},
		{"32 bytes, one not allowed", badChar, true, false},
	} {
		q, _ := json.Marshal(c.v)
		if err := maxLength.Validate(q); (err == nil) != c.maxLengthOK {
			t.Errorf("%s: maxLength alone: err = %v, want ok %v", c.name, err, c.maxLengthOK)
		}
		if err := pattern.Validate(q); (err == nil) != c.patOK {
			t.Errorf("%s: pattern alone: err = %v, want ok %v", c.name, err, c.patOK)
		}
	}
	for name, v := range map[string]string{"null": `null`, "number": `150`, "array": `["1.5.0"]`} {
		if err := ValidateFile("hello.json", []byte(hello(v))); err == nil {
			t.Errorf("package_version %s accepted", name)
		}
	}
	without := strings.Replace(hello(`"1.5.0"`), `,"package_version":"1.5.0"`, "", 1)
	if strings.Contains(without, "package_version") {
		t.Fatalf("not removed: %s", without)
	}
	if err := ValidateFile("hello.json", []byte(without)); err != nil {
		t.Errorf("hello without package_version rejected: %v", err)
	}

	// The same through the frame validator the contract tests use.
	b, err := proto.Encode(proto.TypeHello, 1, proto.Hello{ProtocolVersion: 1, NodeID: "nA", AgentVersion: "1.5.0",
		Platform: proto.PlatformOpenWrt, OS: "linux", Arch: proto.ArchMIPSLE, Channel: proto.ChannelStable,
		Capabilities: []proto.Capability{}, PackageVersion: "1.5.0-r1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateAgentFrame(b); err != nil {
		t.Errorf("v1.5 hello frame with package_version: %v", err)
	}
}

// The hello of a Mac: platform macos, os darwin, one of two architectures.
func TestHelloMacOS(t *testing.T) {
	for _, arch := range []proto.Arch{proto.ArchARM64, proto.ArchAMD64} {
		b, err := proto.Encode(proto.TypeHello, 1, proto.Hello{ProtocolVersion: 1, NodeID: "nA", AgentVersion: "2.2.0",
			Platform: proto.PlatformMacOS, OS: "darwin", Arch: arch, Channel: proto.ChannelStable,
			Capabilities: []proto.Capability{}})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), `"platform":"macos","os":"darwin","arch":"`+string(arch)+`"`) {
			t.Errorf("frame: %s", b)
		}
		if _, err := ValidateAgentFrame(b); err != nil {
			t.Errorf("macos %s hello frame: %v", arch, err)
		}
	}
}
