// Package agent runs the whole node: clock check, registration, bootstrap,
// gateway selection, sessions with reconnect, task handling and upgrades.
package agent

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/nameservers"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/awake"
	"go.cloud.me/test-agent/runtime/backoff"
	"go.cloud.me/test-agent/runtime/centerapi"
	"go.cloud.me/test-agent/runtime/fsutil"
	"go.cloud.me/test-agent/runtime/gwselect"
	"go.cloud.me/test-agent/runtime/identity"
	"go.cloud.me/test-agent/runtime/limits"
	"go.cloud.me/test-agent/runtime/perf"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/resultbuf"
	"go.cloud.me/test-agent/runtime/session"
	"go.cloud.me/test-agent/runtime/settings"
	"go.cloud.me/test-agent/runtime/sysinfo"
	"go.cloud.me/test-agent/runtime/tasks"
	"go.cloud.me/test-agent/runtime/upgrade"
	"go.cloud.me/test-agent/version"
)

// ErrRestart asks the caller to exit so the process manager restarts the agent.
var ErrRestart = errors.New("agent: restart requested")

// healthySession is how long a session must last before backoff resets.
const healthySession = time.Minute

// healthWindows is how many health windows (Settings.UpgradeHealth) an upgrade gets at most (healthWatch).
const healthWindows = 5

// healthSteps is in how many steps the agent waits for the end of a health window. A
// step counts for two at most, however long it took: a process that stood still, on a
// host that froze it or had no time for it, has not tried anything meanwhile.
const healthSteps = 20

// rollbackTries is how often a rollback that cannot be saved is tried (every
// Config.SaveRetry) before the agent restarts without it (healthWatch).
const rollbackTries = 3

// bootstrapTimeout bounds one bootstrap request.
const bootstrapTimeout = 20 * time.Second

// resultAckWait bounds how long a restart, after its drain, waits for the
// gateway to acknowledge the results the agent still holds (while connected).
const resultAckWait = 5 * time.Second

// unreachableHandshakeTimeout bounds the session handshake with a candidate
// that the latest Rank could not reach (Candidate.Err set); the others keep the
// session default (15 s). Rank puts the domains that did not answer before the
// IP-direct addresses that did. With 15 s for each, a node whose gateway
// domains are blackholed (TCP accepted, TLS never answered) would need more
// than the 2-minute upgrade health window to reach its first IP-direct address
// once there are five or six gateways, and every upgrade would be rolled back.
const unreachableHandshakeTimeout = 5 * time.Second

// How long at most a phone is held awake before a round's first handshake, and
// for an upgrade (package awake).
const (
	roundAwake   = 2 * time.Minute
	upgradeAwake = 15 * time.Minute
)

// Hello fields that come from state.json, which is not trusted to be small.
const (
	maxReportReason  = 64
	maxReportVersion = 64
	maxReportOutcome = 32
)

