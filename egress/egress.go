// Package egress is the one place where the program opens sockets to the
// network and looks up names.
//
// The reason is an option for Macs: the owner may let the node use the Mac's own
// line (Ethernet or Wi-Fi) although a VPN is on. Then every socket is bound to
// that interface before it sends anything, and names are asked of the
// interface's own resolver. One socket left out would go through the VPN, and
// the center would see a node with two addresses. So nothing else in the program
// may open one; TestEverySocketGoesThroughHere reads the source for it.
//
// Without the option (the default, and every other system) the functions here
// give what the standard library gives.
//
// With it nothing ever falls back to the VPN: without a line of its own to use, a
// socket is refused (NoLineError).
package egress

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Line is an interface with a way to the Internet of its own.
type Line struct {
	Name   string
	Index  int
	Addrs  []netip.Addr // its public or private addresses, no link-local ones
	V4, V6 bool         // it has a default route and an address of the family
	// Resolver is the name server the system lists for the interface. Not valid
	// when there is none, or when it is a program on the Mac itself, which may
	// send its questions anywhere (ResolverNote says which).
	Resolver     netip.AddrPort
	ResolverNote string
}

// same reports whether connections made over l are still good on o. IPv6
// addresses change by themselves every day: their networks count. So does whether
// there is a name server, without which the line is of no use (Ready).
func (l Line) same(o Line) bool {
	key := func(as []netip.Addr) (out []netip.Prefix) {
		for _, a := range as {
			bits := 32
			if a.Is6() {
				bits = 64
			}
			p, _ := a.Prefix(bits)
			out = append(out, p)
		}
		slices.SortFunc(out, func(a, b netip.Prefix) int { return a.Addr().Compare(b.Addr()) })
		return slices.Compact(out)
	}
	return l.Index == o.Index && l.Name == o.Name && l.V4 == o.V4 && l.V6 == o.V6 && slices.Equal(key(l.Addrs), key(o.Addrs)) &&
		l.Resolver.IsValid() == o.Resolver.IsValid()
}

// NoLineError refuses a socket: the option is on, and there is no line of the
// Mac's own to use, for the reason inside.
type NoLineError struct{ Err error }

func (e *NoLineError) Error() string {
	return "egress: no line of this computer's own to use: " + e.Err.Error()
}
func (e *NoLineError) Unwrap() error { return e.Err }

// Reasons why a line cannot be used (Reason).
var (
	// ErrManaged: the Mac belongs to an organisation, whose VPN is not to be passed.
	ErrManaged = errors.New("this Mac is managed by an organisation")
	// ErrUnchecked: the system did not say whether that is so. It is asked again soon.
	ErrUnchecked = errors.New("it could not be checked whether an organisation manages this Mac")
	// ErrOldProgram: the installed program, which starts this one, knows nothing of
	// the option. It would run instead of this one some day, and go by the VPN.
	ErrOldProgram = errors.New("the program installed on this Mac is older than this option; install the node again")
	// ErrBlocked: the VPN gets there and the line does not (Reach). Who keeps the
	// node from it cannot be told from here.
	ErrBlocked = errors.New("our servers answer by the VPN and not by this line (a VPN's kill switch, a firewall, or the provider of the line)")
)

// Reason is why the line cannot be used, as one word for the center: "managed",
// "unchecked", "old_program", "blocked" (ErrBlocked), "covered" (a VPN's routes, errCovered and errTaken), "no_resolver" or
// "no_line"; "" for nil. It names nothing of the network.
func Reason(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrManaged):
		return "managed"
	case errors.Is(err, ErrUnchecked):
		return "unchecked"
	case errors.Is(err, ErrOldProgram):
		return "old_program"
	case errors.Is(err, ErrBlocked):
		return "blocked"
	case errors.Is(err, errCovered), errors.Is(err, errTaken):
		return "covered"
	case errors.Is(err, ErrNoResolver):
		return "no_resolver"
	}
	return "no_line"
}

// ErrNoResolver fails a lookup: the line has no name server that can be asked.
var ErrNoResolver = errors.New("egress: no name server of the line")

// own is the option switched on.
type own struct {
	want string
	find func(want string) (Line, error)
	bind func(fd int, v6 bool, index int) error

	loopback bool // tests: bind also what stays on the computer

	mu      sync.Mutex
	line    Line
	err     error         // why there is no line
	changed chan struct{} // closed when connections made before are no good any more
}

var current atomic.Pointer[own] // nil: the option is off

// Use sets the option, before anything opens a socket. want is "" or "0" for
// off, "1" for the interface the system prefers, or the name of an interface. never,
// when it is not nil, is why no line may be used however the network is: every socket
// is refused for it.
// That there is no line at the moment is no error (Current); that this system
// has no such option is one.
func Use(want string, never error) error {
	switch want {
	case "", "0":
		current.Store(nil)
		return nil
	case "1":
		want = ""
	}
	if !supported {
		return errors.New("egress: only macOS has the option to use the computer's own line")
	}
	allowed := asked(managed, manageEvery, uncheckedEvery)
	if never != nil {
		allowed = func() error { return never }
	}
	use(want, func(want string) (Line, error) {
		if err := allowed(); err != nil {
			return Line{}, err
		}
		return findLine(want)
	}, bindTo)
	return nil
}

