//go:build !http3

package encdnsprobe

import (
	"context"
	"testing"

	"go.cloud.me/test-agent/proto"
)

// Without the http3 tag DoH has no HTTP/3: a version-3 query fails as
// unsupported (doh_h3_test.go tests it in the builds that have it).
func TestDoHHTTP3Unsupported(t *testing.T) {
	_, err := DoH(context.Background(), testEnv(t, newResolver(nil), nil), dohParams("https://127.0.0.1/dns-query", "post", "3", 1))
	wantReason(t, "h3", context.Background(), err, proto.CodeHTTPFailed, proto.StatusFailed, proto.CodeUnsupported, "")
}
