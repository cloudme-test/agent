// Package fakegw is an in-process fake of the center's agent endpoints
// (register, bootstrap, /dl/) and of regional gateways. It speaks package
// proto, validates every frame and HTTP body the agent sends against the
// protocol JSON Schemas (contract tests), checks Seq numbering and the per-task
// frame order, and records every violation instead of hiding it. Tests use
// Start; tools use New. The agent binary must not import it.
package fakegw

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/proto/schemacheck"
)

// Options configures a fake center.
type Options struct {
	Addr       string            // center listen address; default "127.0.0.1:0"
	PublicHost string            // host written into URLs; default "127.0.0.1"
	Hosts      []string          // extra names or IPs for the TLS certificate
	Tokens     map[string]string // install token → node ID assigned by register
	Config     proto.NodeConfig  // sent in welcome
	Gateways   []string          // IDs of regional gateways, each on its own port
	DLDir      string            // optional directory served under /dl/
	ClockSkew  time.Duration     // center clock = local clock + ClockSkew
	// ListFallback makes the bootstrap list the center's own endpoint as the
	// gateway ListedFallbackID, at its own path (/center/v1/ws, probes at
	// /center/v1/rtt-probe), and the fallback's nonces name that gateway. Without
	// it and without regional gateways the list is empty, and an agent signs
	// nothing on the fallback. A probe on the fallback's own path (/v1/rtt-probe)
	// is a violation either way.
	ListFallback bool
	// NoResultAck starts with result_ack switched off (as if JetStream were
	// unavailable); SetResultAck changes it later.
	NoResultAck bool
	// NoDirect leaves out the IP-direct listeners: regional gateways then have
	// only their domain-path listener and bootstrap carries no addrs or cert_pin,
	// like a center from before IP-direct existed.
	NoDirect bool
	// ProbeFrameWait is how long a probe waits at most, after the agent's auth,
	// for a frame the agent must not send before the fake closes it (0: it
	// closes at once); the frame, or the agent's own close, ends the wait. A
	// test of that violation sets it: a close that comes first can drop the
	// frame unseen. It is a bound, not a pace: such a test sends the frame and
	// sets it long, as a fixed 200 ms missed a frame the test sent later than
	// that on a busy host. It delays the end of every probe after which the agent
	// sends nothing, so tests of probe timing leave it 0.
	ProbeFrameWait time.Duration
}

// ErrClosed is returned by Session.Next after the session ended.
var ErrClosed = errors.New("fakegw: session closed")

const (
	// maxQueuedSessions bounds the sessions waiting for NextSession.
	maxQueuedSessions = 64
	// resultDeadlineGrace is how long after a task's deadline the center still
	// accepts its result.
	resultDeadlineGrace = 10 * time.Minute
	// helloSizeLimit is what a gateway reads of the first frame before the
	// handshake; a hello must stay below it.
	helloSizeLimit = 16 << 10
)

type taskTrack struct {
	task    proto.Task
	ack     *proto.Ack
	results int
	last    *proto.Result
}

// Center is the fake center plus its gateways.
type Center struct {
	traces  atomic.Int32
	traceIP atomic.Pointer[func(n int) string]

	URL     string
	CAPEM   []byte
	RootCAs *x509.CertPool
	Client  *http.Client

	opts     Options
	tlsCfg   *tls.Config
	srv      *http.Server
	sessions chan *Session
	fallback *Gateway
	gateways []*Gateway
	ctx      context.Context // ends every handler when the center closes
	cancel   context.CancelFunc

	mu          sync.Mutex
	cfg         proto.NodeConfig
	fallbackGW  string // SetFallbackGateway: the gateway the fallback's nonces name; "" = nonceGateway's default
	nodes       map[string]ed25519.PublicKey
	tokens      map[string]string
	used        map[string]bool
	files       map[string][]byte
	downloads   map[string]int
	held        chan struct{} // while set, downloads wait for it (HoldDownloads)
	upgrade     *proto.Upgrade
	minVersion  string
	push        *proto.Upgrade
	ackOn       bool
	ackDelay    time.Duration
	acks        map[string]int
	rejectProto bool
	bootDown    bool
	active      map[string]bool // nil = every gateway is listed
	rejectVer   map[string]bool
	tasks       map[string]*taskTrack
	violations  []string
	queries     []url.Values
	registers   []proto.RegisterRequest
	live        map[*Session]bool
}

