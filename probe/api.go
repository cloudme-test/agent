//go:build http3

package probe

import (
	"context"

	"go.cloud.me/test-agent/probe/apiprobe"
	"go.cloud.me/test-agent/probe/httpprobe"
	"go.cloud.me/test-agent/proto"
)

func runAPI(ctx context.Context, env httpprobe.Env, testID string, p proto.APIParams) (*proto.APIResult, error) {
	return apiprobe.Run(ctx, apiprobe.Env{Env: env, TestID: testID}, p)
}

func apiMessage(err error, code proto.ErrorCode, reason proto.FailReason) string {
	return apiprobe.Message(err, code, reason)
}
