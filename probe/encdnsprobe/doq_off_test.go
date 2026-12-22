//go:build !http3

package encdnsprobe

import (
	"context"
	"testing"

	"go.cloud.me/test-agent/proto"
)

// TestDoQUnsupported: without the http3 tag there is no DoQ probe (router
// builds link no quic-go): it fails unsupported, sending nothing.
func TestDoQUnsupported(t *testing.T) {
	res, err := DoQ(context.Background(), Env{}, proto.DoTParams{Host: "dns.example.com", Port: 853, EncQuery: encQuery(1)})
	if res != nil || !isFailure(err, proto.CodeUnsupported, "") {
		t.Fatalf("%+v, %v, want unsupported", res, err)
	}
}