// New starts a fake center.
func New(o Options) (*Center, error) {
	if o.Addr == "" {
		o.Addr = "127.0.0.1:0"
	}
	if o.PublicHost == "" {
		o.PublicHost = "127.0.0.1"
	}
	caPEM, cert, pool, err := newTLS(append([]string{o.PublicHost}, o.Hosts...))
	if err != nil {
		return nil, err
	}
	c := &Center{
		CAPEM: caPEM, RootCAs: pool, opts: o, cfg: o.Config,
		sessions: make(chan *Session, maxQueuedSessions),
		nodes:    map[string]ed25519.PublicKey{}, tokens: map[string]string{}, used: map[string]bool{},
		files: map[string][]byte{}, downloads: map[string]int{}, rejectVer: map[string]bool{},
		tasks: map[string]*taskTrack{}, live: map[*Session]bool{},
		ackOn: !o.NoResultAck, acks: map[string]int{},
	}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	for k, v := range o.Tokens {
		c.tokens[k] = v
	}
	c.tlsCfg = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	c.Client = &http.Client{Timeout: 30 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}

	ln, err := net.Listen("tcp", o.Addr)
	if err != nil {
		c.cancel()
		return nil, err
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	base := net.JoinHostPort(o.PublicHost, port)
	c.URL = "https://" + base
	c.fallback = &Gateway{ID: "fallback", URL: "wss://" + base + "/v1/ws", c: c, shared: true}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+proto.RegisterPath, c.register)
	mux.HandleFunc("GET "+proto.BootstrapPath, c.bootstrap)
	mux.HandleFunc("GET /dl/", c.download)
	mux.HandleFunc("GET /cdn-cgi/trace", c.trace)
	mux.Handle("GET /v1/ws", c.fallback)
	mux.HandleFunc("GET "+proto.RTTProbePath, c.fallbackProbe)
	if o.ListFallback {
		mux.Handle("GET /"+ListedFallbackID+"/v1/ws", c.fallback)
		mux.HandleFunc("GET /"+ListedFallbackID+proto.RTTProbePath, func(w http.ResponseWriter, r *http.Request) {
			c.fallback.serveProbe(w, r, false)
		})
	}
	c.srv = &http.Server{Handler: mux, TLSConfig: c.tlsCfg, ReadHeaderTimeout: 10 * time.Second,
		ErrorLog: log.New(io.Discard, "", 0)}
	go func() { _ = c.srv.ServeTLS(ln, "", "") }()

	host, _, _ := net.SplitHostPort(o.Addr)
	// The IP-direct address is an IP literal: PublicHost when that is one, else
	// 127.0.0.1. The listener binds like the domain-path listener.
	directIP := "127.0.0.1"
	if ip, err := netip.ParseAddr(o.PublicHost); err == nil && ip.Zone() == "" {
		directIP = ip.String()
	}
	for _, id := range o.Gateways {
		g := &Gateway{ID: id, c: c, addr: net.JoinHostPort(host, "0")}
		if err := g.start(); err != nil {
			c.Close()
			return nil, err
		}
		if !o.NoDirect {
			if err := g.initDirect(net.JoinHostPort(host, "0"), directIP); err != nil {
				_ = g.srv.Close() // g is not in c.gateways yet, Close would not reach it
				c.Close()
				return nil, err
			}
		}
		c.gateways = append(c.gateways, g)
	}
	return c, nil
}

// Start is New for tests: it closes the center when the test ends and reports
// every recorded violation as a test error.
func Start(t testing.TB, o Options) *Center {
	t.Helper()
	c, err := New(o)
	if err != nil {
		t.Fatalf("fakegw: %v", err)
	}
	t.Cleanup(func() {
		c.Close()
		for _, v := range c.Violations() {
			t.Errorf("fakegw violation: %s", v)
		}
	})
	return c
}