// Config wires the agent. Zero durations use production defaults.
type Config struct {
	Profile    platform.Profile
	Settings   settings.Settings
	Runner     tasks.Runner                         // probe.Runner adapter (cmd/cloudme-test-agent); nil = tasks.Unsupported
	Traffic    func(proto.Task, proto.Result) int64 // probe.EstimateBytes; nil = not counted
	Caps       []proto.Capability                   // caps.Detect, reported in hello as is
	Self       upgrade.Binary
	Arch       proto.Arch
	ReleaseKey ed25519.PublicKey // keys.ReleasePublicKey(); nil refuses every upgrade
	TLS        *tls.Config
	Log        *slog.Logger
	PinFile    string // OpenWrt /tmp mode (--pin-file), see upgrade.Options.PinFile

	// ReleaseKeyNext is the fingerprint of the release key ReleaseKey commits
	// to (keys.NextReleaseKeyFingerprint()): the release key chain is followed
	// from ReleaseKey only to that key. "" commits to none. The chain is kept in
	// Profile.StateDir.
	ReleaseKeyNext string
	// ChainRefreshEvery is the period of the release key chain fetch that
	// runs whether or not an upgrade comes (chainLoop): the first after a random
	// part of it from registration, the next ones [0.9, 1.1] × it apart, drawn
	// with Rand. Zero means the default, 24 hours.
	ChainRefreshEvery time.Duration

	// Setup, when set, builds the measurement executor inside Run, once, after
	// the router clock wait (servers: right away) and before registration, and
	// its results replace Runner, Traffic and Caps. A router starts before its
	// network is up, so capabilities detected earlier (in main, before Run)
	// could report no address family for the life of the process; they are
	// detected only once, so this is the point after which the network can be
	// trusted. The returned list goes into hello and must be the one the executor
	// was built with. ctx is the agent's: a stop cuts the detection short and Run
	// then returns without registering. While Setup runs the status phase is
	// "starting", and the health window of an upgrade has started (a hanging
	// Setup is rolled back like any new version that never reaches welcome). A
	// nil runner means tasks.Unsupported, nil caps an empty list, a nil traffic
	// function no traffic counting.
	Setup func(ctx context.Context) (tasks.Runner, func(proto.Task, proto.Result) int64, []proto.Capability)

	// UpgradeChecker decides which addresses the self-upgrade download may
	// connect to: the download resolves the host name, checks the answer and
	// dials exactly that address (netguard.Resolve and netguard.Dialer). nil
	// means the production guard, netguard.New(netguard.Options{}): the static
	// rules plus the node's own networks and gateways; the center blocklist does
	// not apply to the center itself. Only tests give another checker (one that
	// lets the fake center's 127.0.0.1 through). The center API client and the
	// gateway sessions do not go through it. A download it refuses stays
	// refused, and status.json's last_error says why (see blockedDownloadMessage);
	// that explanation survives welcome and reconnects until an upgrade attempt
	// gets past the guard (see applyUpgrade).
	UpgradeChecker netguard.Checker
	// UpgradeResolver looks up the host name of the upgrade download; nil is the
	// system resolver (net.DefaultResolver). Only tests set it, to stand in for a
	// resolver that answers with a reserved address (fake-ip DNS).
	UpgradeResolver netguard.Resolver
	// SaveUpgrade is upgrade.SaveState; only tests replace it, with a disk that is
	// full. What could not be saved is tried again every SaveRetry (0: a minute).
	SaveUpgrade func(dir string, st upgrade.State) error
	SaveRetry   time.Duration
	// HealthStep waits d, one step of a health window (healthSteps), and returns how long
	// that took; only tests replace it.
	HealthStep func(ctx context.Context, d time.Duration) time.Duration
	// Reach is egress.Reach; only tests replace it. BlockedRetry is how long the agent
	// waits at most while the line is blocked, and between two looks for a block that
	// found none (0: a minute).
	Reach        func(ctx context.Context, address string, cfg *tls.Config) (blocked bool, err error)
	BlockedRetry time.Duration
	// LineGrace is how long a new version is excused in all while the computer's own line
	// cannot be used (0: a day).
	LineGrace time.Duration
	// ExitsEvery is how often the exits of the computer's line and of its usual way are
	// compared (0: once an hour).
	ExitsEvery time.Duration
	// MayGoBack is upgrade.Options.MayGoBack.
	MayGoBack func(path string) error
	// NotNow is upgrade.Options.NotNow.
	NotNow func() error
	// ParkRoundBudget is the park budget of one round over the gateways; 0 is
	// session.ParkRoundBudget. Only tests set it.
	ParkRoundBudget time.Duration
	// Awake is the phone the agent runs on (package awake), nil elsewhere: it is
	// woken for heartbeats and reconnects and held awake while something runs.
	Awake awake.Keeper
	// NetType gives hello's net_type, asked at every hello (v1.5, android: the
	// transport of the phone's default network); nil leaves it out.
	NetType func() string
	// Emulator is hello's emulator (v1.5, android); nil leaves it out.
	Emulator *bool
	// PackageVersion is hello's package_version (v1.5, openwrt: the version of
	// the package that installed the agent); "" leaves it out.
	PackageVersion string
	// ContainerEngine and ContainerRootless are hello's container_engine and
	// container_rootless (platform.Container, read once by the command): the
	// engine of the container the agent runs in and whether a Podman container
	// runs without root. "" and nil leave them out (no container).
	ContainerEngine   string
	ContainerRootless *bool

	BackoffMin, BackoffMax time.Duration
	// ReconnectSpread bounds the random wait before the first reconnect after a
	// session ended (the wait is at least the backoff): when a gateway goes
	// away, its nodes then come back over this long instead of all within the
	// first second. Zero means the default, 5 seconds but at most BackoffMax.
	ReconnectSpread time.Duration
	LongWait        time.Duration // after protocol_version, auth_failed or duplicate_session
	DisabledWait    time.Duration // after node_disabled
	DrainTimeout    time.Duration
	StatusEvery     time.Duration
	// Recheck returns what the node can do now, like Setup's list, which it
	// replaces for the executor too (caps.Watch). It is asked every CapsEvery (0: 30 s);
	// a new hello goes out at most every CapsHello (0: 10 minutes), see capsLoop. nil:
	// the list stays what it was at the start.
	Recheck   func(ctx context.Context) []proto.Capability
	CapsEvery time.Duration
	CapsHello time.Duration
	// Stuck is called when Run has not returned StopTimeout after it was told to stop, or decided to restart: something it
	// waits for does not end (a read of a dead disk, a lookup that ignores its context). The process manager acts only when
	// the process ends, so without this an agent that wants to restart after an upgrade would stay, connected to nothing,
	// until somebody looks. The command ends the process. nil: Run waits for as long as it takes. StopTimeout zero means
	// the default, 1 minute.
	Stuck       func(restart bool)
	StopTimeout time.Duration
	// Prober measures the candidates for the registry refresh (decide); nil
	// means TLS handshakes, the fastest of two. ConnectProber measures them for
	// a connect round (reconnect.go); nil means one TLS handshake each, or
	// Prober when the caller set Prober.
	Prober        gwselect.Prober
	ConnectProber gwselect.Prober
	Now           func() time.Time
	SysRoot       string
	Getenv        func(string) string
	// KernelSynced is the router clock wait's kernel NTP check (nil:
	// sysinfo.KernelSynced); tests replace it.
	KernelSynced func() (bool, error)

	// Following the gateway registry while connected.
	//
	// MigrateMaxDelay bounds the random delay before the agent moves away from
	// a gateway that left the active list (or that it can no longer reach, or
	// off the fallback once a gateway answers), and before the one retry of a
	// revision-triggered refresh that could not reach the center; a twentieth
	// of it (at most 30 seconds) bounds the random wait before such a
	// refresh's first fetch; default 10 minutes. SwitchMaxDelay bounds the
	// random delay before it moves to a much faster gateway; default 60
	// minutes. RefreshEvery is the safety-net period of the bootstrap refresh
	// while connected, each period drawn uniformly from [0.9, 1.1] ×
	// RefreshEvery; default 6 hours. LookAgain is how long after a new list the
	// agent measures once more when the first measurement gave no reason to move,
	// drawn uniformly from [1, 2] × LookAgain (registry.go); default 10 minutes.
	// Rand returns a uniform number in [0, 1)
	// for these delays and must be safe for concurrent use (it is called from
	// several goroutines); nil means math/rand/v2's Float64.
	MigrateMaxDelay time.Duration
	SwitchMaxDelay  time.Duration
	RefreshEvery    time.Duration
	LookAgain       time.Duration
	Rand            func() float64

	// Probing the gateways while connected (probe.go).
	//
	// ProbeEvery is the shortest time between two probes of one gateway: each
	// gateway of the current list, the one of the session included, is probed
	// soon after the first welcome of the process and then once per period drawn
	// uniformly from [1, 1.2] × ProbeEvery with Rand, on a schedule that reconnects
	// keep; zero means the default, 6 hours. Until a gateway has accepted a probe, a
	// failed one is repeated after [1, 1.2] × ProbeRetry, twice as long each time, up
	// to the period; zero means the default, 15 minutes: a gateway allows a node 6
	// probes an hour.
	// ProbeSpacing bounds the random pause (uniform [0, ProbeSpacing]) before
	// every probe of a round but the first; zero means the default, 2 seconds,
	// and a negative value means no pause (tests). ProbeSettle bounds the random
	// wait after a welcome before gateways that are due are probed, at least a fifth
	// of it; zero means the default, 5 minutes, and a negative value means no wait
	// (tests). Probes run only while fewer than ProbeIdleBelow
	// tasks run (zero means the default, 2); otherwise the due gateways are put
	// off by ProbeBusyRetry (zero means the default, 10 minutes).
	ProbeEvery     time.Duration
	ProbeRetry     time.Duration
	ProbeSpacing   time.Duration
	ProbeSettle    time.Duration
	ProbeIdleBelow int
	ProbeBusyRetry time.Duration

	// The self-measurement (v1.2, package perf; perf.go here). MeasurePerf runs
	// one; nil means perf.Measure with the host's load. The first runs a random
	// part of PerfFirst after registration (zero means the default, 1 minute;
	// negative means at once, tests), the next ones a period drawn uniformly
	// from [0.9, 1.1] × PerfEvery apart (zero means the default, 1 hour). While
	// a task runs a measurement waits, PerfBusyRetry at a time (zero means the
	// default, 1 minute), at most PerfMaxPostpone in all (zero means the
	// default, 15 minutes): a node that is never idle still measures, under its
	// load.
	MeasurePerf     func(context.Context) (proto.Perf, error)
	PerfFirst       time.Duration
	PerfEvery       time.Duration
	PerfBusyRetry   time.Duration
	PerfMaxPostpone time.Duration
	// NameServers keeps the node's own name servers (cmd/cloudme-test-agent makes and
	// runs it): its state goes into heartbeats and, with the addresses, into the status
	// file. nil: neither.
	NameServers *nameservers.Keeper
	// LogCounters, when set, returns counters of the measurement code as
	// key-value pairs (cmd/cloudme-test-agent: traceprobe's
	// cmt_icmp_sync_capped_total and cmt_icmp_refused_after_drops_total),
	// which the agent writes into the log line of every self-measurement,
	// failed ones too: about hourly. The runtime does not import the probe
	// packages; the program wires them in, as Setup.
	LogCounters func() []any
}

type agent struct {
	c            Config
	log          *slog.Logger
	api          *centerapi.Client
	lim          *limits.Limits
	buf          *resultbuf.Buffer
	mgr          *tasks.Manager
	upg          *upgrade.Upgrader
	guard        *admitCounter // the upgrade download's Checker, wrapped; see applyUpgrade
	upgMu        sync.Mutex    // one applyUpgrade at a time, rollback frames excepted
	sys          sysinfo.Reader
	caps         atomic.Pointer[[]proto.Capability] // hello's list; Setup replaces it before registration
	live         *liveRunner
	id           identity.Identity
	started      time.Time
	ctx          context.Context
	cancel       context.CancelCauseFunc
	restartOnce  sync.Once
	restarting   atomic.Bool
	confirmed    atomic.Bool
	line         lineWatch // the option to use the computer's own line
	apiHTTP      *http.Transport
	centerInside atomic.Bool // the center's last answer came from a private address (gwaddress.go)
	centerSeen   atomic.Bool // it has answered this process
	welcomed     atomic.Bool // an upgrade reached welcome, but Confirm could not save that
	turnedAway   atomic.Bool // a gateway turned this node away for now since the health window began (healthWatch)
	tried        atomic.Bool // a connection attempt has ended since then

	// Upgrade frames wait here for applyUpgrade (queueUpgrade): one slot and
	// one busy flag per kind, offers [0] and rollbacks [1], guarded by upgQMu.
	upgQMu   sync.Mutex
	upgQ     [2]*proto.Upgrade
	upgQBusy [2]bool

	// Every goroutine the agent starts goes through spawn; Run waits for them
	// before it returns.
	bgMu     sync.Mutex
	bgClosed bool
	bg       sync.WaitGroup

	stMu sync.Mutex // guards st and blockNote
	st   Status
	// blockNote is why the last upgrade download the guard refused was refused
	// (blockedDownloadMessage), "" when there is none. It outlives welcome, which
	// resets last_error, and reconnects; see applyUpgrade.
	blockNote string
	wMu       sync.Mutex // orders the status file writes: the last write holds the latest state
	wrote     struct {   // the last status file (wMu): when, and what it said (Status.texts)
		at        time.Time
		all, rest string
	}

	// Following the gateway registry (registry.go). regMu guards these fields; it
	// is never held across network or file I/O, and the task manager's lock may
	// be taken while holding it, never the reverse.
	regMu        sync.Mutex
	boot         proto.Bootstrap // the gateway list the next round starts from
	bootGen      uint64          // +1 whenever boot is replaced
	bootFresh    bool            // boot is this round's answer from the center
	bootSynced   bool            // boot is known to be the list of revision knownRev
	knownRev     string          // the gateway-list revision last acted on
	lastRev      string          // the last non-empty revision seen in welcome or config
	cur          *live           // the welcomed session; nil between sessions
	refreshing   bool            // a refresh is running (or waiting to retry)
	refreshAgain bool            // run one more refresh after the running one
	againByRev   bool            // a new revision asked for that run
	refreshKick  chan struct{}   // capacity 1: wakes a refresh waiting to retry

	// The probe schedule (probe.go): when each gateway is due next. probeMu
	// guards probeNext and is never held across network I/O.
	probeMu   sync.Mutex
	probeNext map[string]probeTurn

	rank rankCache // the connect loop's last ranking (reconnect.go); its goroutine only

	// The latest self-measurement (perf.go) and the number of measurements so
	// far: each session's heartbeats send a new one once (sessionHeartbeat).
	perfLast atomic.Pointer[proto.Perf]
	perfGen  atomic.Uint64
}

