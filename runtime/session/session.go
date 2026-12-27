// Package session runs one WSS session with a gateway: hello, challenge, auth,
// welcome, then heartbeats and frame dispatch (proto/frame.go).
package session

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/awake"
	"go.cloud.me/test-agent/runtime/identity"
	"go.cloud.me/test-agent/runtime/sysinfo"
	"go.cloud.me/test-agent/runtime/tasks"
)

const (
	// DefaultHeartbeat applies when NodeConfig.HeartbeatSec is 0.
	DefaultHeartbeat = 25 * time.Second

	maxHeartbeatSec = 300

	// maxHelloBytes is what a gateway reads of the first frame before the
	// handshake: a hello must stay below it.
	maxHelloBytes = 16 << 10

	// The ping timeout is min(max(heartbeat interval, minPingTimeout),
	// maxPingTimeout): a late pong on a busy host must not drop a healthy session
	// when the interval is short.
	minPingTimeout = 5 * time.Second
	maxPingTimeout = 10 * time.Second

	// Bounds on what a gateway sends that the agent keeps: the message of an
	// error frame (it goes into status.json) and the kind of a task (echoed in
	// every frame of the task; the longest kind has 15 bytes).
	maxRemoteMessage = 512
	maxKindBytes     = 32

	// maxServerYears bounds Challenge.ServerTimeMs from above: center time is
	// believed between sysinfo.MinPlausible and that many years after it. Every
	// task deadline is converted with it.
	maxServerYears = 100
)

// Clock is the server time from the challenge and the local instant it
// arrived. At comes from time.Now() and carries a monotonic reading, so
// "center now" = ServerTimeMs + time.Since(At) does not move when the node's
// wall clock is stepped.
type Clock struct {
	ServerTimeMs int64
	At           time.Time
}

// Handler receives the gateway's frames.
//
// Every method runs on the session's read goroutine, one at a time and in frame
// order, and must not block: while one runs nothing is read from the socket
// (pongs and result_acks included), and a peer that writes synchronously from its
// own read loop (as fakegw does) can then stall both sides until the write
// timeout. Welcome in particular must not do long sends itself, for example
// flushing megabytes of buffered results: it starts a goroutine for that. Sending
// small frames through s is fine.
type Handler interface {
	// Welcome is called once, when the gateway accepted the node. s stays valid
	// until the session ends; after that its Send returns tasks.ErrNotConnected.
	Welcome(s *Session, w proto.Welcome, clk Clock)
	// Task delivers a task. A task whose payload could not be decoded arrives with
	// only the identifiers that could be read (TaskID is always set), so the
	// manager can still refuse it with one result.
	Task(t proto.Task)
	Cancel(c proto.Cancel)
	Config(c proto.NodeConfig)
	Upgrade(u proto.Upgrade)
	// ResultAck means the center is done with the result: it stored it, or it
	// refused it for good. The node may forget it either way.
	ResultAck(a proto.ResultAck)
}

// Config describes one connection attempt.
type Config struct {
	URL string
	// Control checks the address of the gateway before the connection is made (nil:
	// none does). A refusal fails the dial.
	Control egress.ControlFunc
	// TLS is used for the WebSocket dial as it is: the caller passes the config for
	// the candidate (gwselect.TLSFor). The dial never uses HTTP/2. Nil means the
	// defaults (system roots, host name check).
	TLS              *tls.Config
	Identity         identity.Identity
	Hello            proto.Hello
	Handler          Handler
	Health           func() proto.Heartbeat // nil: an all-zero heartbeat
	UserAgent        string
	HandshakeTimeout time.Duration // dial, hello, challenge, auth and welcome together; default 15 s
	WriteTimeout     time.Duration // one frame; default 10 s
	Log              *slog.Logger

	// GatewayID is the gateway URL leads to, as the bootstrap names it
	// (gwselect.Candidate.ID). The challenge nonce names the gateway that issued
	// it (proto.ParseNonce), and the agent signs only a nonce that names this
	// one: otherwise a compromised gateway could pass the node another gateway's
	// challenge and log in there as the node.
	GatewayID string
	// Fallback marks the fallback entry (Bootstrap.FallbackURL), behind which
	// any gateway may answer (Cloudflare terminates TLS there, so no certificate
	// pin can be checked): its nonce must name one of KnownGateways, the
	// gateways of the bootstrap list. With an empty list nothing is signed.
	Fallback      bool
	KnownGateways []string

	// ParkBudget is what is left of the round's park budget (ParkRoundBudget at
	// the start of a round). Above 0 the hello declares
	// proto.FeatureHandshakePark, and a gateway may hold the handshake with park
	// frames, for at most this long in all (and 25 s plus the grace on this
	// connection). 0 declares nothing: a park is then a protocol error, as is any
	// frame the handshake does not expect.
	ParkBudget time.Duration

	// Awake is the phone the agent runs on (package awake), nil elsewhere: it is
	// woken for every heartbeat and held awake while the session is made.
	Awake awake.Keeper
}

