//go:build !http3

package probe

import (
	"context"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/httpprobe"
	"go.cloud.me/test-agent/proto"
)

const noAPI = "the API check is not built into this agent"

// The API check runs on official nodes only, which are servers. Builds without
// the http3 tag (router builds) leave it out to stay small: they never report
// proto.CapAPI, so the center sends them no such task; one that comes anyway
// fails unsupported without sending anything.
func runAPI(context.Context, httpprobe.Env, string, proto.APIParams) (*proto.APIResult, error) {
	return nil, core.Failf(proto.StatusFailed, proto.CodeUnsupported, noAPI)
}

func apiMessage(error, proto.ErrorCode, proto.FailReason) string { return noAPI }
