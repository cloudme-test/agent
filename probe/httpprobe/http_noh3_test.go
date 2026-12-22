//go:build !http3

package httpprobe

import (
	"context"
	"errors"
	"testing"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// Without the http3 tag the probe has no HTTP/3: a version-3 request fails as
// unsupported (h3_test.go tests HTTP/3 in the builds that have it).
func TestHTTP3Unsupported(t *testing.T) {
	p := params("https://example.com/")
	p.HTTPVersion = "3"
	_, err := Run(context.Background(), testEnv(t, newResolver(map[string][]string{"example.com": {"127.0.0.1"}}), nil), p)
	var f *core.Failure
	if !errors.As(err, &f) || f.Code != proto.CodeUnsupported || f.Status != proto.StatusFailed {
		t.Fatalf("err = %v, want failed/unsupported (only Check rejects)", err)
	}
}