func withDefaults(c Config) (Config, error) {
	if c.TLS == nil {
		return c, errors.New("agent: Config.TLS is required")
	}
	if c.Settings.CenterURL == "" || c.Settings.FallbackURL == "" {
		return c, errors.New("agent: center and fallback URLs are required")
	}
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&c.BackoffMin, time.Second)
	def(&c.BackoffMax, 5*time.Minute)
	def(&c.LongWait, 10*time.Minute)
	def(&c.DisabledWait, 30*time.Minute)
	def(&c.DrainTimeout, 2*time.Minute)
	def(&c.StatusEvery, 5*time.Second)
	def(&c.SaveRetry, time.Minute)
	def(&c.BlockedRetry, blockedRetry)
	if c.HealthStep == nil {
		c.HealthStep = func(ctx context.Context, d time.Duration) time.Duration {
			start := time.Now()
			sleepOn(ctx, d)
			return time.Since(start)
		}
	}
	def(&c.ExitsEvery, exitsEvery)
	def(&c.LineGrace, lineGrace)
	if c.Reach == nil {
		c.Reach = egress.Reach
	}
	def(&c.StopTimeout, time.Minute)
	def(&c.CapsEvery, 30*time.Second)
	def(&c.CapsHello, 10*time.Minute)
	def(&c.Settings.UpgradeHealth, 2*time.Minute)
	def(&c.Profile.TrafficSaveEvery, 5*time.Minute)
	def(&c.MigrateMaxDelay, 10*time.Minute)
	def(&c.SwitchMaxDelay, time.Hour)
	def(&c.RefreshEvery, 6*time.Hour)
	def(&c.LookAgain, 10*time.Minute)
	def(&c.ProbeEvery, 6*time.Hour)
	def(&c.ProbeRetry, 15*time.Minute)
	if c.ProbeSpacing == 0 {
		c.ProbeSpacing = 2 * time.Second
	}
	if c.ProbeSettle == 0 {
		c.ProbeSettle = 5 * time.Minute
	}
	if c.ProbeIdleBelow <= 0 {
		c.ProbeIdleBelow = 2
	}
	def(&c.ProbeBusyRetry, 10*time.Minute)
	if c.PerfFirst == 0 {
		c.PerfFirst = time.Minute
	}
	def(&c.PerfEvery, time.Hour)
	def(&c.PerfBusyRetry, time.Minute)
	def(&c.PerfMaxPostpone, 15*time.Minute)
	def(&c.ChainRefreshEvery, 24*time.Hour)
	if c.Rand == nil {
		c.Rand = rand.Float64
	}
	if c.Log == nil {
		c.Log = slog.New(slog.DiscardHandler)
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Getenv == nil {
		c.Getenv = os.Getenv
	}
	if c.ConnectProber == nil {
		c.ConnectProber = c.Prober // a caller's prober measures both
	}
	if c.ReconnectSpread <= 0 {
		c.ReconnectSpread = min(5*time.Second, c.BackoffMax)
	}
	if c.Runner == nil {
		c.Runner = tasks.Unsupported{}
	}
	if c.UpgradeChecker == nil {
		g, err := netguard.New(netguard.Options{})
		if err != nil {
			return c, fmt.Errorf("agent: upgrade download guard: %w", err)
		}
		c.UpgradeChecker = g
	}
	if c.Caps == nil {
		c.Caps = []proto.Capability{}
	}
	return c, nil
}

// newAPIHTTP returns the HTTP client for the center API. Register carries the
// install token, so a redirect may only stay on https and on the center's own
// host and port.
func newAPIHTTP(base string, rt http.RoundTripper) *http.Client {
	baseURL, _ := url.Parse(base)
	return &http.Client{Transport: rt, Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("agent: stopped after 10 redirects")
			}
			if req.URL.Scheme != "https" || baseURL == nil || !sameHostPort(req.URL, baseURL) {
				return fmt.Errorf("agent: refusing a redirect to %s (not the center)", req.URL.Redacted())
			}
			return nil
		}}
}

func sameHostPort(a, b *url.URL) bool {
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		return "443"
	}
	return a.Hostname() != "" && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

func newAgent(c Config) *agent {
	a := &agent{c: c, log: c.Log, started: time.Now(), refreshKick: make(chan struct{}, 1)}
	// The transport gets its own copy of the TLS config: net/http adds "h2" to the
	// NextProtos of the config it is given, and the same c.TLS is what the
	// WebSocket dials use, which must speak HTTP/1.1 only.
	transport := &http.Transport{TLSClientConfig: c.TLS.Clone(), ForceAttemptHTTP2: true, DialContext: egress.DialContext(nil)}
	a.apiHTTP = transport
	if a.c.Prober == nil {
		a.c.Prober = gwselect.GuardedTLSProber(c.TLS, 5*time.Second, 2, a.gatewayControl)
	}
	if a.c.ConnectProber == nil {
		a.c.ConnectProber = gwselect.GuardedTLSProber(c.TLS, 5*time.Second, 1, a.gatewayControl)
	}
	a.api = &centerapi.Client{BaseURL: c.Settings.CenterURL, UserAgent: a.userAgent(),
		HTTP: newAPIHTTP(c.Settings.CenterURL, transport), Log: c.Log}
	a.lim = limits.New(limits.Options{Profile: c.Profile, Settings: c.Settings,
		StorePath: filepath.Join(c.Profile.StateDir, "traffic.json"), Now: c.Now})
	a.buf = resultbuf.New(c.Profile.ResultBufferBytes, a.clock) // the center does not wait for a result while the computer sleeps
	a.sys = sysinfo.Reader{Root: c.SysRoot}
	a.caps.Store(&c.Caps)
	a.live = &liveRunner{r: c.Runner, traffic: c.Traffic}
	traffic := c.Traffic
	if traffic != nil || c.Setup != nil {
		traffic = a.live.estimate // Setup may bring the estimate
	}
	a.mgr = tasks.NewManager(tasks.Options{Awake: a.c.Awake, Runner: a.live, Traffic: traffic, Limits: a.lim, Buffer: a.buf,
		Load1: a.sys.Load1, Now: c.Now, Log: c.Log})
	upHTTP := &http.Client{Transport: transport, Timeout: 10 * time.Minute}
	// withDefaults leaves c.UpgradeChecker non-nil (the production guard), so the
	// download is always guarded, and always through the counter.
	a.guard = &admitCounter{Checker: c.UpgradeChecker}
	a.upg = upgrade.New(upgrade.Options{BinDir: c.Profile.BinDir, Self: c.Self, Platform: c.Profile.Platform,
		Arch: c.Arch, Key: c.ReleaseKey, KeyNext: c.ReleaseKeyNext, StateDir: c.Profile.StateDir,
		Channel: a.channel(), HTTP: upHTTP, Checker: a.guard,
		AllowedOrigin: c.Settings.CenterURL, PinFile: c.PinFile,
		Resolver: c.UpgradeResolver, Now: c.Now, Log: c.Log, Save: c.SaveUpgrade, MayGoBack: c.MayGoBack, NotNow: c.NotNow})
	a.st = Status{Version: c.Self.Version, Platform: string(c.Profile.Platform), Phase: "starting"}
	if a.c.MeasurePerf == nil {
		a.c.MeasurePerf = func(ctx context.Context) (proto.Perf, error) {
			return perf.Measure(ctx, perf.Options{Load1: a.sys.Load1})
		}
	}
	return a
}

func (a *agent) userAgent() string {
	return fmt.Sprintf("CloudMeTest-Agent/%s (%s; %s)", a.c.Self.Version, a.c.Profile.Platform, a.c.Arch)
}

