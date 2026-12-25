//go:build !http3

package probe

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"go.cloud.me/test-agent/probe/caps"
	"go.cloud.me/test-agent/proto"
)

// A router build (no http3 tag) has no API check. It does not report the
// capability, and refuses a task of the kind; one that is run all the same (the
// capability forced here) ends unsupported and sends nothing.
func TestAPIWithoutTheProbe(t *testing.T) {
	if got := caps.Detect(t.Context(), caps.Options{}); slices.Contains(got, proto.CapAPI) {
		t.Errorf("Detect = %v", got)
	}
	without := slices.DeleteFunc(slices.Clone(allCaps), func(c proto.Capability) bool { return c == proto.CapAPI })
	port, trapped := trapListener(t, "127.0.0.1:0")
	for _, params := range []string{`{"url":"http://127.0.0.1:%d/"}`,
		`{"url":"https://api.test:%d/","method":"POST","body":"cmtsecret-7f3a","once":true,"issued_at_ms":1}`} {
		tk := task(proto.KindAPI, fmt.Sprintf(params, port))
		e := New(Options{Caps: without, LocalNets: noLocal, WrapGuardForTest: allowLo, Resolver: fakeResolver{"api.test": "127.0.0.1"}})
		if code, _ := e.Check(tk, cfg); code != proto.CodeUnsupported {
			t.Errorf("Check = %q, want unsupported", code)
		}
		e = New(Options{Caps: allCaps, LocalNets: noLocal, WrapGuardForTest: allowLo, Resolver: fakeResolver{"api.test": "127.0.0.1"}})
		res := e.Run(context.Background(), tk, cfg, nil)
		if res.Status != proto.StatusFailed || res.Code != proto.CodeUnsupported || res.Message != noAPI || len(res.Data) != 0 {
			t.Errorf("%s/%s %q data %s, want failed/unsupported without data", res.Status, res.Code, res.Message, res.Data)
		}
	}
	if n := trapped.Load(); n != 0 {
		t.Errorf("%d connections", n)
	}
}
