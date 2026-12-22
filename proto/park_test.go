package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// hello.features declares protocol features such as handshake_park. It is omitted
// when empty (agents before v1.5 never send it), keeps its entries and order on
// the wire, and its bounds are those of hello.json (schemacheck's
// TestV15FeaturesAndParkSchemas checks the schema side).
func TestHelloFeatures(t *testing.T) {
	if MaxFeatures != 16 || MaxFeatureBytes != 32 {
		t.Fatalf("MaxFeatures %d, MaxFeatureBytes %d: hello.json's maxItems and maxLength (the jsonschema tag on Hello.Features) must change with them",
			MaxFeatures, MaxFeatureBytes)
	}
	if FeatureHandshakePark != "handshake_park" {
		t.Fatalf("FeatureHandshakePark = %q", FeatureHandshakePark)
	}
	if n := len(FeatureHandshakePark); n == 0 || n > MaxFeatureBytes || strings.ContainsAny(FeatureHandshakePark, " \t\r\n\x7f") {
		t.Fatalf("FeatureHandshakePark %q is not a printable word of at most %d bytes", FeatureHandshakePark, MaxFeatureBytes)
	}
	for name, f := range map[string][]string{"nil": nil, "empty": {}} {
		b, err := json.Marshal(Hello{Channel: ChannelStable, Capabilities: []Capability{}, Features: f})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "features") {
			t.Errorf("%s features are on the wire: %s", name, b)
		}
	}
	// A list at the bounds and an unknown feature (receivers ignore what they
	// do not know, so the encoding carries it unchanged).
	full := make([]string, MaxFeatures)
	for i := range full {
		full[i] = strings.Repeat(string(rune('a'+i)), MaxFeatureBytes)
	}
	full[0], full[1] = FeatureHandshakePark, "future_feature"
	b, err := Encode(TypeHello, 1, Hello{Channel: ChannelStable, Capabilities: []Capability{}, Features: full})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"features":["handshake_park","future_feature","`+full[2]+`"`) {
		t.Fatalf("features not on the wire in order: %s", b)
	}
	f, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Payload[Hello](f)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Features) != MaxFeatures || back.Features[0] != FeatureHandshakePark || back.Features[MaxFeatures-1] != full[MaxFeatures-1] {
		t.Fatalf("round trip = %q", back.Features)
	}
	// Over the bounds the encoding does not cut anything: bounding is the
	// sender's job, refusing the receiver's (the schema refuses such a hello).
	over := append(append([]string{}, full...), strings.Repeat("z", MaxFeatureBytes+1))
	if b, err := json.Marshal(Hello{Features: over}); err != nil || !strings.Contains(string(b), strings.Repeat("z", MaxFeatureBytes+1)) {
		t.Fatalf("over the bounds: %s, %v", b, err)
	}
}

// The park frame: gateway → agent, seq 0, payload {"max_ms": n} with n at
// least MinParkMs.
func TestParkWire(t *testing.T) {
	if TypePark != "park" || MinParkMs != 1000 {
		t.Fatalf("TypePark %q, MinParkMs %d: park.json's minimum (the jsonschema tag on Park.MaxMs) must change with MinParkMs", TypePark, MinParkMs)
	}
	b, err := Encode(TypePark, 0, Park{MaxMs: 20_000})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"t":"park","d":{"max_ms":20000}}` {
		t.Fatalf("wire = %s", b)
	}
	f, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Payload[Park](f)
	if err != nil || f.Type != TypePark || f.Seq != 0 || p.MaxMs != 20_000 {
		t.Fatalf("park = %+v, frame %+v, err %v", p, f, err)
	}
	// max_ms is always on the wire, even when zero (the schema then refuses it).
	if b, _ := json.Marshal(Park{}); string(b) != `{"max_ms":0}` {
		t.Fatalf("zero park = %s", b)
	}
	// A missing max_ms decodes as 0, below MinParkMs: the agent treats it as a
	// protocol error (Park's rules), it cannot tell it from an explicit 0.
	p, err = Payload[Park](Frame{Type: TypePark, Data: json.RawMessage(`{}`)})
	if err != nil || p.MaxMs >= MinParkMs {
		t.Fatalf("park without max_ms = %+v, %v", p, err)
	}
	for _, bad := range []string{`{"max_ms":"20000"}`, `{"max_ms":1.5}`, `{"max_ms":null,"x":[}`} {
		if _, err := Payload[Park](Frame{Type: TypePark, Data: json.RawMessage(bad)}); err == nil {
			t.Errorf("park %s decoded", bad)
		}
	}
}