// spawn runs f on a goroutine that Run waits for. It reports false, without
// running f, once Run is shutting down.
func (a *agent) spawn(f func()) bool {
	a.bgMu.Lock()
	defer a.bgMu.Unlock()
	if a.bgClosed {
		return false
	}
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		f()
	}()
	return true
}

// clock is Config.Now with the time the computer or the phone was asleep, which Go's
// monotonic clock leaves out. It is for lengths of time only.
func (a *agent) clock() time.Time { return a.c.Now().Add(awake.Asleep(a.c.Awake)) }

// Run runs the agent until ctx is cancelled (nil) or a restart is needed (ErrRestart).
func Run(ctx context.Context, c Config) error {
	c, err := withDefaults(c)
	if err != nil {
		return err
	}
	p := c.Profile
	// The directories exist before the upgrader is built: it resolves symlinks of
	// the bin directory, and the paths in state.json must match the running binary's.
	// The order is fixed, so that a directory inside another one (the bin
	// directory inside the state directory on linux and docker) never creates
	// the outer one with its own mode.
	for _, d := range []struct {
		dir  string
		mode os.FileMode
	}{{p.ConfigDir, 0o700}, {p.StateDir, 0o700}, {p.RunDir, 0o755}, {p.BinDir, 0o755}} {
		if err := os.MkdirAll(d.dir, d.mode); err != nil {
			return fmt.Errorf("agent: %w", err)
		}
	}
	a := newAgent(c)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	a.ctx, a.cancel = ctx, cancel
	defer a.watchStop(ctx)()
	limits.ApplyMemLimit(a.lim.MemLimitBytes(), a.c.Getenv)
	for _, w := range a.c.Settings.Warnings {
		a.log.Warn(w)
	}
	a.writeStatus()
	a.spawn(func() { a.background(ctx) })
	a.run(ctx)
	cancel(nil)

	// Stop what is running: no goroutine of the agent outlives Run. Tasks still
	// running are cancelled (their traffic is counted before the final save).
	a.bgMu.Lock()
	a.bgClosed = true
	a.bgMu.Unlock()
	a.bg.Wait()
	stopped, stop := context.WithCancel(context.Background())
	stop()
	a.mgr.Drain(stopped)
	if err := a.lim.Save(); err != nil {
		a.log.Warn("cannot save traffic counters", "err", err)
	}
	a.setStatus(func(s *Status) { s.Connected, s.GatewayID, s.Phase = false, "", "stopped" })
	a.writeStatus()
	if errors.Is(context.Cause(ctx), ErrRestart) {
		return ErrRestart
	}
	if err := a.upg.Stopped(); err != nil {
		a.log.Warn("cannot take back the start of the new version", "err", err)
	}
	return nil
}

// watchStop calls Config.Stuck when Run is still there StopTimeout after ctx ended. The returned function, which Run calls
// when it returns, ends the watch.
func (a *agent) watchStop(ctx context.Context) (returned func()) {
	if a.c.Stuck == nil {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-done:
			return
		case <-ctx.Done():
		}
		t := time.NewTimer(a.c.StopTimeout)
		defer t.Stop()
		select {
		case <-done:
		case <-t.C:
			a.log.Error("something does not end; stopping without it", "waited", a.c.StopTimeout)
			a.c.Stuck(errors.Is(context.Cause(ctx), ErrRestart))
		}
	}()
	return sync.OnceFunc(func() { close(done) })
}

func (a *agent) run(ctx context.Context) {
	if a.c.Profile.Router {
		a.phase("clock")
		err := sysinfo.WaitClock(ctx, sysinfo.ClockOptions{Floor: sysinfo.ClockFloor(version.BuildTime()),
			RequireSync: true, Synced: a.c.KernelSynced, Confirm: a.confirmClock, Now: a.c.Now,
			MaxWait: a.c.Settings.ClockWait})
		if errors.Is(err, sysinfo.ErrClockUnsynced) {
			a.log.Warn("clock not confirmed by NTP; TLS may fail until it is", "err", err)
		} else if err != nil {
			return
		}
	}
	// The health window starts here: after the clock wait (a router may wait
	// longer for NTP than the window lasts) and before registration, which can
	// block for good (identity_error, need_token, token_rejected). A new version
	// stuck there never reaches welcome, and without the watch it would stay
	// offline on the unconfirmed binary, because the launcher only decides again
	// on the next process start.
	if a.upg.PendingForSelf() {
		if err := a.upg.Began(); err != nil {
			a.log.Warn("cannot put the new version's deadline off", "err", err)
		}
		a.spawn(func() { a.healthWatch(ctx) })
	} else if a.upg.Behind() {
		a.spawn(a.catchUp)
	}
	// The executor and the capabilities come now, when the network of a router
	// can be trusted (Config.Setup). The health window covers it.
	if a.c.Setup != nil {
		a.phase("starting")
		if !a.setup(ctx) {
			return
		}
	}
	a.spawn(func() { egress.Watch(ctx) })
	if egress.On() {
		a.spawn(func() { a.followLine(ctx) })
	}
	if !a.waitLine(ctx) || !a.register(ctx) {
		return
	}
	a.spawn(func() { a.perfLoop(ctx) })
	a.spawn(func() { a.chainLoop(ctx) })
	if a.c.Recheck != nil {
		a.spawn(func() { a.capsLoop(ctx) })
	}
	a.connectLoop(ctx)
}

// clockCheckTimeout bounds one comparison with the center's clock.
const clockCheckTimeout = 15 * time.Second

// confirmClock is the router clock wait's Confirm: the center's time, read over
// verified HTTPS (centerapi.CheckClock), stands in for the kernel's NTP flag,
// which BusyBox ntpd (OpenWrt) often never clears although it has set the clock.
// It confirms only a clock within centerapi.MaxClockSkew of the center's; any
// other answer, or none, leaves the wait as it was.
func (a *agent) confirmClock(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, clockCheckTimeout)
	defer cancel()
	err := a.api.CheckClock(cctx, centerapi.BootstrapQuery{Platform: a.c.Profile.Platform, Arch: a.c.Arch,
		Version: a.c.Self.Version, Channel: a.channel()}, a.c.Now)
	if err != nil {
		a.log.Info("clock not yet confirmed by the center's time", "err", err)
		return err
	}
	a.log.Info("clock confirmed by the center's time (the kernel does not report NTP sync)")
	return nil
}

func (a *agent) phase(p string) {
	a.setStatus(func(s *Status) { s.Phase = p })
	a.writeStatus()
}

// block shows why the agent cannot go on and waits for the owner to fix it (a
// restart by the process manager would only repeat the log lines).
func (a *agent) block(ctx context.Context, phase string, err error) {
	a.setStatus(func(s *Status) {
		s.Phase = phase
		if err != nil {
			s.LastError = err.Error()
		}
	})
	a.writeStatus()
	a.log.Error("waiting for the node owner", "phase", phase, "err", err)
	<-ctx.Done()
}

// register makes sure the node has an ID. It returns false when the agent must
// not continue (it then waits until ctx is done).
func (a *agent) register(ctx context.Context) bool {
	id, err := identity.LoadOrCreate(a.c.Profile.ConfigDir)
	if err != nil {
		a.block(ctx, "identity_error", err)
		return false
	}
	if id.NodeID != "" {
		a.id = id
		a.setStatus(func(s *Status) { s.NodeID = id.NodeID })
		return true
	}
	if a.c.Settings.Token == "" {
		a.block(ctx, "need_token", errors.New("no install token configured"))
		return false
	}
	a.phase(phaseRegistering)
	bo := backoff.Backoff{Min: a.c.BackoffMin, Max: a.c.BackoffMax}
	for {
		a.lineRound()
		resp, err := a.api.Register(ctx, proto.RegisterRequest{Token: a.c.Settings.Token,
			PublicKey: id.PublicKeyBase64(), AgentVersion: a.c.Self.Version, Platform: a.c.Profile.Platform,
			OS: runtime.GOOS, Arch: a.c.Arch})
		a.centerSaid(err)
		if err == nil {
			if id, err = id.WithNodeID(a.c.Profile.ConfigDir, resp.NodeID); err != nil {
				a.block(ctx, "identity_error", err)
				return false
			}
			a.id = id
			a.setStatus(func(s *Status) { s.NodeID = id.NodeID; s.LastError = "" })
			a.log.Info("registered", "node", id.NodeID)
			return true
		}
		if ctx.Err() != nil {
			return false // stopped: not a failure of the registration
		}
		if centerapi.IsPermanent(err) {
			a.block(ctx, "token_rejected", err)
			return false
		}
		a.log.Warn("registration failed, retrying", "err", err)
		a.setStatus(func(s *Status) { s.LastError = err.Error() })
		phase, wait := a.registerWait(ctx, bo.Next())
		a.phase(phase)
		if awake.Sleep(ctx, a.c.Awake, wait) != nil || !a.waitLine(ctx) {
			return false
		}
	}
}