// Close stops every server and drops every session, also those still in the
// handshake.
func (c *Center) Close() {
	c.cancel()
	_ = c.srv.Close()
	for _, g := range c.gateways {
		g.mu.Lock()
		if g.srv != nil {
			_ = g.srv.Close()
		}
		if g.dsrv != nil {
			_ = g.dsrv.Close()
		}
		g.mu.Unlock()
	}
	c.closeSessions("")
}

func (c *Center) now() time.Time { return time.Now().Add(c.opts.ClockSkew) }

func (c *Center) violate(format string, args ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.violateLocked(format, args...)
}

func (c *Center) violateLocked(format string, args ...any) {
	c.violations = append(c.violations, fmt.Sprintf(format, args...))
}

// Violations returns every protocol violation seen so far.
func (c *Center) Violations() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.violations...)
}

// AddNode registers a node key directly (no install token needed).
func (c *Center) AddNode(nodeID string, pub ed25519.PublicKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nodes[nodeID] = pub
}

// Registered reports whether nodeID has a registered key.
func (c *Center) Registered(nodeID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.nodes[nodeID] != nil
}

// Registrations returns every accepted register request.
func (c *Center) Registrations() []proto.RegisterRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]proto.RegisterRequest(nil), c.registers...)
}

// BootstrapQueries returns the query of every bootstrap request.
func (c *Center) BootstrapQueries() []url.Values {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]url.Values(nil), c.queries...)
}

// SetConfig changes the NodeConfig sent in later welcomes.
func (c *Center) SetConfig(cfg proto.NodeConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = cfg
}

// SetBootstrapDown makes the bootstrap endpoint answer 503 (true) or work again
// (false), as if www.cloud.me were unreachable for the agent's bootstrap
// request. Register, downloads and every gateway are not affected. The request
// is still recorded in BootstrapQueries.
func (c *Center) SetBootstrapDown(down bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bootDown = down
}

// SetActiveGateways makes bootstrap list only the regional gateways in ids, in
// their usual order, as the center lists only the active entries of its
// gateway registry; IDs that are not gateways of the center are ignored, and an
// empty ids lists none. nil lists every gateway again (the default). Only
// bootstrap changes: the gateways left out keep listening and keep their
// sessions, and welcomes carry the same config (change gateways_rev with
// SetConfig and a config frame).
func (c *Center) SetActiveGateways(ids []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ids == nil {
		c.active = nil
		return
	}
	c.active = make(map[string]bool, len(ids))
	for _, id := range ids {
		c.active[id] = true
	}
}

// SetBootstrapUpgrade makes bootstrap carry u and minAgentVersion (nil/"" to clear).
func (c *Center) SetBootstrapUpgrade(u *proto.Upgrade, minAgentVersion string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.upgrade, c.minVersion = u, minAgentVersion
}

// SetPushUpgrade makes every gateway send u right after each welcome, as the
// real gateway does when the center has a newer release for the node. nil stops
// it.
func (c *Center) SetPushUpgrade(u *proto.Upgrade) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.push = u
}

// SetResultAck switches result_ack on (the default) or off. With it on, the
// gateway answers every result frame with result_ack{task_id}, as the real
// gateway does once JetStream stored the result. Off simulates JetStream being
// unavailable: valid results get no ack, but results the gateway refuses for
// good are still acked: a result for a task the center never sent, one whose
// test_id, kind or ref differ from the task, one with an unknown status or code
// or with data that fails the kind's schema, and one that arrives more than ten
// minutes after the task's deadline (by the center clock, ClockSkew included).
// Each of these is still recorded as a violation (the late one is not: the
// agent cannot always avoid it).
func (c *Center) SetResultAck(on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ackOn = on
}

// SetResultAckDelay makes the gateway send each result_ack d after the result
// arrived (as a slow JetStream would), from its own goroutine; 0 (the default)
// answers at once. An ack whose session ended meanwhile is not sent and not
// counted by ResultAcks.
func (c *Center) SetResultAckDelay(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ackDelay = d
}

