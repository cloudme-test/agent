// Package schemacheck validates JSON documents against the protocol JSON
// Schemas in agent/proto/schema. It is the only such validator of the
// project: every contract test of the agent and of the gateway uses it.
//
// It implements exactly the keywords the generated files use: $schema, $id,
// $defs, $ref ("#/$defs/..."), type, properties, required,
// additionalProperties (boolean or schema), items, enum (string values only;
// hello.channel), const (a boolean or a string), if/then/else (upgrade.json:
// which fields a rollback needs), maxItems and pattern (hello.release_keys),
// maxLength (hello.features) and minimum (park.max_ms) and boolean schemas.
// Any other keyword is an error, so a schema that needs more support fails
// loudly. A pattern is compiled with Go's regexp (RE2) and, as in JSON Schema,
// matches anywhere in the string unless anchored; the generated patterns are
// plain anchored character classes, which mean the same in ECMA-262. maxLength
// counts characters (Unicode code points), as JSON Schema says, not bytes.
// A supported keyword whose value has a shape this validator does not
// implement (for example a non-string type or a non-array required) is an
// error too, instead of being skipped silently.
// JSON null matches no "type", which is how the schemas forbid null for
// required arrays.
//
// Tests and test tools only: the agent binary must not link it (checked with
// go list -deps, like invopop).
//
// The schema directory is, in this order: $CMT_SCHEMA_DIR; ../schema next to
// this source file (normal go test runs); the first agent/proto/schema or
// proto/schema found walking up from the working directory. Tools built with
// -trimpath must set CMT_SCHEMA_DIR.
package schemacheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"go.cloud.me/test-agent/proto"
)

var (
	dirOnce sync.Once
	dir     string
)

// Dir returns the schema directory, "" when none was found.
func Dir() string {
	dirOnce.Do(findDir)
	return dir
}

func findDir() {
	has := func(d string) bool {
		_, err := os.Stat(filepath.Join(d, "frame.json"))
		return err == nil
	}
	dir = ""
	if d := os.Getenv("CMT_SCHEMA_DIR"); d != "" {
		dir = d
		return
	}
	if _, file, _, ok := runtime.Caller(0); ok {
		if d := filepath.Join(filepath.Dir(file), "..", "schema"); has(d) {
			dir = d
			return
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return
	}
	for d := wd; ; d = filepath.Dir(d) {
		for _, rel := range []string{filepath.Join("agent", "proto", "schema"), filepath.Join("proto", "schema")} {
			if c := filepath.Join(d, rel); has(c) {
				dir = c
				return
			}
		}
		if filepath.Dir(d) == d {
			return
		}
	}
}

// Validator checks documents against one schema.
type Validator struct {
	name string
	root any
}

// Compile parses a schema document.
func Compile(name string, raw []byte) (*Validator, error) {
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("schemacheck: %s: %w", name, err)
	}
	return &Validator{name: name, root: root}, nil
}

var cache sync.Map // file name → *Validator

// Load returns the validator for a schema file such as "hello.json".
func Load(name string) (*Validator, error) {
	if v, ok := cache.Load(name); ok {
		return v.(*Validator), nil
	}
	d := Dir()
	if d == "" {
		return nil, fmt.Errorf("schemacheck: schema directory not found; set CMT_SCHEMA_DIR")
	}
	raw, err := os.ReadFile(filepath.Join(d, name))
	if err != nil {
		return nil, fmt.Errorf("schemacheck: %w", err)
	}
	v, err := Compile(name, raw)
	if err != nil {
		return nil, err
	}
	cache.Store(name, v)
	return v, nil
}

// ValidateFile validates doc against the schema file name.
func ValidateFile(name string, doc []byte) error {
	v, err := Load(name)
	if err != nil {
		return err
	}
	return v.Validate(doc)
}

// Validate marshals v and validates it against the schema file name.
func Validate(name string, v any) error {
	doc, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return ValidateFile(name, doc)
}

// ValidateJSON validates doc against an inline schema.
func ValidateJSON(schema, doc []byte) error {
	v, err := Compile("inline", schema)
	if err != nil {
		return err
	}
	return v.Validate(doc)
}

