//go:build !http3

package encdnsprobe

import (
	"context"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// DoQ is not in builds without the http3 tag (router builds link no quic-go):
// they never report proto.CapDoQ, so the center sends them no DoQ task; one
// that comes anyway fails unsupported without sending anything.
func DoQ(context.Context, Env, proto.DoTParams) (*proto.EncDNSResult, error) {
	return nil, core.Failf(proto.StatusFailed, proto.CodeUnsupported, "DNS over QUIC is not built into this agent")
}
