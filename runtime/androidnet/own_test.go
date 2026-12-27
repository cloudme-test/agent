//go:build cmt_android

package androidnet

import (
	"bytes"
	"context"
	"net"
	"net/netip"
	"testing"
	"time"
)

// The agent's own lookups go to package nameservers while a resolver of the network has not
// failed, and to the public fallback once all have; another network begins anew and says so.
func TestSteerOwn(t *testing.T) {
	m, _ := newTestMonitor(t, &bytes.Buffer{}, nil, "api37-cellular-v4only-v6dns-first", "api37-privdns-opportunistic")
	d := &dialLog{}
	m.dialForTest = d.dial
	changed := make(chan struct{}, 4)
	m.OnChange(func() { changed <- struct{}{} })
	waitChange := func() {
		t.Helper()
		select {
		case <-changed:
		case <-time.After(5 * time.Second):
			t.Fatal("nobody was told of the new network")
		}
	}
	ctx := context.Background()
	_ = m.Refresh(ctx)
	waitChange()
	servers := m.Servers()
	if len(servers) != 2 || servers[0] != netip.MustParseAddrPort("192.0.2.2:53") {
		t.Fatalf("servers %v", servers)
	}
	var r net.Resolver
	asked := 0
	m.SteerOwn(&r, func(context.Context, string, string) (net.Conn, error) { asked++; return &fakePacketConn{}, nil })
	dial := func(keeper int, others ...string) {
		t.Helper()
		if _, err := r.Dial(ctx, "udp", "127.0.0.1:53"); err != nil {
			t.Fatal(err)
		}
		if asked != keeper {
			t.Errorf("the keeper was asked %d times, want %d", asked, keeper)
		}
		want(t, "beside the keeper", d.take(), others...)
	}
	dial(1)
	m.Heard(servers[0], false)
	dial(2)
	m.Heard(servers[1], false)
	dial(2, "223.5.5.5:53")
	m.Heard(servers[1], true)
	dial(3)
	m.Heard(servers[1], false)
	_ = m.Refresh(ctx)
	waitChange()
	dial(4)
}
