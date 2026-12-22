package fakegw

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/coder/websocket"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/proto/schemacheck"
)

// Session is one authenticated agent session.
type Session struct {
	Gateway string
	// Direct is true when the session came in over the gateway's IP-direct
	// listener, false for the domain path and the fallback.
	Direct bool
	Hello  proto.Hello

	c       *Center
	conn    *websocket.Conn
	ctx     context.Context
	wmu     sync.Mutex
	write   func(proto.FrameType, any) error
	frames  chan proto.Frame
	done    chan struct{}
	all     []proto.Frame  // guarded by c.mu
	results map[string]int // guarded by c.mu
}

// Send sends a gateway frame (Seq 0). The fake validates its own frames too.
func (s *Session) Send(t proto.FrameType, payload any) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	return s.write(t, payload)
}

// SendTask sends a task and remembers it for the order and echo checks.
func (s *Session) SendTask(t proto.Task) error {
	s.c.mu.Lock()
	s.c.tasks[t.TaskID] = &taskTrack{task: t}
	s.c.mu.Unlock()
	return s.Send(proto.TypeTask, t)
}

// SendRaw sends bytes as one text message without validation.
func (s *Session) SendRaw(b []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	return s.conn.Write(ctx, websocket.MessageText, b)
}

// SendError sends an error frame (for example duplicate_session) and then
// closes the session with a close handshake, so the agent reads the error frame
// before the connection goes away (an abrupt close could reset it first).
func (s *Session) SendError(code proto.ErrorCode, msg string) error {
	err := s.Send(proto.TypeError, proto.ErrorFrame{Code: code, Message: msg})
	_ = s.conn.Close(websocket.StatusPolicyViolation, string(code))
	return err
}

// Next returns the next frame the agent sent after welcome.
func (s *Session) Next(ctx context.Context) (proto.Frame, error) {
	select {
	case f := <-s.frames:
		return f, nil
	case <-ctx.Done():
		return proto.Frame{}, ctx.Err()
	case <-s.done:
		select {
		case f := <-s.frames:
			return f, nil
		default:
			return proto.Frame{}, ErrClosed
		}
	}
}

// WaitFor skips frames until one of type t (and, if taskID is set, for that task).
func (s *Session) WaitFor(ctx context.Context, t proto.FrameType, taskID string) (proto.Frame, error) {
	for {
		f, err := s.Next(ctx)
		if err != nil {
			return f, err
		}
		if f.Type == t && (taskID == "" || frameTaskID(f) == taskID) {
			return f, nil
		}
	}
}

// Frames returns every frame the agent sent after welcome, in order.
func (s *Session) Frames() []proto.Frame {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	return append([]proto.Frame(nil), s.all...)
}

// Close drops the connection abruptly.
func (s *Session) Close() { _ = s.conn.CloseNow() }

// Done is closed when the session ends.
func (s *Session) Done() <-chan struct{} { return s.done }

func frameTaskID(f proto.Frame) string {
	var v struct {
		TaskID string `json:"task_id"`
	}
	_ = json.Unmarshal(f.Data, &v)
	return v.TaskID
}

func clip(b []byte) string {
	if len(b) > 300 {
		return string(b[:300]) + "..."
	}
	return string(b)
}

func validStatus(s proto.Status) bool {
	switch s {
	case proto.StatusOK, proto.StatusFailed, proto.StatusTimeout, proto.StatusCancelled, proto.StatusRejected:
		return true
	}
	return false
}

func validTaskCode(code proto.ErrorCode) bool {
	for _, c := range proto.TaskErrorCodes() {
		if code == c {
			return true
		}
	}
	return false
}

// checkHello records the hello rules that the JSON Schema cannot express.
func (c *Center) checkHello(g *Gateway, h proto.Hello, size int) {
	if size >= helloSizeLimit {
		c.violate("%s: hello is %d bytes, it must stay below 16 KiB (%d bytes)", g.ID, size, helloSizeLimit)
	}
	if n := len(h.BufferedTasks); n > proto.MaxBufferedTaskIDs {
		c.violate("%s: hello lists %d buffered_tasks, at most %d are allowed", g.ID, n, proto.MaxBufferedTaskIDs)
	}
	if !h.Arch.Valid() {
		c.violate("%s: hello arch %q is not a canonical proto.Arch", g.ID, h.Arch)
	}
}