// ResultAcks returns how many result_ack frames were sent for taskID.
func (c *Center) ResultAcks(taskID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.acks[taskID]
}

// RejectProtocol makes gateways answer every hello with error protocol_version.
func (c *Center) RejectProtocol(on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rejectProto = on
}

// RejectVersion makes gateways drop the connection right after a hello whose
// agent_version is v (simulates a version that cannot reach the center).
func (c *Center) RejectVersion(v string, on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rejectVer[v] = on
}

// PutFile serves data at /dl/<name>.
func (c *Center) PutFile(name string, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.files[name] = data
}

// HoldDownloads lets every request below /dl/ wait for its answer until release
// is called.
func (c *Center) HoldDownloads() (release func()) {
	held := make(chan struct{})
	c.mu.Lock()
	defer c.mu.Unlock()
	c.held = held
	return sync.OnceFunc(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.held = nil
		close(held)
	})
}

// Downloads returns how often /dl/<name> was requested.
func (c *Center) Downloads(name string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.downloads[name]
}

// trace is the page of the center's web address that says where a request came from.
func (c *Center) trace(w http.ResponseWriter, r *http.Request) {
	n := int(c.traces.Add(1))
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if f := c.traceIP.Load(); f != nil {
		ip = (*f)(n)
	}
	_, _ = fmt.Fprintf(w, "fl=1\nh=%s\nip=%s\nts=1\n", r.Host, ip)
}

// Traces is how often the page /cdn-cgi/trace was asked for. SetTrace has it name the
// address f gives for the n-th request instead of the real one.
func (c *Center) Traces() int                   { return int(c.traces.Load()) }
func (c *Center) SetTrace(f func(n int) string) { c.traceIP.Store(&f) }

// Gateway returns the gateway with id ("fallback" is the center's own /v1/ws).
func (c *Center) Gateway(id string) *Gateway {
	if id == c.fallback.ID {
		return c.fallback
	}
	for _, g := range c.gateways {
		if g.ID == id {
			return g
		}
	}
	return nil
}

// NextSession returns the next session that reached welcome. At most 64
// sessions wait for it; when tests never take them, the oldest untaken session
// is dropped from the queue (it stays connected, and that is no violation).
func (c *Center) NextSession(ctx context.Context) (*Session, error) {
	select {
	case s := <-c.sessions:
		return s, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// enqueue queues s for NextSession, dropping the oldest queued session while
// the queue is full.
func (c *Center) enqueue(s *Session) {
	for {
		select {
		case c.sessions <- s:
			return
		default:
		}
		select {
		case <-c.sessions:
		default:
		}
	}
}

// ResultCount returns how many result frames arrived for taskID (all sessions).
func (c *Center) ResultCount(taskID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if tr := c.tasks[taskID]; tr != nil {
		return tr.results
	}
	return 0
}

// LastResult returns the last result received for taskID.
func (c *Center) LastResult(taskID string) (proto.Result, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if tr := c.tasks[taskID]; tr != nil && tr.last != nil {
		return *tr.last, true
	}
	return proto.Result{}, false
}

func (c *Center) closeSessions(gatewayID string) {
	c.closeMatching(func(s *Session) bool { return gatewayID == "" || s.Gateway == gatewayID })
}

// closeMatching drops every live session for which match is true.
func (c *Center) closeMatching(match func(*Session) bool) {
	c.mu.Lock()
	var victims []*Session
	for s := range c.live {
		if match(s) {
			victims = append(victims, s)
		}
	}
	c.mu.Unlock()
	for _, s := range victims {
		s.Close()
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"code": code, "message_key": "errors." + code, "message": msg})
}

func (c *Center) register(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err := schemacheck.ValidateFile("register-request.json", body); err != nil {
		c.violate("register body: %v", err)
	}
	var req proto.RegisterRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "invalid JSON")
		return
	}
	if !req.Arch.Valid() {
		c.violate("register: arch %q is not a canonical proto.Arch", req.Arch)
	}
	pub, err := base64.StdEncoding.DecodeString(req.PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		writeErr(w, http.StatusBadRequest, "invalid_request", "invalid public key")
		return
	}
	c.mu.Lock()
	nodeID, ok := c.tokens[req.Token]
	used := c.used[req.Token]
	if ok && !used {
		c.used[req.Token] = true
		c.nodes[nodeID] = ed25519.PublicKey(pub)
		c.registers = append(c.registers, req)
	}
	c.mu.Unlock()
	switch {
	case !ok:
		writeErr(w, http.StatusUnauthorized, "unauthorized", "invalid install token")
	case used:
		writeErr(w, http.StatusConflict, "conflict", "install token already used")
	default:
		writeJSON(w, http.StatusOK, proto.RegisterResponse{NodeID: nodeID})
	}
}