// channel is the owner's release channel (CMT_CHANNEL, default stable). It is
// sent in hello.channel, by which the gateway pushes upgrades (a beta node gets
// the newer of beta and stable), and in the bootstrap query.
func (a *agent) channel() string {
	if a.c.Settings.Channel == "" {
		return proto.ChannelStable
	}
	return a.c.Settings.Channel
}

func (a *agent) bootstrapCache() string {
	return filepath.Join(a.c.Profile.StateDir, "bootstrap.json")
}

// bootSource says where a round's gateway list came from.
type bootSource int

const (
	fromCenter   bootSource = iota // the center's answer to this round's request
	fromPrev                       // the list of the previous round (or of a refresh)
	fromDisk                       // the disk cache
	fromSettings                   // only the configured fallback
	// fromEmptyAnswer: the center answered without gateways. Its gateway list is
	// not trusted, so the gateways are the last known ones (as after a failed
	// fetch), but its fallback URL, minimum version and upgrade offer apply.
	fromEmptyAnswer
)

// bootstrap returns the gateway list for the next round of connection attempts:
// the center's answer; if the center cannot be reached, or answers without any
// gateway (all disabled, or a mistake of the center: it is not trusted, as in a
// refresh), the list of the previous round (prev) when it has gateways; else the
// list cached on disk, which carries the IP-direct addresses and pins and so
// lets an agent connect while the center's name is blocked; else prev's
// fallback-only list; failing all that only the configured fallback. A prev
// without gateways must not hide a good cache for the rest of the process. An
// upgrade offer is only ever taken from a fresh answer, so an answer without
// gateways still brings its own fallback URL, minimum version and upgrade offer.
func (a *agent) bootstrap(ctx context.Context, prev proto.Bootstrap) (proto.Bootstrap, bootSource) {
	fresh, err := a.fetchBootstrap(ctx)
	if err == nil && len(fresh.Gateways) > 0 {
		return fresh, fromCenter
	}
	switch {
	case ctx.Err() != nil:
		// Stopped: not a failure of the center; the caller returns right away.
	case err != nil:
		a.log.Warn("bootstrap failed, using the last known gateway list", "err", err)
	default:
		a.log.Warn("bootstrap lists no gateways, using the last known gateway list")
	}
	b, src := a.lastKnown(prev)
	if err != nil {
		return b, src
	}
	b.FallbackURL, b.MinAgentVersion, b.Upgrade = fresh.FallbackURL, fresh.MinAgentVersion, fresh.Upgrade
	return b, fromEmptyAnswer
}

// lastKnown is the gateway list when the center gave none: see bootstrap. It
// never carries an upgrade offer.
func (a *agent) lastKnown(prev proto.Bootstrap) (proto.Bootstrap, bootSource) {
	prev.Upgrade = nil
	if len(prev.Gateways) > 0 {
		return prev, fromPrev
	}
	if cached, in, err := centerapi.LoadCacheFrom(a.bootstrapCache()); err == nil && (len(cached.Gateways) > 0 || prev.FallbackURL == "") {
		if !a.centerSeen.Load() {
			a.centerInside.Store(in)
		}
		cached.Upgrade = nil
		if cached.FallbackURL == "" {
			cached.FallbackURL = cmp.Or(prev.FallbackURL, a.c.Settings.FallbackURL)
		}
		return cached, fromDisk
	}
	if prev.FallbackURL != "" {
		return prev, fromPrev
	}
	return proto.Bootstrap{Gateways: []proto.GatewayInfo{}, FallbackURL: a.c.Settings.FallbackURL}, fromSettings
}

// fetchBootstrap asks the center and caches a usable answer.
func (a *agent) fetchBootstrap(ctx context.Context) (proto.Bootstrap, error) {
	cctx, cancel := context.WithTimeout(ctx, bootstrapTimeout)
	defer cancel()
	cctx, at := traceCenter(cctx)
	b, err := a.api.Bootstrap(cctx, centerapi.BootstrapQuery{Platform: a.c.Profile.Platform, Arch: a.c.Arch,
		Version: a.c.Self.Version, Channel: a.channel()})
	a.centerSaid(err)
	if err != nil {
		return proto.Bootstrap{}, err
	}
	a.sawCenter(at)
	if b.FallbackURL == "" {
		b.FallbackURL = a.c.Settings.FallbackURL
	}
	// An answer without gateways never replaces the cache: it must not wipe the
	// addresses and pins of a good one (the connect loop and refresh say so in
	// their own warning).
	if len(b.Gateways) > 0 {
		if err := centerapi.SaveCacheFrom(a.bootstrapCache(), b, a.centerInside.Load()); err != nil {
			a.log.Warn("cannot cache bootstrap", "err", err)
		}
	}
	if b.MinAgentVersion != "" && b.Upgrade == nil {
		if c, err := version.Compare(a.c.Self.Version, b.MinAgentVersion); err == nil && c < 0 {
			a.log.Warn("this agent is older than the minimum version and no upgrade is offered",
				"min", b.MinAgentVersion)
		}
	}
	return b, nil
}

// candidates orders the places to connect to: gateway domains by latency, then
// their IP-direct addresses, then the fallback.
func (a *agent) candidates(ctx context.Context, b proto.Bootstrap) []gwselect.Candidate {
	return gwselect.Rank(ctx, b, a.c.Prober)
}