// frameIO returns the read and write functions of one WebSocket: read returns
// the next agent frame (and its bytes), validating it against the schemas and
// checking its Seq; write sends a gateway frame (Seq 0) after validating it too.
// Violations are recorded under label.
func (c *Center) frameIO(ctx context.Context, conn *websocket.Conn, label string) (
	read func() (proto.Frame, []byte, error), write func(proto.FrameType, any) error) {
	var seq uint64
	read = func() (proto.Frame, []byte, error) {
		_, b, err := conn.Read(ctx)
		if err != nil {
			return proto.Frame{}, nil, err
		}
		seq++
		f, verr := schemacheck.ValidateAgentFrame(b)
		if verr != nil {
			c.violate("%s: agent frame #%d: %v: %s", label, seq, verr, clip(b))
		}
		if f.Type != "" && f.Seq != seq {
			c.violate("%s: agent seq %d, want %d (%s)", label, f.Seq, seq, f.Type)
			seq = f.Seq // resync: one skipped number is one violation, not one per later frame
		}
		return f, b, nil
	}
	write = func(t proto.FrameType, payload any) error {
		b, err := proto.Encode(t, 0, payload)
		if err != nil {
			return err
		}
		if _, err := schemacheck.ValidateGatewayFrame(b); err != nil {
			c.violate("fakegw itself sent an invalid %s frame: %v", t, err)
		}
		wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageText, b)
	}
	return read, write
}

func (c *Center) handle(g *Gateway, conn *websocket.Conn, direct bool) {
	defer conn.CloseNow()
	conn.SetReadLimit(proto.MaxFrameBytes)
	ctx, cancel := context.WithCancel(c.ctx)
	defer cancel()
	read, write := c.frameIO(ctx, conn, g.ID)

	f, raw, err := read()
	if err != nil {
		return
	}
	if f.Type != proto.TypeHello {
		c.violate("%s: first frame %q, want hello", g.ID, f.Type)
		return
	}
	hello, err := proto.Payload[proto.Hello](f)
	if err != nil {
		return
	}
	c.checkHello(g, hello, len(raw))
	g.mu.Lock()
	refuse, park := g.refuse, g.park
	g.features = append(g.features, append([]string{}, hello.Features...))
	g.mu.Unlock()
	if refuse != "" {
		_ = write(proto.TypeError, proto.ErrorFrame{Code: refuse, Message: "refused by this gateway"})
		return
	}
	c.mu.Lock()
	rejectVer, rejectProto := c.rejectVer[hello.AgentVersion], c.rejectProto
	pub, cfg := c.nodes[hello.NodeID], c.cfg
	c.mu.Unlock()
	if rejectVer {
		return
	}
	if rejectProto || hello.ProtocolVersion != proto.Version {
		_ = write(proto.TypeError, proto.ErrorFrame{Code: proto.CodeProtocolVersion, Message: "unsupported protocol"})
		return
	}
	// steps plays a part of a ParkScript; it returns the nonce of the last
	// challenge it sent ("" for none) and false when the connection ends.
	steps := func(list []ParkStep) (string, bool) {
		sent := ""
		for _, st := range list {
			payload := st.Payload
			if st.Type == proto.TypeChallenge {
				sent = c.nonce(g)
				payload = proto.Challenge{Nonce: sent, ServerTimeMs: c.now().UnixMilli()}
			}
			if write(st.Type, payload) != nil || st.Type == proto.TypeError {
				return sent, false
			}
			select {
			case <-ctx.Done():
				return sent, false
			case <-time.After(st.Wait):
			}
		}
		return sent, true
	}
	if _, ok := steps(park.Before); !ok {
		return
	}
	nonce := c.nonce(g)
	if write(proto.TypeChallenge, proto.Challenge{Nonce: nonce, ServerTimeMs: c.now().UnixMilli()}) != nil {
		return
	}
	// verify reads an auth and checks it signs nonce.
	verify := func(which string) bool {
		f, _, err := read()
		if err != nil {
			return false
		}
		if f.Type != proto.TypeAuth {
			c.violate("%s: frame %q, want %s", g.ID, f.Type, which)
			return false
		}
		auth, err := proto.Payload[proto.Auth](f)
		if err != nil || pub == nil || auth.NodeID != hello.NodeID || auth.Nonce != nonce || !proto.VerifyAuth(pub, auth) {
			_ = write(proto.TypeError, proto.ErrorFrame{Code: proto.CodeAuthFailed})
			return false
		}
		return true
	}
	if !verify("auth") {
		return
	}
	if len(park.After) > 0 {
		second, ok := steps(park.After)
		if !ok {
			return
		}
		if second != "" {
			nonce = second // only the second challenge's nonce counts now
			if !verify("the auth of the second challenge") {
				return
			}
		}
	}
	s := &Session{Gateway: g.ID, Direct: direct, Hello: hello, c: c, conn: conn, ctx: ctx, write: write,
		frames: make(chan proto.Frame, 4096), done: make(chan struct{}), results: map[string]int{}}
	// The down check and the registration in c.live happen under one hold of
	// g.mu: SetDown(true) (or the switch of this session's own path) either sees
	// this session in c.live and closes it, or this handshake sees the path down
	// and stops before welcome. A handshake that began before SetDraining(true)
	// stops here too: once draining, no new session reaches welcome.
	g.mu.Lock()
	if g.pathDownLocked(direct) || g.draining {
		g.mu.Unlock()
		return
	}
	c.mu.Lock()
	c.live[s] = true
	push := c.push
	c.mu.Unlock()
	g.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.live, s)
		c.mu.Unlock()
		close(s.done)
	}()
	welcome := proto.Welcome{SessionID: fmt.Sprintf("s%016x", rand.Uint64()), GatewayID: g.ID, Config: cfg.Normalized()}
	if write(proto.TypeWelcome, welcome) != nil {
		return
	}
	if push != nil && write(proto.TypeUpgrade, *push) != nil {
		return
	}
	c.enqueue(s)
	for {
		f, _, err := read()
		if err != nil {
			return
		}
		refused := c.track(s, f)
		if f.Type == proto.TypeResult {
			c.ackResult(s, f, refused)
		}
		select {
		case s.frames <- f:
		default:
			c.violate("fakegw: frame queue of session full")
		}
	}
}