// frameAwake is how long a phone stays awake after a frame of the gateway, so
// that what the frame asks for begins (a task holds the phone itself).
const frameAwake = 2 * time.Second

// ParkRoundBudget is the park budget of one round over the gateways: once a
// round's handshakes were held that long in all, the agent no longer declares
// proto.FeatureHandshakePark to the rest of the round.
const ParkRoundBudget = 25 * time.Second

// Park times of the handshake (proto.Park; variables so tests can shorten them).
var (
	parkGrace     = 3 * time.Second  // added to a park's max_ms
	parkConnCap   = 25 * time.Second // parking on one connection, before the grace
	parkHandshake = 15 * time.Second // auth to welcome after a challenge, on a connection that was parked
)

// Result summarizes a finished session. Welcomed is false for every failure
// before welcome: a dial or upgrade error (a draining gateway answers HTTP 503),
// a TLS or pin failure, a timeout, a protocol error or a *RemoteError.
type Result struct {
	Welcomed bool
	// Answered: the gateway was reached, whatever it said: a refusal of the upgrade by
	// any HTTP status or an error frame too.
	Answered  bool
	Connected time.Duration // time between welcome and the end of the session
	// Parked is how long the gateway held the handshake with park frames (v1.5),
	// on success and on failure alike: the round's park budget counts it.
	Parked time.Duration
}

// ErrTryLater is in the error of Run when the gateway answered the connection with HTTP 503: it is full, busy or about to
// stop. It says so before it has read anything of this program but the request for a WebSocket.
var ErrTryLater = errors.New("the gateway asks to come back later")

// RemoteError is an error frame sent by the gateway. Only the gateway produces
// it; every other failure of Run is a different error type.
type RemoteError struct {
	Code    proto.ErrorCode
	Message string
}

func (e *RemoteError) Error() string { return fmt.Sprintf("gateway error %s: %s", e.Code, e.Message) }

// Session is the live connection; its Send implements tasks.Sender.
type Session struct {
	conn         *websocket.Conn
	writeTimeout time.Duration
	ctx          context.Context // done once the session is closed
	cancel       context.CancelFunc

	mu  sync.Mutex // serializes writes and numbers the frames
	seq uint64

	ivMu     sync.Mutex
	interval time.Duration
	ivChange chan struct{} // capacity 1: the heartbeat interval changed
}

func heartbeatInterval(sec int) time.Duration {
	switch {
	case sec <= 0:
		return DefaultHeartbeat
	case sec > maxHeartbeatSec:
		sec = maxHeartbeatSec
	}
	return time.Duration(sec) * time.Second
}

func pingTimeout(interval time.Duration) time.Duration {
	return min(max(interval, minPingTimeout), maxPingTimeout)
}

// Send encodes and writes one frame with the next Seq (hello is 1, auth 2, then
// 3, 4, ...). Once the session has ended it returns tasks.ErrNotConnected, and so
// does a write that fails (the session is then closed).
func (s *Session) Send(t proto.FrameType, payload any) error {
	return s.send(context.Background(), t, payload)
}

// send is Send bounded additionally by ctx (the handshake deadline).
func (s *Session) send(ctx context.Context, t proto.FrameType, payload any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return tasks.ErrNotConnected
	}
	b, err := proto.Encode(t, s.seq+1, payload)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(s.ctx, s.writeTimeout)
	defer cancel()
	if ctx.Done() != nil {
		stop := context.AfterFunc(ctx, cancel)
		defer stop()
	}
	if err := s.conn.Write(wctx, websocket.MessageText, b); err != nil {
		s.close()
		return fmt.Errorf("%w: %v", tasks.ErrNotConnected, err)
	}
	s.seq++
	return nil
}

