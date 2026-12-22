package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// jitter_ms is required: 0 is a valid jitter, so it is never omitted.
func TestMTRHopCarriesJitter(t *testing.T) {
	b, _ := json.Marshal(MTRHop{TTL: 1, JitterMs: 1.5})
	if !strings.Contains(string(b), `"jitter_ms":1.5`) {
		t.Fatalf("wire = %s", b)
	}
	b, _ = json.Marshal(MTRHop{TTL: 1})
	if !strings.Contains(string(b), `"jitter_ms":0`) {
		t.Fatalf("jitter_ms must always be present: %s", b)
	}
}