// manageEvery is how long an answer about the Mac's management counts, uncheckedEvery
// how long none does.
const (
	manageEvery    = time.Hour
	uncheckedEvery = time.Minute
)

// asked keeps the answer of ask for so long, and ErrUnchecked shorter.
func asked(ask func() error, every, unchecked time.Duration) func() error {
	var mu sync.Mutex
	var at time.Time
	var last error
	return func() error {
		mu.Lock()
		defer mu.Unlock()
		keep := every
		if errors.Is(last, ErrUnchecked) {
			keep = unchecked
		}
		if at.IsZero() || time.Since(at) >= keep {
			last, at = ask(), time.Now()
		}
		return last
	}
}

func use(want string, find func(string) (Line, error), bind func(int, bool, int) error) {
	o := &own{want: want, find: find, bind: bind, changed: make(chan struct{})}
	o.line, o.err = find(want)
	current.Store(o)
}

// UseForTest switches the option on with a line of the test's own: find is asked for
// it, at once and at every Refresh, and no socket is really bound. find nil switches
// it off again.
func UseForTest(find func() (Line, error)) {
	if find == nil {
		current.Store(nil)
		return
	}
	use("", func(string) (Line, error) { return find() }, func(int, bool, int) error { return nil })
}

// On reports whether the option is on.
func On() bool { return supported && current.Load() != nil } // supported is a constant: other systems' programs do not carry the rest

// Current is the line in use, or a *NoLineError. Only with the option on.
func Current() (Line, error) {
	o := current.Load()
	if o == nil {
		return Line{}, errors.New("egress: the option is off")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err != nil {
		return Line{}, &NoLineError{o.err}
	}
	return o.line, nil
}

// Ready is nil when the line can be used, else why not: a *NoLineError, also for a
// line without a name server, by which no name can be looked up.
func Ready() error {
	line, err := Current()
	if err == nil && !line.Resolver.IsValid() {
		return &NoLineError{fmt.Errorf("%w: %s", ErrNoResolver, line.ResolverNote)}
	}
	return err
}

// Changed is closed once the line is another one than now, or gone: whatever was
// connected has to connect again. nil with the option off.
func Changed() <-chan struct{} {
	if !On() {
		return nil
	}
	o := current.Load()
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.changed
}

// Refresh looks for the line anew (Watch calls it when the network changes).
func Refresh() {
	if !On() {
		return
	}
	o := current.Load()
	line, err := o.find(o.want)
	o.mu.Lock()
	defer o.mu.Unlock()
	moved := (err == nil) != (o.err == nil) || err == nil && !line.same(o.line) || err != nil && err.Error() != o.err.Error()
	o.line, o.err = line, err
	if moved {
		close(o.changed)
		o.changed = make(chan struct{})
	}
}

// ControlFunc is what net.Dialer and net.ListenConfig call with a new socket.
type ControlFunc = func(network, address string, rc syscall.RawConn) error

// Control returns a ControlFunc that asks next (nil: nothing to ask) and then
// binds the socket. With the option off it is next.
func Control(next ControlFunc) ControlFunc {
	if !On() {
		return next
	}
	return bound(next)
}

func bound(next ControlFunc) ControlFunc {
	return func(network, address string, rc syscall.RawConn) error {
		if next != nil {
			if err := next(network, address, rc); err != nil {
				return err
			}
		}
		return bindConn(network, address, rc)
	}
}

func bindConn(network, address string, rc syscall.RawConn) error {
	if ap, err := netip.ParseAddrPort(address); err == nil && ap.Addr().IsLoopback() {
		if o := current.Load(); o == nil || !o.loopback {
			return nil // it does not leave the computer
		}
	}
	// The standard library says which family the socket has. A socket for both is
	// an IPv6 one, and its binding holds for both.
	v6 := strings.HasSuffix(network, "6")
	if !v6 && !strings.HasSuffix(network, "4") {
		return fmt.Errorf("egress: a socket of an unknown kind (%s)", network)
	}
	var berr error
	if err := rc.Control(func(fd uintptr) { berr = Bind(int(fd), v6) }); err != nil {
		return err
	}
	return berr
}

// Bind binds a socket the caller opened itself (the ICMP one), before it is
// used. With the option off it does nothing. The caller closes the socket when
// Bind fails.
func Bind(fd int, v6 bool) error {
	if !On() {
		return nil
	}
	o := current.Load()
	line, err := Current()
	if err != nil {
		return err
	}
	if err := o.bind(fd, v6, line.Index); err != nil {
		return fmt.Errorf("egress: bind a socket to %s: %w", line.Name, err)
	}
	return nil
}

// Dialer returns the dialer for a connection to the network. next checks each
// address before (netguard.Control); nil for a connection of the program's own.
func Dialer(next ControlFunc) *net.Dialer {
	d := &net.Dialer{Control: Control(next)}
	if On() {
		d.Resolver = lineResolver
	}
	return d
}

// DialContext is what a transport of net/http is to connect with, for the
// program's own connections; next checks each address before (nil: none does).
func DialContext(next ControlFunc) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		return Dialer(next).DialContext(ctx, network, address)
	}
}