// close ends the session. It does not take s.mu: closing the connection is what
// frees a Send that is blocked in a write.
func (s *Session) close() {
	s.cancel()
	_ = s.conn.CloseNow()
}

// setInterval changes the heartbeat interval and wakes the heartbeat goroutine,
// so a config frame takes effect at once.
func (s *Session) setInterval(sec int) {
	s.ivMu.Lock()
	s.interval = heartbeatInterval(sec)
	s.ivMu.Unlock()
	select {
	case s.ivChange <- struct{}{}:
	default:
	}
}

func (s *Session) getInterval() time.Duration {
	s.ivMu.Lock()
	defer s.ivMu.Unlock()
	return s.interval
}

func (s *Session) read(ctx context.Context) (proto.Frame, error) {
	_, b, err := s.conn.Read(ctx)
	if err != nil {
		return proto.Frame{}, err
	}
	return proto.Decode(b)
}

// remoteError turns an error frame into a *RemoteError. Code and message are
// cut: they end up in status.json and in the log.
func remoteError(f proto.Frame) error {
	e, _ := proto.Payload[proto.ErrorFrame](f)
	return &RemoteError{Code: proto.ErrorCode(cut(string(e.Code), proto.MaxIDBytes)), Message: cut(e.Message, maxRemoteMessage)}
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

// checkIssuer checks that the challenge nonce names a gateway the agent may
// sign for (see Config.GatewayID and Config.Fallback).
func (c Config) checkIssuer(nonce string) error {
	_, gw, ok := proto.ParseNonce(nonce)
	switch {
	case !ok:
		return errors.New("session: invalid challenge: the nonce is not in the protocol's format; not signing")
	case c.Fallback && !slices.Contains(c.KnownGateways, gw):
		return fmt.Errorf("session: challenge of gateway %q, which the gateway list does not name; not signing", gw)
	case !c.Fallback && gw != c.GatewayID:
		return fmt.Errorf("session: challenge of gateway %q, not of %q, the gateway dialed; not signing", gw, c.GatewayID)
	}
	return nil
}

// plausibleServerTime reports whether ms can be the center's clock: not before
// the project existed (sysinfo.MinPlausible) and not centuries ahead. A wrong
// value would shift every task deadline by as much.
func plausibleServerTime(ms int64) bool {
	t := time.UnixMilli(ms)
	return !t.Before(sysinfo.MinPlausible) && !t.After(sysinfo.MinPlausible.AddDate(maxServerYears, 0, 0))
}

// fitHello makes the hello frame smaller than maxHelloBytes, in this order: it
// drops buffered_tasks from the end (the newest first; the results are still
// resent after welcome) until the frame fits, then last_upgrade, then fails.
// The caller's hello is not modified.
func fitHello(h proto.Hello, log *slog.Logger) (proto.Hello, error) {
	fits := func(h proto.Hello) (bool, error) {
		b, err := proto.Encode(proto.TypeHello, 1, h)
		switch {
		case errors.Is(err, proto.ErrFrameTooLarge):
			return false, nil
		case err != nil:
			return false, err
		}
		return len(b) < maxHelloBytes, nil
	}
	ids := h.BufferedTasks
	ok, err := fits(h)
	if err != nil || ok {
		return h, err
	}
	h.BufferedTasks = nil
	if ok, err = fits(h); err != nil {
		return h, err
	}
	if ok {
		// The largest prefix of ids that fits: lo fits, hi does not (the size only
		// grows with the number of IDs).
		lo, hi := 0, len(ids)
		for hi-lo > 1 {
			mid := (lo + hi) / 2
			h.BufferedTasks = ids[:mid]
			if ok, err = fits(h); err != nil {
				return h, err
			} else if ok {
				lo = mid
			} else {
				hi = mid
			}
		}
		h.BufferedTasks = nil
		if lo > 0 {
			h.BufferedTasks = ids[:lo]
		}
		log.Info("hello would be too large, listing fewer buffered_tasks", "listed", lo, "buffered", len(ids))
		return h, nil
	}
	if h.LastUpgrade != nil {
		log.Warn("hello without buffered_tasks is still too large, dropping last_upgrade",
			"buffered_tasks", len(ids), "limit", maxHelloBytes)
		h.LastUpgrade = nil
		if ok, err = fits(h); err != nil || ok {
			return h, err
		}
	}
	return h, fmt.Errorf("session: hello does not fit in %d bytes", maxHelloBytes)
}

// Run connects, authenticates and serves the session until it ends or ctx is
// cancelled. It never reconnects; the caller does that. Handler.Welcome is the
// only call into the handler before the read loop; Run does not return before
// its heartbeat goroutine has exited, so Config.Health is not called afterwards.
func Run(ctx context.Context, c Config) (Result, error) {
	if c.HandshakeTimeout <= 0 {
		c.HandshakeTimeout = 15 * time.Second
	}
	if c.WriteTimeout <= 0 {
		c.WriteTimeout = 10 * time.Second
	}
	if c.Log == nil {
		c.Log = slog.New(slog.DiscardHandler)
	}

	if len(c.Identity.Key) != ed25519.PrivateKeySize {
		// Signing would panic after the connection is open.
		return Result{}, errors.New("session: identity has no valid private key")
	}
	hello := c.Hello
	hello.ProtocolVersion = proto.Version
	if hello.Channel == "" {
		hello.Channel = proto.ChannelStable
	}
	if hello.Capabilities == nil {
		hello.Capabilities = []proto.Capability{}
	}
	if len(hello.BufferedTasks) > proto.MaxBufferedTaskIDs {
		hello.BufferedTasks = hello.BufferedTasks[:proto.MaxBufferedTaskIDs]
	}
	if c.ParkBudget > 0 && !slices.Contains(hello.Features, proto.FeatureHandshakePark) {
		hello.Features = append(slices.Clone(hello.Features), proto.FeatureHandshakePark)
	}
	hello, err := fitHello(hello, c.Log)
	if err != nil {
		return Result{}, err
	}

	// The handshake has one deadline, which only a park moves (handshake.park);
	// every read and write of the handshake gets a context with it. A read
	// that returned leaves the connection usable, so the next read may wait
	// longer.
	h := &handshake{c: c, deadline: time.Now().Add(c.HandshakeTimeout)}
	// A phone stays awake until the welcome, however long gateways park it.
	release := awake.Hold(c.Awake, c.HandshakeTimeout+parkConnCap+parkGrace+parkHandshake)
	defer release()
	hctx, hcancel := context.WithDeadline(ctx, h.deadline)
	defer hcancel()
	// The WebSocket upgrade needs HTTP/1.1. A TLSClientConfig that is not nil and an
	// empty TLSNextProto keep net/http from enabling HTTP/2 (a nil config would let
	// it), and for an upgrade request net/http offers no other protocol than
	// http/1.1 anyway. The caller's config is used as it is.
	tlsCfg := c.TLS
	if tlsCfg == nil {
		tlsCfg = &tls.Config{}
	}
	tr := &http.Transport{TLSClientConfig: tlsCfg, DialContext: egress.DialContext(c.Control),
		TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}}
	defer tr.CloseIdleConnections() // a refused upgrade (HTTP 503) leaves a keep-alive connection behind
	header := http.Header{}
	if c.UserAgent != "" {
		header.Set("User-Agent", c.UserAgent)
	}
	// A redirect is never followed: it could move the connection to plain http,
	// past the certificate pin, or to an address on the node's own network. It
	// fails the dial like any other refused upgrade.
	client := &http.Client{Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	conn, resp, err := websocket.Dial(hctx, c.URL, &websocket.DialOptions{
		HTTPClient:      client,
		HTTPHeader:      header,
		CompressionMode: websocket.CompressionDisabled,
	})
	h.answered = err == nil || resp != nil
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusServiceUnavailable {
			err = fmt.Errorf("%w: %w", ErrTryLater, err)
		}
		return h.fail(fmt.Errorf("session: dial %s: %w", c.URL, err))
	}
	conn.SetReadLimit(proto.MaxFrameBytes)
	sctx, scancel := context.WithCancel(context.Background())
	s := &Session{conn: conn, writeTimeout: c.WriteTimeout, ctx: sctx, cancel: scancel,
		ivChange: make(chan struct{}, 1), interval: DefaultHeartbeat}
	defer s.close()

	if err := s.send(hctx, proto.TypeHello, hello); err != nil {
		return h.fail(err)
	}
	hcancel()
	w, clk, err := h.run(ctx, s)
	if err != nil {
		return h.fail(err)
	}
	if len(w.SessionID) > proto.MaxIDBytes || len(w.GatewayID) > proto.MaxIDBytes {
		// Both are kept for the whole session (status.json, logs).
		return h.fail(errors.New("session: invalid welcome: session_id or gateway_id too long"))
	}
	welcomedAt := time.Now()
	res := Result{Welcomed: true, Answered: true, Parked: h.parkedAt(welcomedAt)}
	s.setInterval(w.Config.HeartbeatSec)
	c.Handler.Welcome(s, w, clk)
	release()

	rctx, rcancel := context.WithCancel(ctx)
	defer rcancel()
	hbErr := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.heartbeats(rctx, c.Health, hbErr, c.Awake)
	}()
	err = s.dispatch(rctx, ctx, c, hbErr)
	res.Connected = time.Since(welcomedAt)
	rcancel()
	s.close()
	wg.Wait()
	return res, err
}

