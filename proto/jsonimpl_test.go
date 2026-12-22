package proto

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// CI's job test-agent-router-json runs every agent test with GOEXPERIMENT=nojsonv2,
// the encoding/json implementation of the router builds, and run-go.sh then sets
// CMT_EXPECT_JSONV1=1 in the test container. This test proves that the tests really
// run on the v1 implementation: there json.RawMessage is a type of encoding/json,
// while with Go 1.27's default (v2-based) implementation it is an alias of
// jsontext.Value (package encoding/json/jsontext). Should the experiment ever stop
// reaching the tests, the job fails here instead of passing on the default
// implementation. Every other run (test-agent, test-agent-http3) must be on the
// default implementation, which the server builds ship: an experiment that leaked
// into them would leave it untested, and fails here too.
func TestJSONImplementationIsV1WhenExpected(t *testing.T) {
	got := reflect.TypeFor[json.RawMessage]().PkgPath()
	if os.Getenv("CMT_EXPECT_JSONV1") == "1" {
		if got != "encoding/json" {
			t.Fatalf("json.RawMessage is from package %q: the tests run on the default encoding/json, not on GOEXPERIMENT=nojsonv2 (the router builds' v1 implementation)", got)
		}
		return
	}
	if got != "encoding/json/jsontext" {
		t.Fatalf("json.RawMessage is from package %q, want encoding/json/jsontext: without CMT_EXPECT_JSONV1=1 the tests must run on Go's default (v2-based) encoding/json, as the server builds do (GOEXPERIMENT=nojsonv2 goes with CMT_EXPECT_JSONV1=1, run-go.sh)", got)
	}
}