func (c *Center) bootstrap(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	c.queries = append(c.queries, r.URL.Query())
	if c.bootDown {
		c.mu.Unlock()
		writeErr(w, http.StatusServiceUnavailable, "unavailable", "bootstrap is down")
		return
	}
	b := proto.Bootstrap{FallbackURL: c.fallback.URL, MinAgentVersion: c.minVersion, Upgrade: c.upgrade}
	if c.opts.ListFallback {
		b.Gateways = append(b.Gateways, proto.GatewayInfo{ID: ListedFallbackID,
			URL: strings.TrimSuffix(c.fallback.URL, "/v1/ws") + "/" + ListedFallbackID + "/v1/ws", Region: ListedFallbackID})
	}
	for _, g := range c.gateways {
		if c.active != nil && !c.active[g.ID] {
			continue
		}
		// Region is the gateway ID: the region codes hk/eu/us/sg/la. Gateway.URL,
		// DirectAddr and CertPin never change after New, so reading them needs no
		// lock. A gateway that is down stays in the list, like in the real registry:
		// the agents have to cope with it.
		gi := proto.GatewayInfo{ID: g.ID, URL: g.URL, Region: g.ID}
		if g.DirectAddr != "" {
			gi.Addrs, gi.CertPin = []string{g.DirectAddr}, g.CertPin
		}
		b.Gateways = append(b.Gateways, gi)
	}
	c.mu.Unlock()
	body, _ := json.Marshal(b.Normalized())
	if err := schemacheck.ValidateFile("bootstrap.json", body); err != nil {
		c.violate("fakegw sent an invalid bootstrap: %v", err)
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func (c *Center) download(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/dl/")
	c.mu.Lock()
	data, ok := c.files[name]
	c.downloads[name]++
	held := c.held
	c.mu.Unlock()
	if held != nil {
		select {
		case <-held:
		case <-r.Context().Done():
			return
		}
	}
	switch {
	case ok:
		_, _ = w.Write(data)
	case c.opts.DLDir != "":
		http.StripPrefix("/dl/", http.FileServer(http.Dir(c.opts.DLDir))).ServeHTTP(w, r)
	default:
		http.NotFound(w, r)
	}
}

// Gateway is one fake regional gateway (or the center's fallback endpoint).
//
// A regional gateway has two paths to it, like the real one: the domain path
// (stands for wss://gw-<id>.cloud.me/v1/ws through OpenResty, a listener with
// the center's CA-signed certificate, URL) and the IP-direct path (its own
// listener with a self-signed certificate that only a pin check accepts,
// DirectAddr). SetDown takes both down, SetDomainDown and SetDirectDown one
// each; SetDraining refuses new sessions on both while the live ones go on. The
// fallback is the center's own endpoint: it has only the domain path.
type Gateway struct {
	ID  string
	URL string // fixed by New (and by the first start); never rewritten
	// DirectAddr is the IP-direct endpoint "IP:port" and CertPin the standard
	// base64 SHA-256 of its certificate's public key (SubjectPublicKeyInfo), as
	// bootstrap carries them. Both stay empty for the fallback and with
	// Options.NoDirect. They are fixed by New and never rewritten.
	DirectAddr string
	CertPin    string

	c          *Center
	shared     bool // the fallback shares the center's listener
	mu         sync.Mutex
	addr       string
	srv        *listener
	domainDown bool
	dtls       *tls.Config // IP-direct listener: own certificate, TLS 1.3 only
	daddr      string
	dsrv       *listener
	directDown bool
	draining   bool
	handshakes int
	probeDown  bool
	probeDelay time.Duration // DelayNextProbe: how late the next probe is answered
	probes     []ProbeRecord
	refuse     proto.ErrorCode // SetRefuse: answer every hello with this error
	park       ParkScript      // SetPark: how the handshake parks (v1.5)
	features   [][]string      // hello.features of every handshake, in order
}

// ParkStep is one frame of a ParkScript: Type is proto.TypePark (Payload a
// proto.Park), proto.TypeChallenge (Payload ignored: a fresh challenge whose
// nonce the next auth must sign) or proto.TypeError (Payload a
// proto.ErrorFrame, after which the connection ends); Wait is how long the
// fake waits after sending it.
type ParkStep struct {
	Type    proto.FrameType
	Payload any
	Wait    time.Duration
}

// ParkScript scripts the parking of a gateway's handshakes, whatever the hello
// declared, so tests can also play a gateway that breaks the rules. Before runs
// after the hello, before the challenge; After after a valid auth, before the
// welcome: a gateway that parks after the auth sends a second challenge there
// (a ParkStep of TypeChallenge), and the next auth (seq 3) must sign it. The
// zero ParkScript is a gateway that never parks, as every gateway before v1.5.
type ParkScript struct {
	Before, After []ParkStep
}

// ListedFallbackID is the gateway ID under which Options.ListFallback lists
// the center's own endpoint. It is not "fallback": that is the agent's name for
// the fallback entry, which no gateway may have.
const ListedFallbackID = "center"

// SetFallbackGateway makes the fallback endpoint name id in its challenge
// nonces ("" restores the default: ListedFallbackID with Options.ListFallback,
// else the first active regional gateway, else "fallback"). In production the
// fallback, behind Cloudflare, is served by one of the listed gateways, whose
// nonces name it.
func (c *Center) SetFallbackGateway(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fallbackGW = id
}

// nonceGateway returns the gateway ID g's challenge nonces name.
func (c *Center) nonceGateway(g *Gateway) string {
	if g != c.fallback {
		return g.ID
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fallbackGW != "" {
		return c.fallbackGW
	}
	if c.opts.ListFallback {
		return ListedFallbackID
	}
	for _, r := range c.gateways {
		if c.active == nil || c.active[r.ID] {
			return r.ID
		}
	}
	return c.fallback.ID
}

// nonce returns a fresh challenge nonce of g in the protocol's format
// (proto.ParseNonce).
func (c *Center) nonce(g *Gateway) string {
	random, _ := proto.NewNonce()
	return proto.FormatNonce(c.now(), c.nonceGateway(g), random)
}

// SetPark makes every later handshake of g follow p (v1.5).
func (g *Gateway) SetPark(p ParkScript) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.park = p
}

// Features returns hello.features of every handshake g saw, in order.
func (g *Gateway) Features() [][]string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([][]string(nil), g.features...)
}

// SetRefuse makes the gateway answer every hello with an error frame carrying
// code (for example node_disabled) and close, before any challenge, as one
// misbehaving or compromised gateway could; "" restores normal service. The
// other gateways are not affected.
func (g *Gateway) SetRefuse(code proto.ErrorCode) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.refuse = code
}