func (a *agent) connectLoop(ctx context.Context) {
	bo := backoff.Backoff{Min: a.c.BackoffMin, Max: a.c.BackoffMax}
	// A phone stays awake for the bootstrap, an upgrade it offers and the probes
	// of the gateways; the sessions hold it themselves.
	release := func() {}
	defer func() { release() }()
	// A round of a computer that sleeps (a Mac) ends when it has slept: what it was
	// doing, a session or a wait, is over, and the next one begins at once.
	round, unwatch := ctx, func() {}
	defer func() { unwatch() }()
	for ctx.Err() == nil {
		if awake.Slept(round) {
			a.log.Info("the computer was asleep, connecting again")
			bo.Reset()
			a.rank = rankCache{} // it may have woken up in another network
		} else if lineMoved(round) {
			a.log.Info("connecting again over this computer's line")
			bo.Reset()
			a.rank = rankCache{}
		}
		unwatch()
		if !a.waitLine(ctx) {
			return
		}
		round, unwatch = a.round(ctx)
		a.lineRound()
		release()
		release = awake.Hold(a.c.Awake, roundAwake)
		boot, freshMin := a.nextBootstrap(round)
		if ctx.Err() != nil {
			return
		}
		if cutOff(round) {
			continue
		}
		if boot.Upgrade != nil {
			a.applyUpgrade(ctx, *boot.Upgrade, true)
		}
		if a.restarting.Load() {
			<-ctx.Done() // draining; Run returns ErrRestart
			return
		}
		if floor := a.belowMinimum(freshMin); floor != "" && !a.upg.PendingForSelf() {
			// proto.Bootstrap: an agent older than min_agent_version applies the
			// offered upgrade before it connects. None could be installed: ask the
			// center again after the long wait, instead of handshaking with every
			// gateway each round. Only a fresh answer of the center counts (a cached
			// list has no offer), and a new version that still waits for its welcome
			// connects anyway: without a welcome the health window would roll it back.
			msg := fmt.Sprintf("agent %s is older than the minimum version %s and no upgrade could be installed",
				a.c.Self.Version, floor)
			a.log.Warn(msg+"; waiting", "wait", a.c.LongWait)
			a.setStatus(func(s *Status) {
				if s.LastError = msg; a.blockNote != "" { // why none could be
					s.LastError += ": " + a.blockNote
				}
			})
			a.phase("waiting")
			release()
			if awake.Sleep(ctx, a.c.Awake, a.c.LongWait) != nil {
				return
			}
			continue
		}
		var wait time.Duration
		migrating := false
		// A candidate refused before welcome (down, draining, or an error frame) is
		// followed by the next one at once; the backoff only applies after a round
		// in which none was welcomed or after a session that ended. An error frame
		// before welcome is that gateway's answer: one gateway, perhaps a
		// compromised one that measures fastest, must not keep the node from the
		// others, so its long wait applies only when no candidate of the round
		// welcomes the node. Its other candidates (IP-direct addresses) are skipped
		// for the round: the refusal comes from the center's directory (auth_failed,
		// node_disabled) or the gateway's protocol, not from the path.
		known := make([]string, 0, len(boot.Gateways))
		for _, g := range boot.Gateways {
			known = append(known, g.ID)
		}
		// The fallback entry is no gateway of the list (its ID "fallback" is the
		// agent's own name for it), so it neither reads nor writes the set.
		refused := map[string]bool{}
		ended := false  // a welcomed session ended in this round
		turned := false // a gateway turned the node away for now in this round
		// The round's park budget. Gateways that hold the handshake while their
		// center is down may do so for this long in all; then the rest of the round
		// declares nothing and is refused at once.
		var parked time.Duration
		cands := a.connectCandidates(round, boot)
		release()
		for _, cand := range cands {
			if !cand.Fallback && refused[cand.ID] {
				continue
			}
			res, err := a.session(round, cand, known, max(a.parkRoundBudget()-parked, 0))
			parked += res.Parked
			if res.Answered {
				a.lineAnswers()
			}
			if ctx.Err() != nil {
				return
			}
			if cutOff(round) {
				break
			}
			if errors.Is(err, errMigrating) {
				// The agent left the gateway on purpose: fetch the new list and connect to
				// its fastest gateway at once, measured anew (a kept ranking could still
				// put the gateway just left first).
				bo.Reset()
				a.rank = rankCache{}
				migrating = true
				break
			}
			if res.Welcomed && res.Connected >= healthySession {
				bo.Reset()
			}
			w := a.remoteWait(err)
			if res.Welcomed {
				wait = w // how the session ended decides (duplicate_session)
				ended = true
				break
			}
			wait = max(wait, w)
			a.unreachable(cand, err)
			var re *session.RemoteError
			if errors.As(err, &re) && !cand.Fallback {
				refused[cand.ID] = true
			}
			if errors.Is(err, session.ErrTryLater) || re != nil && re.Code == proto.CodeInternal {
				turned = true
				a.turnedAway.Store(true)
			}
			a.tried.Store(true)
			if a.restarting.Load() {
				break
			}
		}
		if migrating || cutOff(round) {
			continue
		}
		d := bo.Next()
		if ended {
			// Spread the reconnects of all the nodes a gateway lost at once.
			d = max(d, time.Duration(a.rand()*float64(a.c.ReconnectSpread)))
		}
		if !a.confirmed.Load() && a.upg.PendingForSelf() {
			d = min(d, a.c.Settings.UpgradeHealth/4) // a version that waits for its welcome has no time for long backoffs
			if turned {
				// Nor for the long wait another gateway asked for: the one that is busy
				// now has to be tried again within the window.
				wait = min(wait, a.c.Settings.UpgradeHealth/2)
			}
		}
		waiting := round
		if wait > d {
			d, waiting = wait, ctx // what the gateway asked for holds after a sleep too
		}
		phase := "waiting"
		if !ended && a.lineBlocked(round) {
			phase = PhaseNoLine
			d = min(d, a.c.BlockedRetry)
		}
		a.phase(phase)
		if awake.Sleep(waiting, a.c.Awake, d) != nil && ctx.Err() != nil {
			return
		}
	}
}

// parkRoundBudget is Config.ParkRoundBudget or its default.
func (a *agent) parkRoundBudget() time.Duration {
	if a.c.ParkRoundBudget > 0 {
		return a.c.ParkRoundBudget
	}
	return session.ParkRoundBudget
}

// remoteWait is how long to wait after a session that ended with err: the
// long waits of the error frames that say retrying soon is pointless, else 0.
func (a *agent) remoteWait(err error) time.Duration {
	var re *session.RemoteError
	if !errors.As(err, &re) {
		return 0
	}
	switch re.Code {
	case proto.CodeProtocolVersion, proto.CodeAuthFailed, proto.CodeDuplicateSession:
		// duplicate_session: another process uses this identity; do not take
		// the session back right away.
		return a.c.LongWait
	case proto.CodeNodeDisabled:
		return a.c.DisabledWait
	}
	return 0
}

// belowMinimum returns floor when this agent is older than it, else "" (also
// when either version does not parse).
func (a *agent) belowMinimum(floor string) string {
	if floor == "" {
		return ""
	}
	if c, err := version.Compare(a.c.Self.Version, floor); err != nil || c >= 0 {
		return ""
	}
	return floor
}

// helloReport returns the upgrade report for the hello. state.json is not
// trusted to be small, and a hello of 16 KiB or more is refused by every
// gateway, so the free-text fields are cut.
func helloReport(r *proto.UpgradeReport) *proto.UpgradeReport {
	if r == nil {
		return nil
	}
	c := *r
	c.FromVersion, c.ToVersion = cut(c.FromVersion, maxReportVersion), cut(c.ToVersion, maxReportVersion)
	c.Outcome, c.Reason = cut(c.Outcome, maxReportOutcome), cut(c.Reason, maxReportReason)
	return &c
}

// cut shortens s to at most n bytes without splitting a UTF-8 sequence.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// baseHello is the hello without the parts that only a session carries
// (buffered_tasks and last_upgrade); a probe sends it as it is. release_keys
// lists the release keys the upgrader accepts now.
func (a *agent) baseHello() proto.Hello {
	h := proto.Hello{NodeID: a.id.NodeID, AgentVersion: a.c.Self.Version, Platform: a.c.Profile.Platform,
		OS: runtime.GOOS, Arch: a.c.Arch, Channel: a.channel(), CPUModel: a.sys.CPUModel(), MemTotalMB: a.sys.MemTotalMB(),
		Capabilities: helloCaps(*a.caps.Load(), a.c.Settings.AllowedKinds), Emulator: a.c.Emulator,
		PackageVersion: a.c.PackageVersion, ReleaseKeys: a.upg.ReleaseKeys(),
		ContainerEngine: a.c.ContainerEngine, ContainerRootless: a.c.ContainerRootless}
	if a.c.NetType != nil {
		h.NetType = a.c.NetType()
	}
	return h
}

// versionGated are the kinds whose capabilities (proto.RequiredCapabilities
// with default parameters) only say that this agent has the kind's code:
// nothing else needs them.
var versionGated = []proto.Kind{proto.KindDoH, proto.KindDoT, proto.KindDoQ, proto.KindTLS, proto.KindAPI}

// helloCaps is caps without the capabilities of the versionGated kinds the
// owner's local CMT_ALLOWED_KINDS leaves out (allowed nil: every kind), so
// that the center never picks the node for a kind it would refuse. The
// executor keeps the full list; limits refuses such a task anyway.
func helloCaps(caps []proto.Capability, allowed []proto.Kind) []proto.Capability {
	if allowed == nil {
		return caps
	}
	drop := map[proto.Capability]bool{}
	for _, k := range versionGated {
		if !slices.Contains(allowed, k) {
			for _, c := range proto.RequiredCapabilities(k, 0, nil) {
				drop[c] = true
			}
		}
	}
	out := []proto.Capability{}
	for _, c := range caps {
		if !drop[c] {
			out = append(out, c)
		}
	}
	return out
}

