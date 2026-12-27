//go:build cmt_android

package androidnet

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Dumpsys is the program the Monitor runs, by absolute path: never through a
// shell or $PATH.
const Dumpsys = "/system/bin/dumpsys"

// Options configures a Monitor. The zero value is the production setup.
type Options struct {
	// Dumpsys returns `dumpsys connectivity --short`; nil runs Dumpsys with a
	// 5 second limit.
	Dumpsys func(ctx context.Context) ([]byte, error)
	// Fingerprint summarizes the phone's interfaces and addresses; the Monitor
	// asks the service again as soon as it changes (Wi-Fi to mobile data and
	// back). nil: the up interfaces and their addresses (net.Interfaces).
	Fingerprint func() string
	// Exists reports whether an interface is still there; nil: net.InterfaceByName.
	Exists func(name string) bool
	Log    *slog.Logger // nil: discard
	// Every is the longest time between two refreshes (default 60 s), Poll how
	// often the fingerprint is compared (default 3 s), RetryAfter the shortest
	// time between two refreshes asked for by Invalidate (default 10 s).
	Every, Poll, RetryAfter time.Duration
	Now                     func() time.Time
}

// Stats counts what the Monitor did, for the log and status.
type Stats struct {
	Refreshes     uint64 // dumpsys runs
	ExecFailures  uint64 // dumpsys could not be run or failed
	ParseFailures uint64 // its output had no layout ParseConnectivity knows (ErrFormat)
	NoDefault     uint64 // the phone had no default network
	Fallbacks     uint64 // control-plane lookups sent to the public fallback resolvers
	// ResolverFailures counts the failures of the network's resolvers in the
	// agent's own lookups (Resolver).
	ResolverFailures uint64
	LastError        string
	LastOK           time.Time
}

// Monitor keeps the phone's default network as the connectivity service
// last described it. It is safe for concurrent use.
type Monitor struct {
	o    Options
	kick chan struct{}

	mu       sync.Mutex
	cur      Network
	ok       bool
	stats    Stats
	lastRun  time.Time
	failKind string // what the last refresh failed with ("" after a success), so a failure is logged once
	fallLog  time.Time
	// failed is when each of the network's resolvers last failed a lookup of
	// the agent's own (resolver.go); cleared when the network
	// changes.
	failed   map[netip.Addr]time.Time
	onChange func() // OnChange

	dialForTest func(ctx context.Context, network, address string) (net.Conn, error) // tests only: where Resolver connects
}

// New returns a Monitor; nothing runs until Refresh or Run.
func New(o Options) *Monitor {
	if o.Dumpsys == nil {
		o.Dumpsys = runDumpsys
	}
	if o.Fingerprint == nil {
		o.Fingerprint = interfaceFingerprint
	}
	if o.Exists == nil {
		o.Exists = func(name string) bool { _, err := net.InterfaceByName(name); return err == nil }
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Every <= 0 {
		o.Every = 60 * time.Second
	}
	if o.Poll <= 0 {
		o.Poll = 3 * time.Second
	}
	if o.RetryAfter <= 0 {
		o.RetryAfter = 10 * time.Second
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Monitor{o: o, kick: make(chan struct{}, 1)}
}

func runDumpsys(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, Dumpsys, "connectivity", "--short")
	cmd.Env = []string{"PATH=/system/bin"}
	return cmd.Output()
}

// Current returns the default network, and false when there is none or the
// last refreshes could not tell (then the caller has no system resolver).
func (m *Monitor) Current() (Network, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cur, m.ok
}

// OnChange sets what is called, on a goroutine of its own, when the phone has another
// default network.
func (m *Monitor) OnChange(f func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onChange = f
}

// Stats returns the counters.
func (m *Monitor) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stats
}