// restartWait bounds how long a restart (SetDown(false) and the like) waits for
// its port while another socket holds it. Longer than Linux's TIME_WAIT (60 s):
// while a gateway is down, the kernel may hand its port to an outgoing
// connection of some other test as that connection's local port, and once that
// connection closes, its TIME_WAIT keeps the port from a listener for 60 s.
const restartWait = 70 * time.Second

// listener is one listening path of a gateway: the server and the socket it
// serves.
type listener struct {
	srv *http.Server
	ln  net.Listener
}

// Close stops the server and closes the socket itself, so the port is free when
// it returns. http.Server.Close only closes the listeners its Serve has taken
// on, and Serve runs in a goroutine of its own: closed right after a restart,
// before that goroutine ran (likely under load), the old socket kept the port
// until it did, and the next restart failed with "address already in use".
func (l *listener) Close() error {
	err := l.srv.Close()
	if cerr := l.ln.Close(); cerr != nil && !errors.Is(cerr, net.ErrClosed) {
		err = errors.Join(err, cerr)
	}
	return err
}

// serveTLS serves h on addr with cfg until the returned listener is closed.
// Re-listening on an address that was used before (restart) waits for the port
// while it is in use, up to restartWait. It returns the listener and the bound
// address.
func serveTLS(addr string, restart bool, h http.Handler, cfg *tls.Config) (*listener, string, error) {
	var ln net.Listener
	var err error
	pause := 10 * time.Millisecond
	for start := time.Now(); ; {
		ln, err = net.Listen("tcp", addr)
		if err == nil || !restart || !errors.Is(err, syscall.EADDRINUSE) || time.Since(start) > restartWait {
			break
		}
		time.Sleep(pause)
		pause = min(2*pause, 500*time.Millisecond)
	}
	if err != nil {
		return nil, "", err
	}
	srv := &http.Server{Handler: h, TLSConfig: cfg, ReadHeaderTimeout: 10 * time.Second,
		ErrorLog: log.New(io.Discard, "", 0)}
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	return &listener{srv: srv, ln: ln}, ln.Addr().String(), nil
}

