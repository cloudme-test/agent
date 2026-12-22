package schemacheck

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.cloud.me/test-agent/proto"
)

func TestHelloSchema(t *testing.T) {
	ok := `{"protocol_version":1,"node_id":"nA","agent_version":"v1.0.0","platform":"linux","os":"linux","arch":"amd64","channel":"stable","mem_total_mb":1,"capabilities":[]}`
	if err := ValidateFile("hello.json", []byte(ok)); err != nil {
		t.Fatalf("valid hello rejected: %v", err)
	}
	bad := map[string]string{
		"null array":    strings.Replace(ok, `"capabilities":[]`, `"capabilities":null`, 1),
		"missing field": strings.Replace(ok, `"node_id":"nA",`, ``, 1),
		"extra field":   strings.Replace(ok, `"os":"linux"`, `"os":"linux","x":1`, 1),
		"fraction":      strings.Replace(ok, `"protocol_version":1`, `"protocol_version":1.5`, 1),
		"wrong type":    strings.Replace(ok, `"node_id":"nA"`, `"node_id":7`, 1),
		"trailing":      ok + `{}`,
		"bad channel":   strings.Replace(ok, `"channel":"stable"`, `"channel":"nightly"`, 1),
		"no channel":    strings.Replace(ok, `"channel":"stable",`, ``, 1),
	}
	for name, doc := range bad {
		if err := ValidateFile("hello.json", []byte(doc)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRefIntoDefs(t *testing.T) {
	cfg := `{"heartbeat_sec":25,"max_concurrency":4,"mem_limit_mb":0,"allowed_kinds":[],"policy_version":1,"blocked_cidrs":[],"user_agent":"x","traffic_month_mb":30720,"active_windows":[{"start_min":0,"end_min":60}]}`
	if err := ValidateFile("welcome.json", []byte(`{"session_id":"s","gateway_id":"hk","config":`+cfg+`}`)); err != nil {
		t.Fatalf("valid welcome rejected: %v", err)
	}
	badCfg := strings.Replace(cfg, `"user_agent":"x"`, `"user_agent":"x","bogus":true`, 1)
	if err := ValidateFile("welcome.json", []byte(`{"session_id":"s","gateway_id":"hk","config":`+badCfg+`}`)); err == nil {
		t.Fatal("extra field inside $ref'd NodeConfig accepted")
	}
	badWin := strings.Replace(cfg, `"end_min":60`, `"end_min":"60"`, 1)
	if err := ValidateFile("welcome.json", []byte(`{"session_id":"s","gateway_id":"hk","config":`+badWin+`}`)); err == nil {
		t.Fatal("string end_min inside a nested $ref accepted")
	}
}

// gateways_rev is an optional string in NodeConfig, so it is accepted
// standalone, inside welcome and when absent, and rejected when not a string.
func TestNodeConfigGatewaysRevSchema(t *testing.T) {
	base := `{"heartbeat_sec":25,"max_concurrency":4,"mem_limit_mb":0,"allowed_kinds":[],"policy_version":1,"blocked_cidrs":[],"user_agent":"x"`
	without := base + `}`
	with := base + `,"gateways_rev":"abc"}`
	for name, doc := range map[string]string{"without": without, "with": with} {
		if err := ValidateFile("node-config.json", []byte(doc)); err != nil {
			t.Errorf("node-config %s gateways_rev rejected: %v", name, err)
		}
		welcome := `{"session_id":"s","gateway_id":"jp","config":` + doc + `}`
		if err := ValidateFile("welcome.json", []byte(welcome)); err != nil {
			t.Errorf("welcome %s gateways_rev rejected: %v", name, err)
		}
	}
	for name, doc := range map[string]string{
		"number": base + `,"gateways_rev":7}`,
		"null":   base + `,"gateways_rev":null}`,
	} {
		if err := ValidateFile("node-config.json", []byte(doc)); err == nil {
			t.Errorf("gateways_rev as %s accepted", name)
		}
	}
}

func TestMapValues(t *testing.T) {
	base := `{"url":"https://a","status":200,"proto":"HTTP/1.1","remote_ip":"192.0.2.1","timing":{"dns_ms":0,"connect_ms":0,"tls_ms":0,"ttfb_ms":0,"download_ms":0,"total_ms":0},"body_bytes":0,"truncated":false,"speed_bps":0,"headers":%s}`
	if err := ValidateResultData(proto.KindHTTP, []byte(strings.Replace(base, "%s", `{"Server":["x"]}`, 1))); err != nil {
		t.Fatalf("valid headers rejected: %v", err)
	}
	if err := ValidateResultData(proto.KindHTTP, []byte(strings.Replace(base, "%s", `{"Server":"x"}`, 1))); err == nil {
		t.Fatal("non-array header value accepted")
	}
}

func TestStringEnum(t *testing.T) {
	v, err := Compile("inline", []byte(`{"type":"string","enum":["stable","beta"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Validate([]byte(`"beta"`)); err != nil {
		t.Fatalf("enum member rejected: %v", err)
	}
	if err := v.Validate([]byte(`"nightly"`)); err == nil {
		t.Fatal("value outside the enum accepted")
	}
	n, _ := Compile("inline", []byte(`{"enum":[1,2]}`))
	if err := n.Validate([]byte(`1`)); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("non-string enum: %v, want unsupported", err)
	}
}

func TestUnsupportedKeywordFails(t *testing.T) {
	// pattern was the example here until v1.5 supports it (hello.release_keys);
	// maxLength and minimum are supported since then too (hello.features, park).
	v, err := Compile("inline", []byte(`{"type":"string","minLength":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Validate([]byte(`"a"`)); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("err = %v, want unsupported keyword", err)
	}
}

// A keyword whose value has a shape the validator does not implement must fail
// loudly at Validate time (Compile still succeeds), never be skipped silently:
// skipping would turn a generator change into false accepts.
func TestMalformedKeywordValuesFail(t *testing.T) {
	cases := []struct{ name, schema, doc string }{
		{"type as array", `{"type":["string","null"]}`, `"a"`},
		{"type as number", `{"type":1}`, `"a"`},
		{"required as string", `{"required":"a"}`, `{}`},
		{"required with non-string", `{"required":[1]}`, `{}`},
		{"properties as array", `{"type":"object","properties":[]}`, `{}`},
		{"nested type as array", `{"properties":{"a":{"type":["string"]}}}`, `{"a":"x"}`},
		{"$ref as number", `{"$ref":1}`, `{}`},
		{"$defs as array", `{"$defs":[]}`, `{}`},
		{"items as number, empty array", `{"type":"array","items":1}`, `[]`},
		{"items as string, empty array", `{"type":"array","items":"x"}`, `[]`},
		{"items on a non-array value", `{"items":1}`, `{}`},
		{"additionalProperties as string", `{"type":"object","additionalProperties":"x"}`, `{}`},
		{"additionalProperties on a non-object value", `{"additionalProperties":"x"}`, `[]`},
		// v1.5: maxItems and pattern, checked whatever the value.
		{"maxItems as string", `{"type":"array","maxItems":"4"}`, `[]`},
		{"maxItems negative", `{"type":"array","maxItems":-1}`, `[]`},
		{"maxItems fraction", `{"type":"array","maxItems":1.5}`, `[]`},
		{"maxItems on a non-array value", `{"maxItems":"x"}`, `"a"`},
		{"pattern as number", `{"type":"string","pattern":1}`, `"a"`},
		{"pattern Go cannot compile", `{"type":"string","pattern":"^(?=a)"}`, `"a"`},
		{"pattern on a non-string value", `{"pattern":"("}`, `1`},
	}
	for _, c := range cases {
		v, err := Compile("inline", []byte(c.schema))
		if err != nil {
			t.Errorf("%s: Compile must succeed, got %v", c.name, err)
			continue
		}
		if err := v.Validate([]byte(c.doc)); err == nil || !strings.Contains(err.Error(), "unsupported") {
			t.Errorf("%s: err = %v, want an unsupported-keyword-value error", c.name, err)
		}
	}
}

func TestFrameDirections(t *testing.T) {
	hello := proto.Hello{ProtocolVersion: 1, NodeID: "nA", AgentVersion: "v1.0.0", Platform: proto.PlatformLinux,
		OS: "linux", Arch: proto.ArchAMD64, Channel: proto.ChannelStable, Capabilities: []proto.Capability{}}
	b, _ := proto.Encode(proto.TypeHello, 1, hello)
	if _, err := ValidateAgentFrame(b); err != nil {
		t.Fatalf("hello seq 1: %v", err)
	}
	b0, _ := proto.Encode(proto.TypeHello, 0, hello)
	if _, err := ValidateAgentFrame(b0); err == nil || !strings.Contains(err.Error(), "seq") {
		t.Fatalf("agent frame with seq 0: err = %v, want a seq error", err)
	}
	if _, err := ValidateGatewayFrame(b0); err == nil {
		t.Fatal("hello accepted as a gateway frame")
	}
	ch, _ := proto.Encode(proto.TypeChallenge, 0, proto.Challenge{Nonce: "n", ServerTimeMs: 1})
	if _, err := ValidateGatewayFrame(ch); err != nil {
		t.Fatalf("challenge: %v", err)
	}
	if _, err := ValidateAgentFrame(ch); err == nil {
		t.Fatal("challenge accepted as an agent frame")
	}
	ack, _ := proto.Encode(proto.TypeResultAck, 0, proto.ResultAck{TaskID: "k1"})
	if _, err := ValidateGatewayFrame(ack); err != nil {
		t.Fatalf("result_ack: %v", err)
	}
	ack1, _ := proto.Encode(proto.TypeResultAck, 1, proto.ResultAck{TaskID: "k1"})
	if _, err := ValidateAgentFrame(ack1); err == nil {
		t.Fatal("result_ack accepted as an agent frame")
	}
	t0 := proto.Task{TaskID: "k", TestID: "t", Kind: proto.KindPing, Params: []byte(`{}`), DeadlineUnixMs: 1}
	task0, _ := proto.Encode(proto.TypeTask, 0, t0)
	if _, err := ValidateGatewayFrame(task0); err != nil { // positive control: the same frame with seq 0
		t.Fatalf("task with seq 0: %v", err)
	}
	task, _ := proto.Encode(proto.TypeTask, 3, t0)
	if _, err := ValidateGatewayFrame(task); err == nil || !strings.Contains(err.Error(), "seq") {
		t.Fatalf("gateway frame with seq 3: err = %v, want a seq error", err)
	}
	f, err := ValidateAgentFrame([]byte(`{"t":"hello","seq":1,"d":{"protocol_version":1}}`))
	if err == nil || f.Type != proto.TypeHello {
		t.Fatalf("invalid payload: err=%v frame=%+v (frame must still be returned)", err, f)
	}
}

func TestEveryKindHasSchemas(t *testing.T) {
	for _, k := range proto.AllKinds() {
		name := ResultSchemaFile(k)
		if name == "" {
			t.Errorf("%s has no result schema", k)
			continue
		}
		if _, err := Load(name); err != nil {
			t.Errorf("%s: %v", k, err)
		}
	}
	if ProgressSchemaFile(proto.KindHTTP) != "" {
		t.Error("http has no progress")
	}
	if err := ValidateProgressData(proto.KindHTTP, []byte(`{}`)); err == nil {
		t.Error("ValidateProgressData must fail for a kind without progress")
	}
	hop := `{"ttl":1,"ip":"192.0.2.1","sent":1,"lost":0,"loss_pct":0,"last_ms":1,"avg_ms":1,"best_ms":1,"worst_ms":1,"stdev_ms":0}`
	if err := ValidateProgressData(proto.KindMTR, []byte(`{"round":1,"hops":[`+hop+`]}`)); err == nil {
		t.Error("MTR hop without jitter_ms accepted")
	}
}

// The helpers for Go values and files: Validate and Dir.
func TestValueHelpers(t *testing.T) {
	if _, err := os.Stat(filepath.Join(Dir(), "frame.json")); err != nil {
		t.Fatalf("Dir() = %q: %v", Dir(), err)
	}
	if err := Validate("result-tcping.json", proto.TCPingResult{ResolvedIP: "192.0.2.1",
		Stats: proto.RTTStats{RTTs: []float64{}}}); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if err := Validate("result-tcping.json", struct{ X int }{1}); err == nil {
		t.Fatal("wrong struct accepted")
	}
	if err := ValidateJSON([]byte(`{"type":"object","required":["a"]}`), []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := ValidateJSON([]byte(`{"type":"object","required":["a"]}`), []byte(`{}`)); err == nil {
		t.Fatal("missing required accepted")
	}
}

func TestDirFromEnvironment(t *testing.T) {
	// Registered before t.Setenv, so it runs after Setenv has put the ORIGINAL
	// value back (cleanups run last in, first out): the cached directory is then
	// recomputed from the original environment, whatever it held.
	t.Cleanup(findDir)
	want := t.TempDir()
	t.Setenv("CMT_SCHEMA_DIR", want)
	findDir()
	if dir != want {
		t.Fatalf("dir = %q, want %q from CMT_SCHEMA_DIR", dir, want)
	}
}

// No node of any schema file (an unreferenced $defs entry included) may use a
// keyword or keyword shape this validator lacks: Validate only looks at the
// nodes a document reaches, so without this a generator change could hide an
// unsupported keyword in a branch no test document has used yet.
func TestEverySchemaFileUsesOnlySupportedKeywords(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(Dir(), "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no schema files in %q: %v", Dir(), err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var root any
		if err := json.Unmarshal(raw, &root); err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
			continue
		}
		if err := walkSchema(root, filepath.Base(f)+"#"); err != nil {
			t.Errorf("%v", err)
		}
	}
}

func TestWalkSchemaFindsUnsupportedKeywordsAnywhere(t *testing.T) {
	cases := []struct{ name, schema, want string }{
		{"unreferenced $defs entry", `{"type":"object","$defs":{"Unused":{"type":"string","minLength":1}}}`, `"minLength"`},
		{"property", `{"properties":{"a":{"minLength":1}}}`, `"minLength"`},
		{"items", `{"type":"array","items":{"format":"date"}}`, `"format"`},
		{"additionalProperties schema", `{"additionalProperties":{"oneOf":[]}}`, `"oneOf"`},
		{"deeply nested", `{"$defs":{"A":{"properties":{"b":{"items":{"additionalProperties":{"const":1}}}}}}}`, `"const"`},
		{"malformed shape in a property", `{"properties":{"a":{"type":["string"]}}}`, "unsupported value"},
		{"node that is not a schema", `{"properties":{"a":5}}`, "invalid schema node"},
	}
	for _, c := range cases {
		var root any
		if err := json.Unmarshal([]byte(c.schema), &root); err != nil {
			t.Fatal(err)
		}
		if err := walkSchema(root, "x#"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want one mentioning %s", c.name, err, c.want)
		}
	}
	var ok any
	_ = json.Unmarshal([]byte(`{"$defs":{"A":{"type":"string","enum":["x"]}},"properties":{"a":{"$ref":"#/$defs/A"},"b":{"items":true}},"additionalProperties":false,"required":["a"],"type":"object"}`), &ok)
	if err := walkSchema(ok, "x#"); err != nil {
		t.Fatalf("supported schema rejected: %v", err)
	}
	// The gap the walk closes: validation of a document never reaches the unused entry.
	v, err := Compile("inline", []byte(`{"type":"object","$defs":{"Unused":{"minLength":1}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Validate([]byte(`{}`)); err != nil {
		t.Fatalf("Validate unexpectedly reached the unused entry: %v", err)
	}
}

// Every file the frame, result and progress tables name loads.
func TestEveryMappedSchemaLoads(t *testing.T) {
	check := func(table string, names []string) {
		if len(names) == 0 {
			t.Errorf("%s is empty", table)
		}
		for _, name := range names {
			if _, err := Load(name); err != nil {
				t.Errorf("%s: %v", table, err)
			}
		}
	}
	var agent, gateway, results, progress []string
	for _, n := range agentFrames {
		agent = append(agent, n)
	}
	for _, n := range gatewayFrames {
		gateway = append(gateway, n)
	}
	for _, n := range resultSchemas {
		results = append(results, n)
	}
	for _, n := range progressSchemas {
		progress = append(progress, n)
	}
	check("agentFrames", agent)
	check("gatewayFrames", gateway)
	check("resultSchemas", results)
	check("progressSchemas", progress)
}

// The agent's own packages must not link the test-only packages (the same
// rule as for invopop). The main program has the same check
// (TestBinaryDoesNotLinkTestOnlyPackages).
func TestAgentPackagesDoNotLinkTestOnlyPackages(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatal("go tool not available: the tests run where go is (the golang image)")
	}
	out, err := exec.Command("go", "list", "-deps", "go.cloud.me/test-agent/proto",
		"go.cloud.me/test-agent/version", "go.cloud.me/test-agent/keys").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	for _, bad := range []string{"proto/schemacheck", "proto/schemagen", "invopop"} {
		if strings.Contains(string(out), bad) {
			t.Errorf("agent packages link %s", bad)
		}
	}
}

// addrs and cert_pin are optional on every gateway entry of bootstrap.json. The
// generated schema types addrs as an array of strings, so JSON null (which
// matches no "type") is rejected, like every other wrong type.
func TestBootstrapGatewayDirectSchema(t *testing.T) {
	gw := func(extra string) string {
		return `{"gateways":[{"id":"hk","url":"wss://gw-hk.cloud.me/v1/ws","region":"hk"` + extra + `}],"fallback_url":"wss://agent.cloud.me/v1/ws"}`
	}
	for name, doc := range map[string]string{
		"without":     gw(``),
		"both":        gw(`,"addrs":["203.0.113.7:8443","[2001:db8::1]:8443"],"cert_pin":"AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="`),
		"addrs only":  gw(`,"addrs":["203.0.113.7:8443"]`),
		"pin only":    gw(`,"cert_pin":"AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="`),
		"empty addrs": gw(`,"addrs":[]`),
	} {
		if err := ValidateFile("bootstrap.json", []byte(doc)); err != nil {
			t.Errorf("%s: rejected: %v", name, err)
		}
	}
	for name, doc := range map[string]string{
		"addrs null":          gw(`,"addrs":null`),
		"addrs string":        gw(`,"addrs":"203.0.113.7:8443"`),
		"addrs number item":   gw(`,"addrs":[8443]`),
		"cert_pin number":     gw(`,"cert_pin":7`),
		"cert_pin null":       gw(`,"cert_pin":null`),
		"unknown gateway key": gw(`,"pin":"x"`),
	} {
		if err := ValidateFile("bootstrap.json", []byte(doc)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Review D7 and the review of 74b2aa77 (item 5): the schema says what
// proto.ValidateUpgrade says about which fields an upgrade has. A rollback
// ("rollback": true) needs only its version; every other upgrade needs all six
// of version, channel, url, sha256, signature and size.
func TestUpgradeSchemaMatchesValidateUpgrade(t *testing.T) {
	if err := proto.ValidateUpgrade(proto.Upgrade{Version: "v1.0.0", Rollback: true}); err != nil {
		t.Fatalf("test premise: %v", err)
	}
	full, _ := json.Marshal(proto.Upgrade{Version: "v1.0.0", Channel: "stable", URL: "https://www.cloud.me/dl/a",
		SHA256: strings.Repeat("a", 64), Signature: "c2ln", Size: 1})
	for name, doc := range map[string]string{
		"rollback without download fields": `{"version":"v1.0.0","rollback":true}`,
		"rollback with a channel":          `{"version":"v1.0.0","channel":"stable","rollback":true}`,
		"rollback as Go writes it":         `{"version":"v1.0.0","channel":"","url":"","sha256":"","signature":"","size":0,"rollback":true}`,
		"normal upgrade":                   string(full),
	} {
		if err := ValidateFile("upgrade.json", []byte(doc)); err != nil {
			t.Errorf("%s rejected: %v", name, err)
		}
	}
	for _, field := range []string{"version", "channel", "url", "sha256", "signature", "size"} {
		var m map[string]any
		_ = json.Unmarshal(full, &m)
		delete(m, field)
		doc, _ := json.Marshal(m)
		if err := ValidateFile("upgrade.json", doc); err == nil {
			t.Errorf("an upgrade without %s accepted", field)
		}
		m["rollback"] = false
		doc, _ = json.Marshal(m)
		if err := ValidateFile("upgrade.json", doc); err == nil {
			t.Errorf("an upgrade with rollback false and without %s accepted", field)
		}
	}
	for name, doc := range map[string]string{
		"no version":           `{"rollback":true}`,
		"only a version":       `{"version":"v1.0.0"}`,
		"rollback false":       `{"version":"v1.0.0","rollback":false}`,
		"rollback not boolean": `{"version":"v1.0.0","rollback":"true"}`,
		"extra field":          `{"version":"v1.0.0","rollback":true,"x":1}`,
	} {
		if err := ValidateFile("upgrade.json", []byte(doc)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// if/then/else and const, as far as the upgrade schema uses them: an if whose
// schema fails (here a const that does not match, or a missing property) sends
// the document to else, and a then/else without if, or a const that is not a
// boolean or a string, fails loudly.
func TestIfThenElseAndConst(t *testing.T) {
	v, err := Compile("inline", []byte(`{"type":"object","if":{"properties":{"r":{"const":true}},"required":["r"]},`+
		`"then":{"required":["a"]},"else":{"required":["b"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	for doc, ok := range map[string]bool{
		`{"r":true,"a":1}`: true, `{"r":true,"b":1}`: false,
		`{"r":false,"b":1}`: true, `{"r":false,"a":1}`: false,
		`{"b":1}`: true, `{"a":1}`: false,
	} {
		if err := v.Validate([]byte(doc)); (err == nil) != ok {
			t.Errorf("%s: err = %v, want ok %v", doc, err, ok)
		}
	}
	c, _ := Compile("inline", []byte(`{"const":"x"}`))
	if c.Validate([]byte(`"x"`)) != nil || c.Validate([]byte(`"y"`)) == nil || c.Validate([]byte(`1`)) == nil {
		t.Error("string const")
	}
	for name, schema := range map[string]string{
		"then without if":       `{"then":{"required":["a"]}}`,
		"else without if":       `{"else":{}}`,
		"numeric const":         `{"const":1}`,
		"if as a string":        `{"if":"x"}`,
		"unknown keyword in if": `{"if":{"minLength":1},"then":{}}`,
	} {
		v, err := Compile("inline", []byte(schema))
		if err != nil {
			t.Errorf("%s: Compile must succeed, got %v", name, err)
			continue
		}
		if err := v.Validate([]byte(`{}`)); err == nil || !strings.Contains(err.Error(), "unsupported") {
			t.Errorf("%s: err = %v, want unsupported", name, err)
		}
	}
}