// dispatch reads frames after welcome and hands them to the handler until the
// session ends. parent is Run's context: when it is done the session was
// cancelled from outside.
func (s *Session) dispatch(rctx, parent context.Context, c Config, hbErr <-chan error) error {
	for {
		f, err := s.read(rctx)
		if err != nil {
			// The heartbeat goroutine reports its reason before it closes the
			// session, so a failed ping or write shows up here first.
			select {
			case e := <-hbErr:
				err = e
			default:
			}
			if parent.Err() != nil {
				return parent.Err()
			}
			return fmt.Errorf("session: read: %w", err)
		}
		awake.Touch(c.Awake, frameAwake)
		switch f.Type {
		case proto.TypeTask:
			if t, ok := decodeTask(f, c.Log); ok {
				c.Handler.Task(t)
			}
		case proto.TypeCancel:
			if x, err := proto.Payload[proto.Cancel](f); err == nil {
				c.Handler.Cancel(x)
			}
		case proto.TypeConfig:
			if x, err := proto.Payload[proto.NodeConfig](f); err == nil {
				s.setInterval(x.HeartbeatSec)
				c.Handler.Config(x)
			}
		case proto.TypeUpgrade:
			if x, err := proto.Payload[proto.Upgrade](f); err == nil {
				c.Handler.Upgrade(x)
			}
		case proto.TypeResultAck:
			if x, err := proto.Payload[proto.ResultAck](f); err == nil && x.TaskID != "" {
				c.Handler.ResultAck(x)
			}
		case proto.TypeError:
			return remoteError(f)
		default:
			c.Log.Debug("ignoring unknown frame type", "type", f.Type)
		}
	}
}