// session runs one session with cand. known lists the gateway IDs of the
// round's bootstrap: on the fallback the challenge must come from one of them
// (session.Config.Fallback).
//
// parkBudget is what is left of the round's park budget (session.Config.ParkBudget).
func (a *agent) session(ctx context.Context, cand gwselect.Candidate, known []string, parkBudget time.Duration) (session.Result, error) {
	tlsCfg, err := gwselect.TLSFor(a.c.TLS, cand)
	if err != nil {
		// A malformed pin: this candidate is never tried, and nothing falls back
		// to an unverified connection.
		a.log.Warn("skipping gateway candidate", "gateway", cand.ID, "err", err)
		return session.Result{}, err
	}
	a.phase("connecting")
	l := newLive(ctx, cand)
	report := a.upg.Report() // as stored: ClearReport compares against it
	hello := a.baseHello()
	l.caps = hello.Capabilities
	hello.BufferedTasks, hello.LastUpgrade = a.buf.TaskIDs(proto.MaxBufferedTaskIDs), helloReport(report)
	hello.RealLineOut = a.lineOut()
	var handshake time.Duration // the session default
	if cand.Err != nil {
		handshake = unreachableHandshakeTimeout
	}
	res, err := session.Run(l.ctx, session.Config{URL: cand.URL, Control: a.gatewayControl, TLS: tlsCfg, Identity: a.id, Hello: hello,
		Handler: &handler{a: a, report: report, live: l}, Health: a.sessionHeartbeat(), UserAgent: a.userAgent(),
		HandshakeTimeout: handshake, Log: a.log, GatewayID: cand.ID, Fallback: cand.Fallback, KnownGateways: known,
		ParkBudget: parkBudget, Awake: a.c.Awake})
	a.stopFollowing(l)
	migrating := sessionMigrated(ctx, l, err)
	l.cancel(nil) // ends the session's follower and its timers
	a.mgr.SetSender(nil)
	if migrating {
		err = errMigrating
	}
	a.setStatus(func(s *Status) {
		s.Connected, s.GatewayID = false, ""
		if err != nil && ctx.Err() == nil && !migrating {
			s.LastError = err.Error()
		}
	})
	a.writeStatus()
	switch {
	case migrating:
		a.log.Info("session ended to move to another gateway", "gateway", cand.ID, "direct", cand.Pin != "")
	case err != nil && ctx.Err() == nil:
		a.log.Info("session ended", "gateway", cand.ID, "direct", cand.Pin != "", "welcomed", res.Welcomed, "err", err)
	}
	return res, err
}

func (a *agent) applyConfig(c proto.NodeConfig) {
	a.lim.SetConfig(c)
	a.mgr.SetConfig(c)
	limits.ApplyMemLimit(a.lim.MemLimitBytes(), a.c.Getenv)
}

// applyUpgrade hands an offer (the bootstrap's, before connecting, or a frame of
// the gateway) to the upgrader and acts on the outcome.
//
// When the guard refuses the download, blockedDownloadMessage's explanation
// goes into status.json's last_error and is kept in a.blockNote. The note
// survives what would otherwise wipe it: welcome resets last_error to the note
// instead of "" (handler.Welcome), and the offer the gateway pushes again after
// welcome is turned down quietly by the upgrader's one-hour block of the
// version. It lasts until an attempt shows that the block is gone: an install
// (restart), or an attempt during which the guard admitted the download's
// address, whatever became of the download after that (a 404, a bad checksum).
// Everything else keeps it: a quiet skip (err == nil, no restart), and an offer
// that fails before it reaches the network (bad signature, wrong channel, bad
// origin: it says nothing about the version that was refused). An offer whose
// signature no accepted key verifies makes the upgrader fetch the release key
// chain from the center's /dl/ first: that request goes through the same guard
// to the same host, so its admission counts as the download's, and its refusal
// is in the error like the download's (the upgrader wraps it) and explained the
// same way. The daily chain fetch (chainLoop) is not an attempt here: it
// changes no note. A later refusal replaces the note, and a session error shows
// in last_error only until the next welcome puts the note back.
//
// fromCenter marks the offer of a fresh bootstrap answer (center HTTPS, not a
// gateway): the upgrader does not hold it to the limit on wrong download URLs
// that gateway offers have (upgrade.Upgrader.ApplyFromCenter).
func (a *agent) applyUpgrade(ctx context.Context, u proto.Upgrade, fromCenter bool) {
	if !u.Rollback {
		// The upgrader installs one offer at a time anyway; taking turns here too
		// makes the admitted count below belong to this attempt alone. A rollback to
		// a kept binary must not wait for a download, so it stays outside.
		a.upgMu.Lock()
		defer a.upgMu.Unlock()
	}
	defer awake.Hold(a.c.Awake, upgradeAwake)() // the download on a phone
	before := a.guard.admitted.Load()
	apply := a.upg.Apply
	if fromCenter {
		apply = a.upg.ApplyFromCenter
	}
	dctx, unwatch := a.round(ctx)
	defer unwatch()
	restart, err := apply(dctx, u)
	if err != nil && cutOff(dctx) {
		a.log.Info("the computer slept during the download of an upgrade, or its line changed; the next session brings the offer again", "version", u.Version)
		return
	}
	admitted := !u.Rollback && a.guard.admitted.Load() != before
	blocked := ""
	switch {
	case err != nil && ctx.Err() == nil:
		a.log.Warn("upgrade not applied", "version", u.Version, "err", err)
		blocked = blockedDownloadMessage(err)
	case err == nil && !restart:
		a.log.Info("upgrade offer not installed", "version", u.Version, "rollback", u.Rollback)
	}
	switch {
	case blocked != "":
		a.setBlockNote(blocked)
	case restart || admitted:
		a.setBlockNote("")
	}
	if restart {
		a.requestRestart()
	}
}

// queueUpgrade hands an upgrade frame to applyUpgrade off the session's read
// goroutine. A download takes minutes; frames that arrive meanwhile wait in one
// slot per kind (offer or rollback), a newer frame replacing the one that
// waits, and one goroutine per kind applies them in turn. So a flood of frames
// costs neither a goroutine nor memory per frame, and a rollback never waits
// for a download.
func (a *agent) queueUpgrade(u proto.Upgrade) {
	k := 0
	if u.Rollback {
		k = 1
	}
	a.upgQMu.Lock()
	a.upgQ[k] = &u
	busy := a.upgQBusy[k]
	a.upgQBusy[k] = true
	a.upgQMu.Unlock()
	if busy {
		return
	}
	if !a.spawn(func() { a.drainUpgrades(k) }) {
		a.upgQMu.Lock()
		a.upgQ[k], a.upgQBusy[k] = nil, false
		a.upgQMu.Unlock()
	}
}

// drainUpgrades applies the frames of kind k until its slot is empty.
func (a *agent) drainUpgrades(k int) {
	for {
		a.upgQMu.Lock()
		u := a.upgQ[k]
		a.upgQ[k] = nil
		if u == nil {
			a.upgQBusy[k] = false
			a.upgQMu.Unlock()
			return
		}
		a.upgQMu.Unlock()
		a.applyUpgrade(a.ctx, *u, false)
	}
}

// admitCounter counts the addresses its Checker lets through. The upgrade
// download goes through it (newAgent), so that applyUpgrade can tell an attempt
// the guard admitted from one that never got to the guard.
type admitCounter struct {
	netguard.Checker
	admitted atomic.Int64
}

func (c *admitCounter) Check(ip netip.Addr) error {
	err := c.Checker.Check(ip)
	if err == nil {
		c.admitted.Add(1)
	}
	return err
}

// setBlockNote replaces the upgrade block note (see applyUpgrade); "" clears it.
// last_error follows: a refusal puts its explanation there, and clearing empties
// it only while it still shows the note that goes (it may meanwhile show a
// session error, which stays).
func (a *agent) setBlockNote(msg string) {
	changed := false
	a.setStatus(func(s *Status) {
		old := a.blockNote
		a.blockNote = msg
		switch {
		case msg != "":
			changed, s.LastError = s.LastError != msg, msg
		case old != "" && s.LastError == old:
			changed, s.LastError = true, ""
		}
	})
	if changed {
		a.writeStatus()
	}
}

// blockedDownloadMessage explains in status.json (last_error) why the upgrade
// download was refused by netguard, "" when err is not such a refusal. The
// refusal itself stays, and so does the explanation, across welcome and
// reconnects, until an upgrade attempt gets past the guard (see applyUpgrade).
// The usual cause on a router is a fake-ip DNS (OpenClash answers from
// 198.18.0.0/15, a reserved range) in front of the center's name.
//
// An upgrade that waits for a restart of the router (Config.NotNow) is explained the same way,
// until one is downloaded.
func blockedDownloadMessage(err error) string {
	var wait *upgrade.NotNowError
	if errors.As(err, &wait) {
		return "the upgrade waits: " + wait.Why.Error()
	}
	var blocked *netguard.BlockedError
	if !errors.As(err, &blocked) {
		return ""
	}
	if blocked.Reason == netguard.ReasonReserved {
		return "upgrade download blocked: resolver returned a reserved address (fake-ip DNS?)"
	}
	return "upgrade download blocked: " + string(blocked.Reason)
}

