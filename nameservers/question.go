package nameservers

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

// maxLate is how many sockets of the whole program may wait for an answer that
// comes after another one has won. They only serve the record.
const maxLate = 32

// maxAnswer is the size of a datagram that is read. Go's resolver says it takes 1232.
const maxAnswer = 4096

// conn is what Go's resolver gets for a UDP connection to a server: one question,
// asked of as many servers as it takes. Go writes the question once and reads until it
// has an answer it likes.
type conn struct {
	k   *Keeper
	l   *Look
	ctx context.Context
	own bool // a lookup of the program itself (Options.Heard)

	plan  []*server
	live  int // the first ones, which are not left out
	began time.Time
	q     *question
	msg   []byte // as Go wrote it
	asked dns.Question
	id    uint16 // Go's
	round int    // the next of pace.rounds
	play  int    // how many of plan are being asked
	socks []*socket
	got   chan arrival

	held    *arrival // "no such name" of a later server
	heldTil time.Time
	failed  error // of the last server that could not even be asked

	mu       sync.Mutex
	deadline time.Time
	closed   chan struct{}
	once     sync.Once
}

var _ net.PacketConn = (*conn)(nil) // so Go sends datagrams, without a length before them

type arrival struct {
	s   *socket
	a   *asking
	msg []byte
	m   *dns.Msg
	err error
}

func newQuestion(ctx context.Context, k *Keeper, _, address string, l *Look, own bool) *conn {
	c := &conn{k: k, l: l, ctx: ctx, own: own, got: make(chan arrival, 32), closed: make(chan struct{})}
	c.plan, c.live = k.plan(address)
	return c
}

func (c *conn) Write(b []byte) (int, error) {
	m := new(dns.Msg)
	if err := m.Unpack(b); err != nil || len(m.Question) != 1 {
		return 0, errors.New("nameservers: not a question")
	}
	c.msg, c.asked, c.id, c.began = append([]byte(nil), b...), m.Question[0], m.Id, time.Now()
	c.l.mu.Lock()
	c.q = c.l.question(c.asked.Qtype)
	over := c.q.over || !time.Now().Before(c.l.limit(c.q))
	c.l.mu.Unlock()
	if over {
		return 0, os.ErrDeadlineExceeded // Go would repeat a question whose time is up
	}
	c.play = 1
	c.due()
	return len(b), nil
}

func (c *conn) Read(b []byte) (int, error) {
	if c.q == nil {
		return 0, net.ErrClosed
	}
	c.l.mu.Lock()
	failures, last := c.q.failures, c.q.lastErr
	c.l.mu.Unlock()
	if failures >= 2 { // each server has said so twice
		return copy(b, c.numbered(last)), nil
	}
	for {
		if c.held != nil && !c.open(c.plan[0]) {
			return c.win(*c.held, b), nil // the first server will not say otherwise
		}
		// Every server in play has failed: the next one, or the end.
		for c.held == nil && c.idle() {
			if c.play < max(c.live, 1) && c.play < len(c.plan) {
				c.play++
				c.ask(c.plan[c.play-1])
				continue
			}
			return c.end(b)
		}
		at, news := c.next()
		if !time.Now().Before(at) {
			select {
			case got := <-c.got: // it came in time and only had to be looked at
				if n, ok := c.take(got, b); ok {
					return n, nil
				}
				continue
			default:
			}
			if n, err, ok := c.alarm(b); ok {
				return n, err
			}
			continue
		}
		t := time.NewTimer(time.Until(at))
		select {
		case got := <-c.got:
			t.Stop()
			if n, ok := c.take(got, b); ok {
				return n, nil
			}
		case <-t.C:
		case <-news: // the other question has its answer: this one may have less time
			t.Stop()
		case <-c.ctx.Done():
			t.Stop()
			return 0, c.ctx.Err()
		case <-c.closed:
			t.Stop()
			return 0, net.ErrClosed
		}
	}
}

// next is when something is due if no answer comes.
func (c *conn) next() (at time.Time, news chan struct{}) {
	c.l.mu.Lock()
	at, news = c.l.limit(c.q), c.l.news
	c.l.mu.Unlock()
	c.mu.Lock()
	if !c.deadline.IsZero() && c.deadline.Before(at) {
		at = c.deadline
	}
	c.mu.Unlock()
	if c.held != nil && c.heldTil.Before(at) {
		at = c.heldTil
	}
	if c.round < len(c.k.o.pace.rounds) {
		if r := c.began.Add(c.k.o.pace.rounds[c.round]); r.Before(at) {
			at = r
		}
	}
	return at, news
}

