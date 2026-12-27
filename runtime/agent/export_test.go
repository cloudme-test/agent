package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"time"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/gwprobe"
	"go.cloud.me/test-agent/runtime/gwselect"
	"go.cloud.me/test-agent/runtime/identity"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/session"
	"go.cloud.me/test-agent/runtime/settings"
)

// GatewayControlForTest is the check of an agent of that center, whose last
// connection to it went to the address last ("": none was made).
func GatewayControlForTest(center, last string) egress.ControlFunc {
	a := &agent{c: Config{Settings: settings.Settings{CenterURL: center}}}
	if last != "" {
		a.centerInside.Store(inside(netip.MustParseAddr(last)))
	}
	return a.gatewayControl
}

// DialGatewayForTest connects to a gateway at an address in each of the agent's ways,
// as it is set up for this center, and returns how that ended.
func DialGatewayForTest(ctx context.Context, dir, center string, at netip.AddrPort) map[string]error {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c, err := withDefaults(Config{TLS: &tls.Config{}, Log: log, Settings: settings.Settings{CenterURL: center, FallbackURL: "wss://fallback.example.com/v1/ws"}})
	if err != nil {
		return map[string]error{"defaults": err}
	}
	a := newAgent(c)
	url := "wss://" + at.String() + "/v1/ws"
	cand := gwselect.Candidate{ID: "gw1", URL: url}
	id, err := identity.LoadOrCreate(dir)
	if err == nil {
		id, err = id.WithNodeID(dir, "nTest")
	}
	if err != nil {
		return map[string]error{"identity": err}
	}
	out := map[string]error{}
	_, out["measuring"] = a.c.Prober(ctx, cand)
	_, out["measuring for a connection"] = a.c.ConnectProber(ctx, cand)
	_, out["a session"] = session.Run(ctx, session.Config{URL: url, Control: a.gatewayControl, TLS: c.TLS, Identity: id, Log: log, HandshakeTimeout: 2 * time.Second})
	out["a probe"] = gwprobe.Probe(ctx, gwprobe.Config{Identity: id, Control: a.gatewayControl, TLS: c.TLS, Log: log, Timeout: 2 * time.Second},
		proto.GatewayInfo{ID: "gw1", URL: url})
	return out
}

// CenterForTest is an agent of that center whose connections to it all go to the
// address at, as after a wrong DNS answer. dir keeps the gateway list.
type CenterForTest struct{ a *agent }

func NewCenterForTest(dir, center string, roots *x509.CertPool, at string) *CenterForTest {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c, err := withDefaults(Config{TLS: &tls.Config{RootCAs: roots}, Log: log, Profile: platform.Profile{Platform: proto.PlatformLinux, StateDir: dir},
		Settings: settings.Settings{CenterURL: center, FallbackURL: "wss://fallback.example.com/v1/ws"}})
	if err != nil {
		panic(err)
	}
	a := newAgent(c)
	a.apiHTTP.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, at)
	}
	return &CenterForTest{a}
}

// Bootstrap is what the connect loop asks at the start of a round.
func (c *CenterForTest) Bootstrap(ctx context.Context) proto.Bootstrap {
	b, _ := c.a.bootstrap(ctx, proto.Bootstrap{})
	return b
}

// Refuses reports whether a gateway at that address is refused now.
func (c *CenterForTest) Refuses(address string) bool {
	return c.a.gatewayControl("tcp", address, nil) != nil
}

// What withDefaults asks for at least.
var (
	testTLS      = &tls.Config{}
	testSettings = settings.Settings{CenterURL: "https://center.example.com", FallbackURL: "wss://fallback.example.com/v1/ws"}
)