// requestRestart drains tasks (results still go out while connected), waits a
// moment for their result_acks and then stops Run with ErrRestart. It never
// runs on the goroutine that writes frames or on the session's read goroutine:
// Drain waits for tasks, and the results they produce are sent, and their acks
// read, by those goroutines.
func (a *agent) requestRestart() {
	a.restartOnce.Do(func() {
		a.restarting.Store(true)
		a.spawn(func() {
			dctx, cancel := context.WithTimeout(a.ctx, a.c.DrainTimeout)
			a.mgr.Drain(dctx)
			cancel()
			a.waitResultAcks()
			a.cancel(ErrRestart)
		})
	})
}

// waitResultAcks waits, at most resultAckWait, until the gateway has
// acknowledged every result the agent holds, so that the results of the tasks
// that ended in the drain are not sent once more by the next process. It does
// not wait while no session is connected (nothing could acknowledge them), and
// it stops as soon as the session or the agent ends.
func (a *agent) waitResultAcks() {
	deadline := time.Now().Add(resultAckWait)
	for a.buf.Len() > 0 && a.connected() && time.Now().Before(deadline) {
		if !a.sleep(min(50*time.Millisecond, time.Until(deadline))) {
			return
		}
	}
}

// connected reports whether a welcomed session is live.
func (a *agent) connected() bool {
	a.regMu.Lock()
	defer a.regMu.Unlock()
	return a.cur != nil && a.cur.ctx.Err() == nil
}

// healthWatch rolls back an upgrade that did not reach welcome within the
// health window.
//
// A window in which a gateway turned the node away for now is followed by another one, healthWindows at most: a gateway
// that is full or busy (HTTP 503), or whose center does not answer (error internal), says nothing against the new
// version, and the old one would be turned away as well, only to refuse the new one for a day afterwards. When many
// nodes are upgraded at once the center may be that busy. A version that is itself the reason for the answer costs its
// node those windows, no more.
//
// Only what the version has tried counts against it. A window in which no attempt ended, since the agent waited for
// the disk, says as little as the one before it did: when that was followed by another one, so is this, but no second
// one after it. The time the whole process stood still is no part of a window (healthSteps).
func (a *agent) healthWatch(ctx context.Context) {
	step := max(a.c.Settings.UpgradeHealth/healthSteps, 1)
	// window waits until the process has run for a window; false: there is nothing to watch any more.
	window := func() bool {
		for ran := time.Duration(0); ran < a.c.Settings.UpgradeHealth; {
			took := a.c.HealthStep(ctx, step)
			if ctx.Err() != nil || a.confirmed.Load() {
				return false
			}
			ran += min(took, 2*step)
		}
		return true
	}
	since := awake.MarkNow(a.c.Awake)
	began := time.Now()
	var excused time.Duration // for the line, and not saved yet
	defer func() {
		if excused > 0 { // the next start goes on counting
			_, _ = a.upg.Excuse(excused)
		}
	}()
	// lineExcuses reports whether the window that is over does not count because there
	// was no line to use. In all that is so for Config.LineGrace.
	lineExcuses := func() bool {
		if !egress.On() || !a.lineWasOut() {
			return false
		}
		excused += time.Since(began)
		total, err := a.upg.Excuse(0)
		if excused >= a.c.LineGrace/24 || total+excused >= a.c.LineGrace { // not a write to the disk every two minutes
			if total, err = a.upg.Excuse(excused); err == nil {
				excused = 0
			}
		}
		if err != nil {
			a.log.Debug("cannot save how long the new version was without a line", "err", err)
		}
		if total+excused < a.c.LineGrace {
			return true
		}
		a.log.Warn("the new version was without a line for too long; that may be its own fault", "time", total+excused)
		return false
	}
	before := false // a gateway turned the node away in the window before this one
	for left := healthWindows; ; left-- {
		if !window() {
			return
		}
		if since.CutOff() || lineExcuses() {
			// Its connections were cut off, whatever the version is like: only a whole
			// window without a sleep, and with a line to use, counts.
			since, began = awake.MarkNow(a.c.Awake), time.Now()
			left++
			continue
		}
		tried, turned := a.tried.Swap(false), a.turnedAway.Swap(false)
		if left <= 1 || !turned && (tried || !before) {
			break
		}
		before = turned
		began = time.Now()
		if turned {
			a.log.Warn("the gateways turn this node away for now; the new version gets more time", "windows_left", left-1)
		} else {
			a.log.Warn("no attempt to connect has ended meanwhile; the new version gets more time", "windows_left", left-1)
		}
	}
	if a.c.NotNow != nil && a.c.NotNow() != nil {
		a.log.Warn("the new version did not reach the center in time, but stays: the agent would not be started again now")
		for !a.welcomed.Load() && a.c.NotNow() != nil { // judged when that is over
			if !a.sleep(a.c.SaveRetry) || a.confirmed.Load() {
				return
			}
		}
	}
	for try := 1; ; try++ {
		if a.welcomed.Load() {
			// It works; only that could not be saved (handler.Welcome).
			if err := a.upg.Confirm(); err == nil {
				a.confirmed.Store(true)
				return
			}
		} else {
			restart, err := a.upg.Expire()
			if err == nil {
				if restart {
					a.requestRestart()
				}
				return
			}
			a.log.Error("cannot roll back", "err", err, "try", try)
			if try == rollbackTries {
				// The disk is full. The launcher does not start a version whose start
				// it cannot count: the one before runs until there is room.
				a.requestRestart()
				return
			}
		}
		if !a.sleep(a.c.SaveRetry) || a.confirmed.Load() {
			return
		}
	}
}

// catchUp goes on trying to save what the launcher could not (upgrade.Launch), and
// restarts when that lets it start the new version.
func (a *agent) catchUp() {
	a.log.Warn("the state of the upgrades cannot be saved; is the disk full?")
	for a.sleep(a.c.SaveRetry) {
		restart, err := a.upg.CatchUp()
		if err != nil {
			continue
		}
		a.log.Info("the state of the upgrades is saved again", "restart", restart)
		if restart {
			a.requestRestart()
		}
		return
	}
}

func (a *agent) heartbeat() proto.Heartbeat {
	day, month := a.lim.Traffic()
	return proto.Heartbeat{Load1: a.sys.Load1(), MemUsedMB: a.sys.MemUsedMB(), RunningTasks: a.mgr.Running(),
		BufferedBytes: a.buf.Bytes(), UptimeSec: int64(time.Since(a.started) / time.Second),
		TrafficDayBytes: day, TrafficMonthBytes: month, LimitedBy: a.lim.LimitedBy()}
}

// background refreshes the status file and saves the traffic counters, which on
// routers is rare (flash wear).
func (a *agent) background(ctx context.Context) {
	status := time.NewTicker(a.c.StatusEvery)
	save := time.NewTicker(a.c.Profile.TrafficSaveEvery)
	defer status.Stop()
	defer save.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-status.C:
			a.writeStatus()
		case <-save.C:
			if err := a.lim.Save(); err != nil {
				a.log.Warn("cannot save traffic counters", "err", err)
			}
		}
	}
}

func (a *agent) setStatus(f func(*Status)) {
	a.stMu.Lock()
	defer a.stMu.Unlock()
	f(&a.st)
}

// writeStatus snapshots the state and writes status.json, when it says something
// new or the file is gone. Where the run directory is on flash, the counts that
// every test moves are nothing new until Profile.StatusCountsEvery has passed: a
// phone that runs tests for months would else be written to every few seconds.
// Writes are serialized with the snapshot inside, so an older snapshot never
// overwrites a newer one.
func (a *agent) writeStatus() {
	a.wMu.Lock()
	defer a.wMu.Unlock()
	day, month := a.lim.Traffic()
	a.stMu.Lock()
	s := a.st
	a.stMu.Unlock()
	s.RunningTasks, s.BufferedResults = a.mgr.Running(), a.buf.Len()
	s.TrafficDayBytes, s.TrafficMonthBytes, s.LimitedBy = day, month, a.lim.LimitedBy()
	s.LastUpgrade = helloReport(a.upg.Report())
	if a.c.NameServers != nil {
		s.NameServers = a.c.NameServers.Status()
	}
	now, path := time.Now(), filepath.Join(a.c.Profile.RunDir, StatusFile)
	all, rest := s.texts()
	same := all == a.wrote.all || rest == a.wrote.rest && now.Sub(a.wrote.at) < a.c.Profile.StatusCountsEvery
	if same && fsutil.Exists(path) {
		return
	}
	s.UpdatedUnixMs = now.UnixMilli()
	if err := WriteStatus(path, s); err != nil {
		a.log.Debug("cannot write status", "err", err)
		return
	}
	a.wrote.at, a.wrote.all, a.wrote.rest = now, all, rest
}