// alarm does what is due now; ok says that the question ends with it.
func (c *conn) alarm(b []byte) (n int, err error, ok bool) {
	if c.held != nil && !time.Now().Before(c.heldTil) {
		h := *c.held
		return c.win(h, b), nil, true
	}
	if c.round < len(c.k.o.pace.rounds) && !time.Now().Before(c.began.Add(c.k.o.pace.rounds[c.round])) {
		c.due()
		return 0, nil, false
	}
	// Nobody has answered in time.
	if c.held != nil {
		return c.win(*c.held, b), nil, true
	}
	c.l.mu.Lock()
	c.q.over = !time.Now().Before(c.l.limit(c.q))
	c.l.mu.Unlock()
	c.heard(nil)
	return 0, os.ErrDeadlineExceeded, true
}

// due makes the next round: the first server, then the second one too, then all,
// also those that are left out: when the others do not answer, they may.
func (c *conn) due() {
	c.round++
	switch c.round {
	case 1:
	case 2:
		c.play = max(c.play, min(2, c.live))
	default:
		c.play = len(c.plan)
	}
	for _, s := range c.plan[:min(c.play, len(c.plan))] {
		if !c.over(s) {
			c.ask(s)
		}
	}
}

// over reports whether s has failed at this question, at whichever asking.
func (c *conn) over(s *server) bool {
	for _, k := range c.socks {
		if k.server == s && k.failed {
			return true
		}
	}
	return false
}

// idle reports whether there is nobody left to wait for among those in play. A server
// that is left out is not waited for: the others have answered, with an error.
func (c *conn) idle() bool {
	for _, k := range c.socks {
		if !c.over(k.server) && (c.live == 0 || !k.server.isOut(c.k)) {
			return false
		}
	}
	return true
}

// end is the end of a question every server has failed at.
func (c *conn) end(b []byte) (int, error) {
	c.l.mu.Lock()
	last := c.q.lastErr
	if last != nil {
		c.q.failures++
		c.q.end = time.Now()
	}
	c.l.mu.Unlock()
	c.heard(nil)
	if last != nil {
		return copy(b, c.numbered(last)), nil
	}
	if c.failed == nil {
		c.failed = &net.OpError{Op: "dial", Net: "udp", Err: errors.New("no name server")}
	}
	return 0, c.failed
}

// numbered is an answer with Go's number for this question.
func (c *conn) numbered(b []byte) []byte {
	b = append([]byte(nil), b...)
	binary.BigEndian.PutUint16(b, c.id)
	return b
}

// ask sends the question to s: from a new port with a new number, so that the answer
// says which asking it is for; to a forwarder again from the same one (forwards).
func (c *conn) ask(s *server) {
	if forwards(s.addr.Addr()) {
		for _, k := range c.socks {
			if k.server == s {
				k.send(c)
				return
			}
		}
	}
	k := &socket{server: s, id: newID()}
	c.socks = append(c.socks, k)
	nc, err := c.k.o.Dial(c.ctx, "udp", s.addr.String())
	if err != nil {
		k.failed, c.failed = true, bare(err)
		return
	}
	k.conn = nc
	if k.send(c) {
		go k.read(c.k, c.l, c.asked, c.got)
	}
}

// take looks at what came; ok says that the question is answered and in b.
func (c *conn) take(got arrival, b []byte) (n int, ok bool) {
	if got.err != nil {
		got.s.failed, c.failed = true, got.err
		return 0, false
	}
	if !usable(got.m) {
		got.s.failed = true
		c.l.mu.Lock()
		c.q.lastErr = got.msg
		c.l.mu.Unlock()
		return 0, false
	}
	if got.m.Rcode == dns.RcodeNameError && got.s.server != c.plan[0] && c.open(c.plan[0]) {
		// A name only the first server knows, say: it gets its time.
		if c.held == nil {
			c.held, c.heldTil = &got, c.began.Add(c.k.o.pace.hold)
		}
		return 0, false
	}
	return c.win(got, b), true
}

// open reports whether an answer of s may still come.
func (c *conn) open(s *server) bool {
	if c.k.isSilent(s) {
		return false
	}
	for _, k := range c.socks {
		if k.server == s {
			return !c.over(s)
		}
	}
	return false
}

func (c *conn) win(got arrival, b []byte) int {
	if got.m.Truncated {
		c.k.noteCut(key(c.asked), got.s.server.addr)
	}
	c.l.mu.Lock()
	c.l.answered(c.q, got.a, binary.BigEndian.Uint16(got.msg[6:]) > 0 || got.m.Truncated)
	c.l.mu.Unlock()
	c.heard(got.s.server)
	c.held = nil
	return copy(b, c.numbered(got.msg))
}

// heard tells the owner of the program's own lookups who answered; nil: nobody.
func (c *conn) heard(by *server) {
	if !c.own || c.k.o.Heard == nil {
		return
	}
	if by != nil {
		c.k.o.Heard(by.addr, true)
		return
	}
	for i, s := range c.plan {
		if i < c.play {
			c.k.o.Heard(s.addr, false)
		}
	}
}

