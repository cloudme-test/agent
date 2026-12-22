package fakegw

import (
	"testing"

	"go.cloud.me/test-agent/proto"
)

// The fake gateway knows the park frame (schemacheck's gatewayFrames list it),
// so a test sends one through Session.Send without a violation and the agent
// side reads it as sent; a park outside park.json is recorded as the fake's own
// violation. The handshake does not park here: parking before the challenge or
// after the auth, and the agent's rules for it, are tested in
// runtime/session/park_test.go.
func TestSendParkFrame(t *testing.T) {
	c, a, s := newSession(t, Options{})
	if err := s.Send(proto.TypePark, proto.Park{MaxMs: 20_000}); err != nil {
		t.Fatal(err)
	}
	f := a.read()
	p, err := proto.Payload[proto.Park](f)
	if err != nil || f.Type != proto.TypePark || f.Seq != 0 || p.MaxMs != 20_000 {
		t.Fatalf("want park of 20000 ms, got %+v (%+v, %v)", f, p, err)
	}
	if v := c.Violations(); len(v) != 0 {
		t.Fatalf("violations after a valid park: %v", v)
	}
	if err := s.Send(proto.TypePark, proto.Park{MaxMs: proto.MinParkMs - 1}); err != nil {
		t.Fatal(err)
	}
	if f := a.read(); f.Type != proto.TypePark {
		t.Fatalf("want the invalid park on the wire too, got %+v", f)
	}
	waitViolations(t, c, "fakegw itself sent an invalid park frame")
}
