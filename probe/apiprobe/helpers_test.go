package apiprobe

import (
	"bufio"
	"encoding/json"
	"io"
	"log"
	"testing"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

var quiet = log.New(io.Discard, "", 0)

func jsonOf(v any) ([]byte, error) { return json.Marshal(v) }

func newReader(r io.Reader) *bufio.Reader { return bufio.NewReader(r) }

// A panic becomes an error without its value, and does not claim that nothing
// was sent.
func TestPanic(t *testing.T) {
	env := testEnv(t, nil)
	env.Resolver = nil
	p := request("POST", 443, secret)
	res, err := call(t, t.Context(), env, p)
	st, code := core.Classify(t.Context(), err, proto.CodeHTTPFailed)
	if st != proto.StatusFailed || code != proto.CodeInternal || err.Error() != "internal error" || !res.Sent {
		t.Errorf("%s/%s %v, sent %v", st, code, err, res.Sent)
	}
	if len(res.Checks) != 1 || res.Checks[0].Reason != "no_response" {
		t.Errorf("checks %+v", res.Checks)
	}
}