// decodeTask returns the task, or a task carrying only its identifiers when the
// payload is malformed, so the manager can still refuse it with one result. ok is
// false when there is no task_id to answer with: such a frame is dropped.
//
// The identifiers are bounded here, because the agent keeps them: the task_id
// in a window of 4096 recent IDs, the others in every frame of the task. A
// task_id that is not proto.ValidID cannot be answered and the frame is
// dropped. A test_id that is not ValidID, a ref longer than proto.MaxRefBytes or
// a kind longer than maxKindBytes is removed, and so are the params: the task
// arrives with its identifiers only and the manager refuses it.
func decodeTask(f proto.Frame, log *slog.Logger) (t proto.Task, ok bool) {
	t, err := proto.Payload[proto.Task](f)
	if err != nil {
		var id struct {
			TaskID string     `json:"task_id"`
			TestID string     `json:"test_id"`
			Kind   proto.Kind `json:"kind"`
			Ref    string     `json:"ref"`
		}
		_ = json.Unmarshal(f.Data, &id) // keeps the fields that did decode
		t = proto.Task{TaskID: id.TaskID, TestID: id.TestID, Kind: id.Kind, Ref: id.Ref}
	}
	if !proto.ValidID(t.TaskID) {
		log.Warn("task frame without a usable task_id dropped", "task_id_bytes", len(t.TaskID), "err", err)
		return proto.Task{}, false
	}
	if err != nil {
		log.Warn("malformed task payload", "task", t.TaskID, "err", err)
	}
	bad := false
	if t.TestID != "" && !proto.ValidID(t.TestID) {
		t.TestID, bad = "", true
	}
	if len(t.Ref) > proto.MaxRefBytes {
		t.Ref, bad = "", true
	}
	if len(t.Kind) > maxKindBytes {
		t.Kind, bad = "", true
	}
	if bad {
		log.Warn("task with oversized or invalid identifiers, refusing it", "task", t.TaskID)
		t.Params = nil
	}
	return t, true
}