// start listens on g.addr and serves the domain path of the gateway. The first
// call picks the port and fixes URL; later calls (SetDown(false)) listen on the
// same address again and leave URL alone, so concurrent readers of URL never
// race with a restart.
func (g *Gateway) start() error {
	restart := g.URL != ""
	mux := http.NewServeMux()
	mux.Handle("GET /v1/ws", g)
	mux.HandleFunc("GET "+proto.RTTProbePath, func(w http.ResponseWriter, r *http.Request) { g.serveProbe(w, r, false) })
	srv, bound, err := serveTLS(g.addr, restart, mux, g.c.tlsCfg)
	if err != nil {
		return err
	}
	if !restart {
		g.addr = bound
		_, port, _ := net.SplitHostPort(g.addr)
		g.URL = "wss://" + net.JoinHostPort(g.c.opts.PublicHost, port) + "/v1/ws"
	}
	g.srv = srv
	return nil
}

// initDirect creates the IP-direct path: a fresh self-signed certificate for
// advertiseIP and a listener on listenAddr. It runs once, in New, before the
// gateway is shared, and fixes DirectAddr and CertPin.
func (g *Gateway) initDirect(listenAddr, advertiseIP string) error {
	cert, pin, err := newSelfSigned(advertiseIP)
	if err != nil {
		return err
	}
	g.dtls = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
	g.daddr = listenAddr
	if err := g.startDirect(false); err != nil {
		return err
	}
	_, port, _ := net.SplitHostPort(g.daddr)
	g.DirectAddr = net.JoinHostPort(advertiseIP, port)
	g.CertPin = pin
	return nil
}

// startDirect listens on the IP-direct address and serves the same WebSocket
// handler as the domain path. The first call (restart false) picks the port;
// later calls listen on the same address again.
func (g *Gateway) startDirect(restart bool) error {
	mux := http.NewServeMux()
	mux.Handle("GET /v1/ws", directPath{g})
	mux.HandleFunc("GET "+proto.RTTProbePath, func(w http.ResponseWriter, r *http.Request) { g.serveProbe(w, r, true) })
	srv, bound, err := serveTLS(g.daddr, restart, mux, g.dtls)
	if err != nil {
		return err
	}
	if !restart {
		g.daddr = bound
	}
	g.dsrv = srv
	return nil
}

// directPath serves the IP-direct listener of a gateway.
type directPath struct{ g *Gateway }