// ListenUDP opens a UDP socket on a free port; network is "udp4" or "udp6".
func ListenUDP(ctx context.Context, network string) (*net.UDPConn, error) {
	c, err := (&net.ListenConfig{Control: Control(nil)}).ListenPacket(ctx, network, ":0")
	if err != nil {
		return nil, err
	}
	return c.(*net.UDPConn), nil
}

// NameServer is the line's own, which stands for the system's with the option on.
func NameServer() (netip.AddrPort, error) {
	line, err := Current()
	if err != nil {
		return netip.AddrPort{}, err
	}
	if !line.Resolver.IsValid() {
		return netip.AddrPort{}, fmt.Errorf("%w: %s", ErrNoResolver, line.ResolverNote)
	}
	return line.Resolver, nil
}

// Resolver looks up names: the system's way, or with the option on by the line's
// own name server. The system's way would then ask the VPN's.
func Resolver() *net.Resolver {
	if On() {
		return lineResolver
	}
	return net.DefaultResolver
}

// lineResolver is Go's own resolver. It takes the servers from /etc/resolv.conf,
// which names the VPN's; dialResolver puts the line's in their place.
var lineResolver = &net.Resolver{PreferGo: true, Dial: dialResolver}

// asker is what AskWith set.
var asker atomic.Pointer[func(ctx context.Context, network, address string) (net.Conn, error)]

// AskWith makes dial the Dial of the line's resolver: package nameservers, which asks
// NameServer again when it does not answer. It opens its sockets by this package.
func AskWith(dial func(ctx context.Context, network, address string) (net.Conn, error)) {
	asker.Store(&dial)
}

func dialResolver(ctx context.Context, network, address string) (net.Conn, error) {
	if dial := asker.Load(); dial != nil {
		return (*dial)(ctx, network, address)
	}
	server, err := NameServer()
	if err != nil {
		return nil, err
	}
	return (&net.Dialer{Control: Control(nil)}).DialContext(ctx, network, server.String())
}

// reachTimeout is for one connection of Reach; tests shorten it.
var reachTimeout = 5 * time.Second

// Reach looks whether address (host:port) answers by the line and, when it does not,
// by the computer's usual way, which with a VPN on is the VPN. Only the two together
// tell a block (a kill switch, a firewall, a provider) from a line or a server that is
// down: blocked is true when just the usual way gets there. address must be our own
// service's, and the caller sees to it that this is seldom asked. Each way looks the
// name up itself and gets reachTimeout: a filter mostly drops packets without a word.
//
// Its certificate, checked with cfg, is the answer; no request is sent. A connection
// alone would say nothing: a VPN program that takes everything (sing-box, mihomo)
// accepts each one itself, before it knows whether anybody is there.
func Reach(ctx context.Context, address string, cfg *tls.Config) (blocked bool, err error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false, err
	}
	cfg = cfg.Clone()
	cfg.ServerName = host
	try := func(d *net.Dialer) error {
		ctx, stop := context.WithTimeout(ctx, reachTimeout)
		defer stop()
		c, err := d.DialContext(ctx, "tcp", address)
		if err != nil {
			return err
		}
		defer c.Close()
		return tls.Client(c, cfg).HandshakeContext(ctx)
	}
	if err := try(Dialer(nil)); err == nil || !On() || ctx.Err() != nil {
		return false, err
	} else if try(&net.Dialer{}) != nil {
		return false, err
	} else {
		return true, err
	}
}

// Exits asks at, a page of our own service that says which address a request came
// from, by the line and by the computer's usual way, and returns both. read finds
// the address in an answer. Only with the option on; the caller sees to it that this
// is seldom asked, and to what becomes of the two.
func Exits(ctx context.Context, at string, cfg *tls.Config, agent string, read func(body []byte) (netip.Addr, bool)) (line, usual netip.Addr, err error) {
	if !On() {
		return line, usual, errors.New("egress: the option is off")
	}
	ask := func(dial func(context.Context, string, string) (net.Conn, error)) (netip.Addr, error) {
		tr := &http.Transport{TLSClientConfig: cfg, DialContext: dial, DisableKeepAlives: true}
		defer tr.CloseIdleConnections()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, at, nil)
		if err != nil {
			return netip.Addr{}, err
		}
		req.Header.Set("User-Agent", agent)
		resp, err := (&http.Client{Transport: tr, Timeout: 2 * reachTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
		if err != nil {
			return netip.Addr{}, err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		if err != nil {
			return netip.Addr{}, err
		}
		a, ok := read(body)
		if resp.StatusCode != http.StatusOK || !ok {
			return netip.Addr{}, fmt.Errorf("egress: %s does not say where a request came from (HTTP %d)", at, resp.StatusCode)
		}
		return a.Unmap(), nil
	}
	if line, err = ask(Dialer(nil).DialContext); err != nil {
		return line, usual, err
	}
	usual, err = ask((&net.Dialer{}).DialContext)
	return line, usual, err
}