// heartbeats sends an hb frame and a WebSocket ping once per interval; a failed
// write or a ping that gets no pong within pingTimeout ends the session (dead
// connection). The next heartbeat is due one interval after the last one, also
// when a config frame changes the interval meanwhile. A sleeping phone (k) is
// woken for it and stays awake until the pong is there.
func (s *Session) heartbeats(ctx context.Context, health func() proto.Heartbeat, errc chan<- error, k awake.Keeper) {
	last := time.Now()
	t := time.NewTimer(s.getInterval())
	defer t.Stop()
	wake := awake.NewAlarm(k)
	defer wake.Stop()
	wake.Reset(s.getInterval())
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.ivChange:
			next := max(time.Until(last.Add(s.getInterval())), 0)
			t.Reset(next)
			wake.Reset(next)
			continue
		case <-t.C:
		case <-wake.C():
		}
		release := awake.Hold(k, pingTimeout(s.getInterval())+s.writeTimeout)
		var hb proto.Heartbeat
		if health != nil {
			hb = health()
		}
		if err := s.Send(proto.TypeHeartbeat, hb); err != nil {
			release()
			if ctx.Err() == nil {
				errc <- err
				s.close()
			}
			return
		}
		last = time.Now()
		iv := s.getInterval()
		pctx, cancel := context.WithTimeout(ctx, pingTimeout(iv))
		err := s.conn.Ping(pctx)
		cancel()
		release()
		if err != nil && ctx.Err() == nil {
			errc <- fmt.Errorf("session: ping: %w", err)
			s.close()
			return
		}
		next := max(time.Until(last.Add(s.getInterval())), 0)
		t.Reset(next)
		wake.Reset(next)
	}
}

// handshake is the state of one handshake after the hello: the deadline, and
// what parking there was.
type handshake struct {
	answered bool // Result.Answered
	c        Config
	deadline time.Time

	phase   time.Time     // start of the current park phase; zero when not parked
	before  time.Duration // parking of the phases that ended
	lastMax int64         // max_ms of the last park; 0 before the first
	parked  bool          // the connection received a park
	inPhase bool          // the last frame was a park (a phase is open)
}

// parkedAt is the time the handshake was held up to now.
func (h *handshake) parkedAt(now time.Time) time.Duration {
	if h.inPhase {
		return h.before + now.Sub(h.phase)
	}
	return h.before
}

func (h *handshake) fail(err error) (Result, error) {
	return Result{Parked: h.parkedAt(time.Now()), Answered: h.answered}, err
}

// park applies a park frame received at now (proto.Park): it checks max_ms and
// moves the deadline to now + max_ms + the grace, at most to the cap of this
// connection (parkConnCap plus the grace) and of the round (Config.ParkBudget),
// both counted in parking time. The first park of a phase sets the deadline; a
// later one (a keep-alive) can only bring it closer.
func (h *handshake) park(now time.Time, p proto.Park) error {
	switch {
	case p.MaxMs < proto.MinParkMs:
		return fmt.Errorf("session: park with max_ms %d, below %d", p.MaxMs, proto.MinParkMs)
	case h.lastMax > 0 && p.MaxMs > h.lastMax:
		return fmt.Errorf("session: park with max_ms %d, more than the %d before", p.MaxMs, h.lastMax)
	}
	first := !h.inPhase
	if first {
		h.phase, h.inPhase = now, true
	}
	h.parked, h.lastMax = true, p.MaxMs
	d := now.Add(time.Duration(p.MaxMs)*time.Millisecond + parkGrace)
	if limit := h.phase.Add(min(parkConnCap+parkGrace, h.c.ParkBudget) - h.before); d.After(limit) {
		d = limit
	}
	if first || d.Before(h.deadline) {
		h.deadline = d
	}
	return nil
}

