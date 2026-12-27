package probe

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"time"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/dnsprobe"
)

// SystemLookups is what looks names up the system's way.
func SystemLookups() netguard.Resolver {
	if egress.On() {
		return egress.Resolver() // Go's own, which has the right errors already
	}
	return &secondLook{system: egress.Resolver(), server: dnsprobe.PlainResolver}
}

// secondLook looks names up with the system, whose answer counts. macOS has one
// error for every lookup without an address, "no such host": also for a name
// server that answered SERVFAIL or REFUSED, which says nothing about the name.
// So after that error the server the system uses is asked once more, by Go's own
// resolver, and the error is the one that gives, as on the other systems.
type secondLook struct {
	system netguard.Resolver
	// server is the one the system asks for a name in the clear; false: do not
	// ask, the system's answer stays.
	server func(name string) (netip.AddrPort, bool)
}

// secondLookTimeout is how long Go's resolver waits for one answer.
const secondLookTimeout = 5 * time.Second

func (l *secondLook) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	addrs, err := l.system.LookupNetIP(ctx, network, host)
	var de *net.DNSError
	if !errors.As(err, &de) || !de.IsNotFound || ctx.Err() != nil {
		return addrs, err
	}
	server, ok := l.server(host)
	if !ok {
		return addrs, err
	}
	ctx, stop := context.WithTimeout(ctx, secondLookTimeout)
	defer stop()
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return egress.Dialer(nil).DialContext(ctx, network, server.String())
	}}
	_, again := r.LookupNetIP(ctx, network, host)
	if again == nil {
		// The address is not used: the system, and so every other program of the
		// computer, has none for this name.
		return nil, &net.DNSError{Err: "the system found no address, its name server has one", Name: host}
	}
	if errors.As(again, &de) && de.IsNotFound {
		return addrs, err
	}
	return nil, again
}