// Close ends the question. Sockets that still wait for an answer do so for a while
// after another one won: whether an earlier asking was lost or the server slow is
// known only then (Look.Settle).
func (c *conn) Close() error {
	c.once.Do(func() {
		close(c.closed)
		c.l.mu.Lock()
		won := c.q != nil && c.q.winner != nil
		c.l.mu.Unlock()
		for _, s := range c.socks {
			if s.conn == nil {
				continue
			}
			if !won || c.k.open.Load() > maxLate {
				s.conn.Close()
			}
		}
	})
	return nil
}

func (c *conn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	c.deadline = t
	c.mu.Unlock()
	return nil
}
func (c *conn) SetReadDeadline(t time.Time) error { return c.SetDeadline(t) }
func (c *conn) SetWriteDeadline(time.Time) error  { return nil }
func (c *conn) LocalAddr() net.Addr               { return &net.UDPAddr{} }
func (c *conn) RemoteAddr() net.Addr              { return &net.UDPAddr{} }
func (c *conn) ReadFrom(b []byte) (int, net.Addr, error) {
	n, err := c.Read(b)
	return n, c.RemoteAddr(), err
}
func (c *conn) WriteTo(b []byte, _ net.Addr) (int, error) { return c.Write(b) }

// bare is err without the addresses the net package puts into it: its text can get
// into a result, and the address of a node's name server never does.
func bare(err error) error {
	var op *net.OpError
	if !errors.As(err, &op) {
		return err
	}
	return &net.OpError{Op: op.Op, Net: op.Net, Err: op.Err}
}

// key names a question.
func key(q dns.Question) string {
	return strings.ToLower(q.Name) + " " + dns.TypeToString[q.Qtype]
}

// usable reports whether m answers its question: that there is no such name, or no
// address, is an answer. Everything else is the server's trouble, and so is a referral
// without a word (a server that does not look names up for others).
func usable(m *dns.Msg) bool {
	switch m.Rcode {
	case dns.RcodeNameError:
		return true
	case dns.RcodeSuccess:
		return m.Authoritative || m.RecursionAvailable || len(m.Answer) > 0 || len(m.Extra) > 0 || m.Truncated
	}
	return false
}

// parsed is the message in b, nil when it is none. One whose records do not read, as
// when it is cut in the middle of one, has its header and its question, and is Go's
// resolver's to judge, which reads no more of it than it needs.
func parsed(b []byte) *dns.Msg {
	m := new(dns.Msg)
	if m.Unpack(b) != nil && len(m.Question) != 1 {
		return nil
	}
	return m
}

// belongs reports whether m is an answer to q.
func belongs(m *dns.Msg, id uint16, q dns.Question) bool {
	return m.Id == id && m.Response && len(m.Question) == 1 && m.Question[0].Qtype == q.Qtype &&
		m.Question[0].Qclass == q.Qclass && strings.EqualFold(m.Question[0].Name, q.Name)
}

// socket is a port of its own for the askings of one question to one server.
type socket struct {
	server *server
	conn   net.Conn
	id     uint16
	failed bool // the conn's: an error came, or it could not be asked

	mu      sync.Mutex
	askings []*asking
}

// send sends the question of c, for the first time or again.
func (s *socket) send(c *conn) bool {
	if s.failed || s.conn == nil {
		return false
	}
	b := append([]byte(nil), c.msg...)
	binary.BigEndian.PutUint16(b, s.id)
	a := &asking{server: s.server, sent: time.Now()}
	s.mu.Lock()
	if len(s.askings) > 0 {
		a.first = s.askings[0].sent
	}
	s.askings = append(s.askings, a)
	s.mu.Unlock()
	c.l.mu.Lock()
	c.q.askings = append(c.q.askings, a)
	c.l.mu.Unlock()
	_ = s.conn.SetDeadline(a.sent.Add(c.k.o.pace.patience))
	if _, err := s.conn.Write(b); err != nil {
		c.l.mu.Lock()
		a.gone = true
		c.l.mu.Unlock()
		s.failed, c.failed = true, bare(err)
		if len(s.askings) == 1 {
			s.conn.Close() // nobody reads it
		}
		return false
	}
	return true
}