// unpark ends a park phase at now (a challenge came).
func (h *handshake) unpark(now time.Time) {
	if h.inPhase {
		h.before += now.Sub(h.phase)
		h.inPhase = false
	}
}

func (h *handshake) read(ctx context.Context, s *Session) (proto.Frame, error) {
	rctx, cancel := context.WithDeadline(ctx, h.deadline)
	defer cancel()
	return s.read(rctx)
}

// run reads the gateway's side of the handshake after the hello and answers it:
// challenge, then welcome. A gateway may hold the handshake with park frames
// when the hello declared the feature (Config.ParkBudget): before the
// challenge, or after the auth, which a second challenge then follows (answered
// with an auth of seq 3). See proto.Park for the rules; every frame out of
// place is a protocol error.
func (h *handshake) run(ctx context.Context, s *Session) (proto.Welcome, Clock, error) {
	var clk Clock
	challenges := 0 // challenges received
	parkedSinceAuth := false
	for {
		want := "challenge"
		if challenges > 0 {
			want = "welcome"
		}
		f, err := h.read(ctx, s)
		if err != nil {
			return proto.Welcome{}, clk, fmt.Errorf("session: waiting for %s: %w", want, err)
		}
		now := time.Now()
		switch f.Type {
		case proto.TypeError:
			return proto.Welcome{}, clk, remoteError(f)
		case proto.TypePark:
			if h.c.ParkBudget <= 0 {
				return proto.Welcome{}, clk, fmt.Errorf("session: got %q, want %s (handshake_park not declared)", f.Type, want)
			}
			if challenges >= 2 {
				return proto.Welcome{}, clk, errors.New("session: park after the second challenge")
			}
			p, err := proto.Payload[proto.Park](f)
			if err != nil {
				return proto.Welcome{}, clk, fmt.Errorf("session: invalid park: %w", err)
			}
			if err := h.park(now, p); err != nil {
				return proto.Welcome{}, clk, err
			}
			if challenges > 0 {
				parkedSinceAuth = true
			}
		case proto.TypeChallenge:
			switch {
			case challenges >= 2:
				return proto.Welcome{}, clk, errors.New("session: a second challenge twice")
			case challenges == 1 && !parkedSinceAuth:
				return proto.Welcome{}, clk, errors.New("session: a challenge after the auth without a park before it")
			}
			ch, err := proto.Payload[proto.Challenge](f)
			// Nothing is signed for a nonce that is not a single-line token, and the
			// server time must be plausible.
			if err != nil || !proto.ValidNonce(ch.Nonce) || !plausibleServerTime(ch.ServerTimeMs) {
				return proto.Welcome{}, clk, errors.New("session: invalid challenge")
			}
			if err := h.c.checkIssuer(ch.Nonce); err != nil {
				return proto.Welcome{}, clk, err
			}
			h.unpark(now)
			challenges++
			parkedSinceAuth = false
			// The second challenge's time is the center's clock now (proto.Park).
			clk = Clock{ServerTimeMs: ch.ServerTimeMs, At: now}
			if h.parked {
				h.deadline = now.Add(parkHandshake)
			}
			id := h.c.Identity
			sctx, cancel := context.WithDeadline(ctx, h.deadline)
			err = s.send(sctx, proto.TypeAuth, proto.Auth{NodeID: id.NodeID, Nonce: ch.Nonce,
				Signature: proto.SignAuth(id.Key, id.NodeID, ch.Nonce)})
			cancel()
			if err != nil {
				return proto.Welcome{}, clk, err
			}
		case proto.TypeWelcome:
			if challenges == 0 || parkedSinceAuth {
				return proto.Welcome{}, clk, fmt.Errorf("session: got %q, want %s", f.Type, want)
			}
			w, err := proto.Payload[proto.Welcome](f)
			if err != nil {
				return proto.Welcome{}, clk, fmt.Errorf("session: invalid welcome: %w", err)
			}
			return w, clk, nil
		default:
			return proto.Welcome{}, clk, fmt.Errorf("session: got %q, want %s", f.Type, want)
		}
	}
}
