//go:build !http3

package probe

import (
	"context"
	"slices"
	"testing"

	"go.cloud.me/test-agent/proto"
)

// TestDoQWithoutHTTP3: a router build (no http3 tag, no quic-go) has no DoQ
// probe. It never reports the capability; a task that reaches it anyway
// (Caps forced here) ends unsupported, without data.
func TestDoQWithoutHTTP3(t *testing.T) {
	e := New(Options{Caps: append(slices.Clone(allCaps), proto.CapDoQ), LocalNets: noLocal, WrapGuardForTest: allowLo})
	tk := task(proto.KindDoQ, `{"host":"127.0.0.1","port":853,"name":"example.com"}`)
	res := e.Run(context.Background(), tk, cfg, nil)
	if res.Status != proto.StatusFailed || res.Code != proto.CodeUnsupported || len(res.Data) != 0 {
		t.Fatalf("%s/%s %q data %s, want failed/unsupported without data", res.Status, res.Code, res.Message, res.Data)
	}
}