// Validate checks that doc is exactly one JSON value matching the schema.
func (v *Validator) Validate(doc []byte) error {
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	var x any
	if err := dec.Decode(&x); err != nil {
		return fmt.Errorf("%s: invalid JSON: %w", v.name, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("%s: trailing data after the JSON value", v.name)
	}
	if err := v.check(v.root, x, "$"); err != nil {
		return fmt.Errorf("%s: %w", v.name, err)
	}
	return nil
}

var knownKeywords = map[string]bool{
	"$schema": true, "$id": true, "$defs": true, "$ref": true, "type": true,
	"properties": true, "required": true, "additionalProperties": true, "items": true, "enum": true,
	"const": true, "if": true, "then": true, "else": true, "maxItems": true, "pattern": true,
	"maxLength": true, "minimum": true,
}

var patterns sync.Map // pattern source → *regexp.Regexp

// compilePattern compiles a pattern keyword once; ok is false when the value is
// not a string or not a pattern Go's regexp accepts.
func compilePattern(p any) (*regexp.Regexp, bool) {
	src, isStr := p.(string)
	if !isStr {
		return nil, false
	}
	if re, ok := patterns.Load(src); ok {
		return re.(*regexp.Regexp), true
	}
	re, err := regexp.Compile(src)
	if err != nil {
		return nil, false
	}
	patterns.Store(src, re)
	return re, true
}

// maxItemsOf returns a maxItems or maxLength keyword's value; ok is false
// unless it is a non-negative integer.
func maxItemsOf(m any) (int, bool) {
	f, isNum := m.(float64) // Compile decodes schemas without UseNumber
	if !isNum || f < 0 || f != math.Trunc(f) || f > math.MaxInt32 {
		return 0, false
	}
	return int(f), true
}

// checkMinimum compares exactly (as rationals), so a large integer near the
// bound is not rounded across it.
func checkMinimum(minimum float64, num json.Number, path string) error {
	x, ok := new(big.Rat).SetString(num.String())
	if !ok {
		return fmt.Errorf("%s: %s is not a number", path, num)
	}
	if x.Cmp(new(big.Rat).SetFloat64(minimum)) < 0 {
		return fmt.Errorf("%s: %s is less than the minimum %v", path, num, minimum)
	}
	return nil
}

// checkConst supports a const that is a boolean or a string.
func checkConst(c any, x any, path string) error {
	switch c.(type) {
	case bool, string:
	default:
		return fmt.Errorf("%s: unsupported const %v", path, c)
	}
	if x != c {
		return fmt.Errorf("%s: %s is not %v", path, describe(x), c)
	}
	return nil
}

// checkEnum supports enums of strings only (what invopop generates for the
// `jsonschema:"enum=..."` tags in agent/proto).
func checkEnum(enum any, x any, path string) error {
	list, ok := enum.([]any)
	if !ok {
		return fmt.Errorf("%s: unsupported enum %T", path, enum)
	}
	for _, e := range list {
		if _, isStr := e.(string); !isStr {
			return fmt.Errorf("%s: unsupported non-string enum value %v", path, e)
		}
	}
	if s, isStr := x.(string); isStr {
		for _, e := range list {
			if e == s {
				return nil
			}
		}
	}
	return fmt.Errorf("%s: %s is not one of %v", path, describe(x), list)
}

// checkShapes rejects a keyword whose value has a shape this validator does not
// implement, whatever the document value is. Without it check would skip the
// constraint silently (a latent false accept after a generator change).
func checkShapes(s map[string]any, path string) error {
	bad := func(kw string) error {
		return fmt.Errorf("%s: unsupported value for keyword %q: %v", path, kw, s[kw])
	}
	if v, ok := s["$defs"]; ok {
		if _, isObj := v.(map[string]any); !isObj {
			return bad("$defs")
		}
	}
	for _, kw := range []string{"$ref", "type"} {
		if v, ok := s[kw]; ok {
			if _, isStr := v.(string); !isStr {
				return bad(kw)
			}
		}
	}
	if v, ok := s["required"]; ok {
		list, isList := v.([]any)
		if !isList {
			return bad("required")
		}
		for _, r := range list {
			if _, isStr := r.(string); !isStr {
				return bad("required")
			}
		}
	}
	if v, ok := s["properties"]; ok {
		if _, isObj := v.(map[string]any); !isObj {
			return bad("properties")
		}
	}
	for _, kw := range []string{"items", "additionalProperties", "if", "then", "else"} {
		if v, ok := s[kw]; ok {
			switch v.(type) {
			case bool, map[string]any:
			default:
				return bad(kw)
			}
		}
	}
	_, hasIf := s["if"]
	for _, kw := range []string{"then", "else"} {
		if _, ok := s[kw]; ok && !hasIf {
			return fmt.Errorf("%s: unsupported keyword %q without \"if\"", path, kw)
		}
	}
	if v, ok := s["const"]; ok {
		switch v.(type) {
		case bool, string:
		default:
			return bad("const")
		}
	}
	for _, kw := range []string{"maxItems", "maxLength"} {
		if v, ok := s[kw]; ok {
			if _, valid := maxItemsOf(v); !valid {
				return bad(kw)
			}
		}
	}
	if v, ok := s["minimum"]; ok {
		if _, isNum := v.(float64); !isNum { // Compile decodes schemas without UseNumber
			return bad("minimum")
		}
	}
	if v, ok := s["pattern"]; ok {
		if _, valid := compilePattern(v); !valid {
			return bad("pattern")
		}
	}
	return nil
}

// checkKeywords rejects a schema node that uses a keyword this validator does
// not implement, or a supported keyword with an unsupported value shape.
func checkKeywords(s map[string]any, path string) error {
	for k := range s {
		if !knownKeywords[k] {
			return fmt.Errorf("%s: unsupported schema keyword %q", path, k)
		}
	}
	return checkShapes(s, path)
}

// walkSchema applies checkKeywords to s and to every schema nested in it:
// $defs entries (referenced or not), properties, items and additionalProperties.
// check only visits the nodes a document reaches, so an unsupported keyword in a
// branch no document has used yet would pass unnoticed; tests walk whole schema
// files with this instead.
func walkSchema(s any, path string) error {
	switch s := s.(type) {
	case bool:
		return nil
	case map[string]any:
		if err := checkKeywords(s, path); err != nil {
			return err
		}
		for _, kw := range []string{"$defs", "properties"} {
			m, _ := s[kw].(map[string]any) // checkShapes guarantees an object
			names := make([]string, 0, len(m))
			for name := range m {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				if err := walkSchema(m[name], path+"/"+kw+"/"+name); err != nil {
					return err
				}
			}
		}
		for _, kw := range []string{"items", "additionalProperties", "if", "then", "else"} {
			if sub, ok := s[kw]; ok {
				if err := walkSchema(sub, path+"/"+kw); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return fmt.Errorf("%s: invalid schema node %T", path, s)
}

func (v *Validator) check(s any, x any, path string) error {
	switch s := s.(type) {
	case bool:
		if !s {
			return fmt.Errorf("%s: no value is allowed here", path)
		}
		return nil
	case map[string]any:
		if err := checkKeywords(s, path); err != nil {
			return err
		}
		if ref, ok := s["$ref"].(string); ok {
			target, err := v.resolve(ref)
			if err != nil {
				return err
			}
			if err := v.check(target, x, path); err != nil {
				return err
			}
		}
		if t, ok := s["type"].(string); ok {
			if err := checkType(t, x, path); err != nil {
				return err
			}
		}
		if enum, ok := s["enum"]; ok {
			if err := checkEnum(enum, x, path); err != nil {
				return err
			}
		}
		if c, ok := s["const"]; ok {
			if err := checkConst(c, x, path); err != nil {
				return err
			}
		}
		if cond, ok := s["if"]; ok {
			// A failing if must mean "the document does not match", never "the
			// validator does not understand the schema": check its keywords first.
			if err := walkSchema(cond, path+"/if"); err != nil {
				return err
			}
			branch := "else"
			if v.check(cond, x, path) == nil {
				branch = "then"
			}
			if sub, ok := s[branch]; ok {
				if err := v.check(sub, x, path); err != nil {
					return err
				}
			}
		}
		if obj, ok := x.(map[string]any); ok {
			if err := v.checkObject(s, obj, path); err != nil {
				return err
			}
		}
		if str, ok := x.(string); ok {
			if p, ok := s["pattern"]; ok {
				re, _ := compilePattern(p) // checkShapes guarantees it compiles
				if !re.MatchString(str) {
					return fmt.Errorf("%s: %s does not match the pattern %q", path, describe(x), re)
				}
			}
			if m, ok := s["maxLength"]; ok {
				if n, _ := maxItemsOf(m); utf8.RuneCountInString(str) > n {
					return fmt.Errorf("%s: %s is longer than %d characters", path, describe(x), n)
				}
			}
		}
		if num, ok := x.(json.Number); ok {
			if m, ok := s["minimum"]; ok {
				if err := checkMinimum(m.(float64), num, path); err != nil { // checkShapes guarantees a float64
					return err
				}
			}
		}
		if arr, ok := x.([]any); ok {
			if m, ok := s["maxItems"]; ok {
				if n, _ := maxItemsOf(m); len(arr) > n {
					return fmt.Errorf("%s: %d items, at most %d allowed", path, len(arr), n)
				}
			}
			if items, ok := s["items"]; ok {
				for i, el := range arr {
					if err := v.check(items, el, fmt.Sprintf("%s[%d]", path, i)); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	return fmt.Errorf("%s: invalid schema node %T", path, s)
}

func (v *Validator) checkObject(s map[string]any, obj map[string]any, path string) error {
	if req, ok := s["required"].([]any); ok {
		for _, r := range req {
			name, _ := r.(string)
			if _, ok := obj[name]; !ok {
				return fmt.Errorf("%s: missing required property %q", path, name)
			}
		}
	}
	props, _ := s["properties"].(map[string]any)
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if ps, ok := props[k]; ok {
			if err := v.check(ps, obj[k], path+"."+k); err != nil {
				return err
			}
			continue
		}
		ap, ok := s["additionalProperties"]
		if !ok {
			continue // JSON Schema default: additional properties allowed
		}
		if b, isBool := ap.(bool); isBool && !b {
			return fmt.Errorf("%s: property %q is not allowed", path, k)
		}
		if err := v.check(ap, obj[k], path+"."+k); err != nil {
			return err
		}
	}
	return nil
}

func (v *Validator) resolve(ref string) (any, error) {
	const prefix = "#/$defs/"
	if !strings.HasPrefix(ref, prefix) {
		return nil, fmt.Errorf("unsupported $ref %q", ref)
	}
	root, _ := v.root.(map[string]any)
	defs, _ := root["$defs"].(map[string]any)
	target, ok := defs[strings.TrimPrefix(ref, prefix)]
	if !ok {
		return nil, fmt.Errorf("unresolved $ref %q", ref)
	}
	return target, nil
}

func checkType(t string, x any, path string) error {
	ok := false
	switch t {
	case "object":
		_, ok = x.(map[string]any)
	case "array":
		_, ok = x.([]any)
	case "string":
		_, ok = x.(string)
	case "boolean":
		_, ok = x.(bool)
	case "null":
		ok = x == nil
	case "number":
		_, ok = x.(json.Number)
	case "integer":
		if n, isNum := x.(json.Number); isNum {
			if _, err := n.Int64(); err == nil {
				ok = true
			} else if f, err := n.Float64(); err == nil && f == math.Trunc(f) && !strings.ContainsAny(n.String(), ".eE") {
				ok = true
			}
		}
	default:
		return fmt.Errorf("%s: unsupported type %q", path, t)
	}
	if !ok {
		return fmt.Errorf("%s: want %s, got %s", path, t, describe(x))
	}
	return nil
}

func describe(x any) string {
	if x == nil {
		return "null"
	}
	b, _ := json.Marshal(x)
	if len(b) > 40 {
		b = append(b[:40], "..."...)
	}
	return fmt.Sprintf("%T %s", x, b)
}

var agentFrames = map[proto.FrameType]string{
	proto.TypeHello: "hello.json", proto.TypeAuth: "auth.json", proto.TypeHeartbeat: "heartbeat.json",
	proto.TypeAck: "ack.json", proto.TypeProgress: "progress.json", proto.TypeResult: "result.json",
	proto.TypeError: "error.json",
}

var gatewayFrames = map[proto.FrameType]string{
	proto.TypeChallenge: "challenge.json", proto.TypeWelcome: "welcome.json", proto.TypeTask: "task.json",
	proto.TypeCancel: "cancel.json", proto.TypeConfig: "node-config.json", proto.TypeUpgrade: "upgrade.json",
	proto.TypeError: "error.json", proto.TypeResultAck: "result-ack.json",
	proto.TypePark: "park.json", // v1.5
}

var resultSchemas = map[proto.Kind]string{
	proto.KindHTTP: "result-http.json", proto.KindPing: "result-ping.json", proto.KindTCPing: "result-tcping.json",
	proto.KindPingStream: "result-stream.json", proto.KindTCPingStream: "result-stream.json",
	proto.KindDNS: "result-dns.json", proto.KindTrace: "result-trace.json", proto.KindMTR: "result-mtr.json",
	proto.KindPollution: "result-pollution.json", proto.KindDoH: "result-doh.json", proto.KindDoT: "result-dot.json",
	proto.KindDoQ: "result-doq.json", proto.KindTLS: "result-tls.json", proto.KindAPI: "result-api.json",
}

var progressSchemas = map[proto.Kind]string{
	proto.KindTrace: "progress-trace.json", proto.KindMTR: "progress-mtr.json",
	proto.KindPingStream: "progress-stream.json", proto.KindTCPingStream: "progress-stream.json",
}

// ResultSchemaFile names the schema of Result.Data for kind ("" if unknown).
func ResultSchemaFile(kind proto.Kind) string { return resultSchemas[kind] }

// ProgressSchemaFile names the schema of Progress.Data for kind ("" if the kind
// sends no progress).
func ProgressSchemaFile(kind proto.Kind) string { return progressSchemas[kind] }

// ValidateAgentFrame validates a frame sent by an agent: envelope, direction,
// Seq >= 1 and payload. The decoded frame is returned whenever b decodes, even
// if validation fails, so callers can keep going and report the violation.
//
// The payload schemas of result and progress frames leave their data
// unconstrained, so callers validate that separately with ValidateResultData
// and ValidateProgressData. Seq continuity (1, 2, 3, …) is not checked: only
// Seq >= 1.
func ValidateAgentFrame(b []byte) (proto.Frame, error) { return validateFrame(b, agentFrames, true) }

// ValidateGatewayFrame validates a frame sent by a gateway (Seq must be 0).
// Gateway frames carry no result or progress data. The one payload part left
// unconstrained is the params of a task frame: task.json requires the key but
// accepts any JSON value, so callers check it with proto.ParamsFor.
func ValidateGatewayFrame(b []byte) (proto.Frame, error) {
	return validateFrame(b, gatewayFrames, false)
}

func validateFrame(b []byte, allowed map[proto.FrameType]string, fromAgent bool) (proto.Frame, error) {
	f, err := proto.Decode(b)
	if err != nil {
		return proto.Frame{}, err
	}
	if err := ValidateFile("frame.json", b); err != nil {
		return f, err
	}
	name, ok := allowed[f.Type]
	if !ok {
		return f, fmt.Errorf("schemacheck: frame type %q is not allowed in this direction", f.Type)
	}
	if fromAgent && f.Seq == 0 {
		return f, fmt.Errorf("schemacheck: agent %s frame without seq", f.Type)
	}
	if !fromAgent && f.Seq != 0 {
		return f, fmt.Errorf("schemacheck: gateway %s frame with seq %d, want 0", f.Type, f.Seq)
	}
	if len(f.Data) == 0 {
		return f, fmt.Errorf("schemacheck: %s frame without payload", f.Type)
	}
	return f, ValidateFile(name, f.Data)
}

// ValidateResultData validates Result.Data for kind.
func ValidateResultData(kind proto.Kind, data []byte) error {
	name := ResultSchemaFile(kind)
	if name == "" {
		return fmt.Errorf("schemacheck: no result schema for kind %q", kind)
	}
	return ValidateFile(name, data)
}

// ValidateProgressData validates Progress.Data for kind.
func ValidateProgressData(kind proto.Kind, data []byte) error {
	name := ProgressSchemaFile(kind)
	if name == "" {
		return fmt.Errorf("schemacheck: kind %q sends no progress", kind)
	}
	return ValidateFile(name, data)
}