func (d directPath) ServeHTTP(w http.ResponseWriter, r *http.Request) { d.g.serve(w, r, true) }

// ServeHTTP accepts one agent WebSocket session over the domain path.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) { g.serve(w, r, false) }

// pathDownLocked reports whether the domain (direct false) or the IP-direct
// path is down. g.mu must be held.
func (g *Gateway) pathDownLocked(direct bool) bool {
	if direct {
		return g.directDown
	}
	return g.domainDown
}

func (g *Gateway) serve(w http.ResponseWriter, r *http.Request, direct bool) {
	g.mu.Lock()
	g.handshakes++
	down, draining := g.pathDownLocked(direct), g.draining
	g.mu.Unlock()
	if down {
		http.Error(w, "gateway down", http.StatusServiceUnavailable)
		return
	}
	if draining {
		http.Error(w, "gateway draining", http.StatusServiceUnavailable)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	g.c.handle(g, conn, direct)
}

// SetDraining puts the gateway into draining (true) or back into service
// (false), as the center's registry state draining does: new sessions are
// refused with HTTP 503 on the domain and the IP-direct path (a handshake
// already past the HTTP upgrade is dropped before welcome), while the live
// sessions go on and the listeners stay up.
func (g *Gateway) SetDraining(draining bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.draining = draining
}

// Handshakes returns how many WebSocket requests reached the gateway on either
// path, refused ones (down fallback, draining) included. A request to a path
// whose listener is down never reaches it and is not counted, and neither is a
// probe (GET proto.RTTProbePath, see Probes): it is not a session handshake.
func (g *Gateway) Handshakes() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.handshakes
}

// SetDown makes the gateway unreachable (true) or reachable again on the same
// ports (false): it takes down or restores both the domain path and the
// IP-direct path (when it has one). A regional gateway stops listening, so TCP
// connects fail; the fallback shares the center's port and answers 503 instead.
// Going down also drops every session of the gateway, those in the handshake
// included.
func (g *Gateway) SetDown(down bool) error {
	var direct *bool
	if g.DirectAddr != "" {
		direct = &down
	}
	return g.setPaths(&down, direct)
}

// SetDomainDown takes down (true) or restores only the domain path, as if DNS or
// SNI based interference blocked the gateway's name: the IP-direct path keeps
// working, including its live sessions. Otherwise it behaves like SetDown.
func (g *Gateway) SetDomainDown(down bool) error {
	return g.setPaths(&down, nil)
}

// SetDirectDown takes down (true) or restores only the IP-direct path. It is an
// error on a gateway without one (the fallback, or Options.NoDirect).
func (g *Gateway) SetDirectDown(down bool) error {
	if g.DirectAddr == "" {
		return fmt.Errorf("fakegw: gateway %q has no IP-direct path", g.ID)
	}
	return g.setPaths(nil, &down)
}

// setPaths applies the new state of the paths that are not nil. The state flip
// and the listener change happen under g.mu, which the handshake also holds when
// it checks the flag and registers its session: a session is either seen by the
// closeMatching below or never reaches welcome.
func (g *Gateway) setPaths(domain, direct *bool) error {
	g.mu.Lock()
	var errs []error
	dropDomain, dropDirect := false, false
	if domain != nil && g.domainDown != *domain {
		g.domainDown = *domain
		dropDomain = *domain
		if !g.shared {
			if *domain {
				errs = append(errs, g.srv.Close())
			} else {
				errs = append(errs, g.start())
			}
		}
	}
	if direct != nil && g.directDown != *direct {
		g.directDown = *direct
		dropDirect = *direct
		if *direct {
			errs = append(errs, g.dsrv.Close())
		} else {
			errs = append(errs, g.startDirect(true))
		}
	}
	g.mu.Unlock()
	if dropDomain || dropDirect {
		g.c.closeMatching(func(s *Session) bool {
			return s.Gateway == g.ID && (s.Direct && dropDirect || !s.Direct && dropDomain)
		})
	}
	return errors.Join(errs...)
}