// ackResult answers a result frame with result_ack when acks are on, or when
// the result is refused for good.
func (c *Center) ackResult(s *Session, f proto.Frame, refused bool) {
	id := frameTaskID(f)
	c.mu.Lock()
	on, delay := c.ackOn, c.ackDelay
	c.mu.Unlock()
	if id == "" || !(on || refused) {
		return
	}
	send := func() {
		if s.Send(proto.TypeResultAck, proto.ResultAck{TaskID: id}) == nil {
			c.mu.Lock()
			c.acks[id]++
			c.mu.Unlock()
		}
	}
	if delay > 0 {
		time.AfterFunc(delay, send)
		return
	}
	send()
}

// checkEcho records a mismatch between a frame's echoed fields and its task and
// reports whether they match.
func (c *Center) checkEcho(what string, t proto.Task, testID string, kind proto.Kind, ref string) bool {
	if testID != t.TestID || kind != t.Kind || ref != t.Ref {
		c.violateLocked("%s for task %s: echo (test_id %q, kind %q, ref %q) does not match the task (%q, %q, %q)",
			what, t.TaskID, testID, kind, ref, t.TestID, t.Kind, t.Ref)
		return false
	}
	return true
}

// track checks the per-task frame order and the echoed fields; schema errors
// were already recorded by read. Frames of different tasks and heartbeats may
// interleave freely, also between a refusal ack and its rejected result (the
// runtime sends them with two separate writes); for the refused task itself the
// only frame allowed after the refusal ack is one result with status rejected
// and the same code, which the ack, progress and result checks below enforce.
// For a result frame track reports whether the
// gateway refuses the result for good: unknown task, echo mismatch, unknown
// status or code, data that fails the kind schema, or a result more than
// resultDeadlineGrace after the task's deadline. Such a result is acked even
// while result_ack is off.
func (c *Center) track(s *Session, f proto.Frame) (refused bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s.all = append(s.all, f)
	switch f.Type {
	case proto.TypeAck:
		a, err := proto.Payload[proto.Ack](f)
		if err != nil {
			return false
		}
		if !a.Accepted {
			switch {
			case a.Code == "":
				c.violateLocked("refusal of task %s without code", a.TaskID)
			case !validTaskCode(a.Code):
				c.violateLocked("refusal of task %s has unknown code %q", a.TaskID, a.Code)
			}
		}
		tr := c.tasks[a.TaskID]
		switch {
		case tr == nil:
			c.violateLocked("ack for unknown task %s", a.TaskID)
		case tr.ack != nil:
			c.violateLocked("second ack for task %s", a.TaskID)
		default:
			tr.ack = &a
			c.checkEcho("ack", tr.task, a.TestID, a.Kind, a.Ref)
		}
	case proto.TypeProgress:
		p, err := proto.Payload[proto.Progress](f)
		if err != nil {
			return false
		}
		tr := c.tasks[p.TaskID]
		if tr == nil || tr.ack == nil || !tr.ack.Accepted {
			c.violateLocked("progress for task %s before an accepting ack", p.TaskID)
			return false
		}
		if tr.results > 0 {
			c.violateLocked("progress for task %s after its result", p.TaskID)
		}
		c.checkEcho("progress", tr.task, p.TestID, p.Kind, p.Ref)
		if err := schemacheck.ValidateProgressData(tr.task.Kind, p.Data); err != nil {
			c.violateLocked("progress data of task %s: %v", p.TaskID, err)
		}
	case proto.TypeResult:
		r, err := proto.Payload[proto.Result](f)
		if err != nil {
			return false
		}
		tr := c.tasks[r.TaskID]
		if tr == nil {
			c.violateLocked("result for unknown task %s", r.TaskID)
			return true
		}
		if !c.checkEcho("result", tr.task, r.TestID, r.Kind, r.Ref) {
			refused = true
		}
		switch {
		case tr.ack == nil:
			c.violateLocked("result for task %s before ack", r.TaskID)
		case !tr.ack.Accepted && (r.Status != proto.StatusRejected || r.Code != tr.ack.Code):
			c.violateLocked("task %s refused with %q but result is %s/%q", r.TaskID, tr.ack.Code, r.Status, r.Code)
		case tr.ack.Accepted && r.Status == proto.StatusRejected:
			c.violateLocked("accepted task %s ended as rejected (only Check may refuse)", r.TaskID)
		}
		if !validStatus(r.Status) {
			c.violateLocked("result of task %s has unknown status %q", r.TaskID, r.Status)
			refused = true
		}
		if r.Code != "" && !validTaskCode(r.Code) {
			c.violateLocked("result of task %s has unknown code %q", r.TaskID, r.Code)
			refused = true
		}
		// An empty Data must be absent from the frame (real nil); anything present
		// is checked against the kind's schema whatever the status; only an ok
		// result must carry data.
		switch data := bytes.TrimSpace(r.Data); {
		case len(data) == 0:
			if r.Status == proto.StatusOK {
				c.violateLocked("ok result of task %s without data", r.TaskID)
			}
		case bytes.Equal(data, []byte("null")):
			c.violateLocked("result data of task %s is null: an empty data must be absent", r.TaskID)
			refused = true
		default:
			if err := schemacheck.ValidateResultData(tr.task.Kind, r.Data); err != nil {
				c.violateLocked("result data of task %s: %v", r.TaskID, err)
				refused = true
			}
		}
		if dl := tr.task.DeadlineUnixMs; dl > 0 && c.now().UnixMilli() > dl+resultDeadlineGrace.Milliseconds() {
			refused = true
		}
		s.results[r.TaskID]++
		if s.results[r.TaskID] > 1 {
			c.violateLocked("two results for task %s in one session", r.TaskID)
		}
		tr.results++
		rr := r
		tr.last = &rr
	}
	return refused
}