// read waits for the answer and hands it on. What does not belong to the question is
// passed over: it neither wins nor says that the server lives.
func (s *socket) read(k *Keeper, l *Look, q dns.Question, got chan<- arrival) {
	k.open.Add(1)
	defer k.open.Add(-1)
	defer s.conn.Close()
	b := make([]byte, maxAnswer)
	for {
		n, err := s.conn.Read(b)
		at := time.Now()
		s.mu.Lock()
		a := s.askings[len(s.askings)-1]
		s.mu.Unlock()
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) && at.Sub(a.sent) < k.o.pace.patience {
				continue // asked again meanwhile
			}
			closed := errors.Is(err, net.ErrClosed)
			refused := !closed && !errors.Is(err, os.ErrDeadlineExceeded)
			s.mu.Lock()
			all := s.askings
			s.mu.Unlock()
			l.mu.Lock()
			a.gone = refused
			for _, o := range all {
				o.cut = closed
			}
			l.mu.Unlock()
			if refused {
				hand(got, arrival{s: s, a: a, err: bare(err)})
			}
			return
		}
		m := parsed(b[:n])
		if m == nil || !belongs(m, s.id, q) {
			continue
		}
		ok := usable(m)
		l.mu.Lock()
		a.replied = at
		if ok {
			a.answered = at
		} else {
			a.gone = true
		}
		l.mu.Unlock()
		k.answered(s, a, at, ok)
		hand(got, arrival{s: s, a: a, m: m, msg: append([]byte(nil), b[:n]...)})
		return
	}
}

// hand never blocks: after the question has ended nobody reads.
func hand(got chan<- arrival, a arrival) {
	select {
	case got <- a:
	default:
	}
}

// stream is what Go's resolver gets for a TCP connection: when an answer was cut
// short, to the server that cut it; else to the first that can be connected to.
// The question names no server, so the connection is made when it is written.
type stream struct {
	k       *Keeper
	l       *Look
	ctx     context.Context
	network string
	address string

	conn net.Conn
	q    *question
	a    *asking

	mu       sync.Mutex
	deadline time.Time
}

func newStream(ctx context.Context, k *Keeper, network, address string, l *Look) *stream {
	return &stream{k: k, l: l, ctx: ctx, network: network, address: address}
}

func (s *stream) Write(b []byte) (int, error) {
	if s.conn != nil {
		return s.conn.Write(b)
	}
	m := new(dns.Msg)
	if len(b) < 2 || m.Unpack(b[2:]) != nil || len(m.Question) != 1 {
		return 0, errors.New("nameservers: not a question")
	}
	s.l.mu.Lock()
	s.q = s.l.question(m.Question[0].Qtype)
	over := !time.Now().Before(s.l.limit(s.q))
	s.l.mu.Unlock()
	if over {
		return 0, os.ErrDeadlineExceeded
	}
	list, _ := s.k.plan(s.address)
	if cut, ok := s.k.cutBy(key(m.Question[0])); ok {
		for i, o := range list {
			if o.addr == cut {
				list = append([]*server{o}, append(append([]*server(nil), list[:i]...), list[i+1:]...)...)
				break
			}
		}
	}
	err := error(&net.OpError{Op: "dial", Net: s.network, Err: errors.New("no name server")})
	for _, o := range list {
		a := &asking{server: o, sent: time.Now()}
		ctx, stop := context.WithTimeout(s.ctx, s.k.o.pace.connect)
		var c net.Conn
		c, err = s.k.o.Dial(ctx, s.network, o.addr.String())
		stop()
		err = bare(err)
		s.l.mu.Lock()
		a.gone = err != nil
		s.q.askings = append(s.q.askings, a)
		s.l.mu.Unlock()
		if err != nil {
			if s.ctx.Err() != nil {
				return 0, err
			}
			continue
		}
		s.mu.Lock()
		s.conn, s.a = c, a
		_ = c.SetDeadline(s.deadline)
		s.mu.Unlock()
		return c.Write(b)
	}
	return 0, err
}

func (s *stream) Read(b []byte) (int, error) {
	if s.conn == nil {
		return 0, net.ErrClosed
	}
	n, err := s.conn.Read(b)
	if err == nil {
		s.l.mu.Lock()
		s.a.answered, s.a.replied = time.Now(), time.Now()
		if s.q.winner == nil {
			s.q.winner, s.q.enough, s.q.had = s.a, true, time.Now()
		}
		s.q.end = time.Now()
		s.l.mu.Unlock()
	}
	return n, err
}

func (s *stream) Close() error {
	if s.conn == nil {
		return nil
	}
	return s.conn.Close()
}

func (s *stream) SetDeadline(t time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deadline = t
	if s.conn != nil {
		return s.conn.SetDeadline(t)
	}
	return nil
}
func (s *stream) SetReadDeadline(t time.Time) error  { return s.SetDeadline(t) }
func (s *stream) SetWriteDeadline(t time.Time) error { return s.SetDeadline(t) }
func (s *stream) LocalAddr() net.Addr                { return &net.TCPAddr{} }
func (s *stream) RemoteAddr() net.Addr               { return &net.TCPAddr{} }
