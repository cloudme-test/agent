package netguardtest

import (
	"net/netip"
	"testing"

	"go.cloud.me/test-agent/netguard"
)

func TestAllow(t *testing.T) {
	c := Allow(Guard(t, netguard.LocalNets{}), netip.MustParseAddr("127.0.0.53"))
	if err := c.Check(netip.MustParseAddr("127.0.0.53")); err != nil {
		t.Fatalf("allowed address blocked: %v", err)
	}
	for _, s := range []string{"127.0.0.1", "10.0.0.1", "::ffff:127.0.0.53"} {
		if err := c.Check(netip.MustParseAddr(s)); !netguard.IsBlocked(err) {
			t.Errorf("%s: %v, want blocked", s, err)
		}
	}
}