// Invalidate asks Run for a refresh (a lookup through the current resolvers
// failed); Run does it at most once per RetryAfter.
func (m *Monitor) Invalidate() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// Refresh asks the connectivity service once and stores the answer.
//
//   - A default network: it becomes the current one.
//   - No default network: there is none.
//   - dumpsys fails, or its output has no layout this package knows: the
//     previous network stays only while its interface still exists (the
//     phone may have moved to another network meanwhile), else there is none.
//     The failure is logged once, with its kind, and counted; the recovery is
//     logged too.
func (m *Monitor) Refresh(ctx context.Context) error {
	out, err := m.o.Dumpsys(ctx)
	var n Network
	kind := ""
	switch {
	case err != nil:
		kind, err = "exec", fmt.Errorf("androidnet: %s connectivity: %w", Dumpsys, err)
	default:
		n, err = ParseConnectivity(out)
		switch {
		case errors.Is(err, ErrNoDefault):
			kind = "none"
		case err != nil:
			kind = "format"
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastRun = m.o.Now()
	m.stats.Refreshes++
	switch kind {
	case "":
		changed := !m.ok || !sameNetwork(m.cur, n)
		if changed {
			m.failed = nil
			if m.onChange != nil {
				go m.onChange()
			}
		}
		m.cur, m.ok = n, true
		m.stats.LastOK, m.stats.LastError = m.lastRun, ""
		if m.failKind != "" {
			m.o.Log.Info("android default network readable again", "interface", n.Interface, "transport", n.Transport, "dns", len(n.DNS))
		} else if changed {
			m.o.Log.Info("android default network", "interface", n.Interface, "transport", n.Transport, "dns", len(n.DNS),
				"dns_routable", len(n.Routable), "nat64", n.NAT64.IsValid(), "private_dns", n.PrivateDNSMode())
		}
		m.failKind = ""
		return nil
	case "none":
		m.stats.NoDefault++
		m.cur, m.ok, m.failed = Network{}, false, nil
	case "exec":
		m.stats.ExecFailures++
	case "format":
		m.stats.ParseFailures++
	}
	m.stats.LastError = err.Error()
	if kind != "none" && m.ok && !m.o.Exists(m.cur.Interface) {
		m.cur, m.ok, m.failed = Network{}, false, nil
	}
	if kind != m.failKind {
		lvl := slog.LevelWarn
		if kind == "none" {
			lvl = slog.LevelInfo
		}
		m.o.Log.Log(context.Background(), lvl, "android default network unknown", "kind", kind, "err", err,
			"keeping_previous", m.ok, "exec_failures", m.stats.ExecFailures, "parse_failures", m.stats.ParseFailures)
	}
	m.failKind = kind
	return err
}

func sameNetwork(a, b Network) bool {
	return a.NetID == b.NetID && a.Interface == b.Interface && a.Transport == b.Transport && a.NAT64 == b.NAT64 &&
		a.UsePrivateDNS == b.UsePrivateDNS && a.PrivateDNS == b.PrivateDNS &&
		slices.Equal(a.DNS, b.DNS) && slices.Equal(a.Routable, b.Routable)
}

// Run refreshes until ctx ends: at once unless Refresh ran already,
// whenever the interface fingerprint changes (checked every Poll), at least
// every Every, and after Invalidate, but then not sooner than RetryAfter
// after the last refresh.
func (m *Monitor) Run(ctx context.Context) {
	fp := m.o.Fingerprint()
	m.mu.Lock()
	fresh := m.lastRun.IsZero()
	m.mu.Unlock()
	if fresh {
		_ = m.Refresh(ctx)
	}
	t := time.NewTicker(m.o.Poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.mu.Lock()
			due := m.o.Now().Sub(m.lastRun) >= m.o.Every
			m.mu.Unlock()
			if f := m.o.Fingerprint(); f != fp || due {
				fp = f
				_ = m.Refresh(ctx)
			}
		case <-m.kick:
			m.mu.Lock()
			wait := m.o.RetryAfter - m.o.Now().Sub(m.lastRun)
			m.mu.Unlock()
			if wait > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
			}
			fp = m.o.Fingerprint()
			_ = m.Refresh(ctx)
		}
	}
}

// interfaceFingerprint lists the up interfaces and their addresses, sorted.
func interfaceFingerprint() string {
	ifs, err := net.Interfaces()
	if err != nil {
		return "error: " + err.Error()
	}
	var parts []string
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			parts = append(parts, ifc.Name+" "+a.String())
		}
		if len(addrs) == 0 {
			parts = append(parts, ifc.Name)
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, "\n")
}
