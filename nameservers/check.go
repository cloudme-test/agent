package nameservers

import (
	"context"
	"math"
	"math/rand/v2"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/proto"
)

const (
	stateOK     = proto.DNSStateOK
	stateLossy  = proto.DNSStateLossy
	stateSilent = proto.DNSStateSilent
	// stateErrors, that a server answers with nothing but errors, stays on the node: the
	// center is told that it answers.
	stateErrors = "errors"
)

// server is one of the node's name servers and what is known of it. Everything but
// addr is guarded by Keeper.mu.
type server struct {
	addr    netip.AddrPort
	silent  bool      // it answered no question of the last check
	leftOut bool      // and another one did
	back    int       // answers in a row since it is left out
	errors  bool      // it answered the last check with an error
	asked   time.Time // when it was last asked, since it is left out (Options.NoTimer)

	seen  window // questions of the last hour, and those that were lost
	took  []time.Duration
	state string
	since time.Time
}

// maxTook is how many of the last answers a median is made of.
const maxTook = 64

func (k *Keeper) isSilent(s *server) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return s.silent
}

func (s *server) isOut(k *Keeper) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return s.leftOut
}

// window counts something, and a part of it, over the last hour.
type window struct {
	at        [12]int64 // which five minutes a place holds
	all, part [12]int64
}

func (w *window) add(now time.Time, part bool) {
	five := now.Unix() / 300
	i := five % 12
	if w.at[i] != five {
		w.at[i], w.all[i], w.part[i] = five, 0, 0
	}
	w.all[i]++
	if part {
		w.part[i]++
	}
}

func (w *window) sum(now time.Time) (all, part int64) {
	five := now.Unix() / 300
	for i, at := range w.at {
		if at > five-12 && at <= five {
			all, part = all+w.all[i], part+w.part[i]
		}
	}
	return all, part
}

// answered records an answer in a lookup. Of the askings before it at the same
// server only those count as lost that certainly were: names whose own servers are
// silent keep a good server from answering too. A forwarder that is asked again on the
// same port does not say which question it answers.
func (k *Keeper) answered(s *socket, a *asking, at time.Time, ok bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	s.server.seen.add(at, false)
	if ok && a.first.IsZero() {
		s.server.time(at.Sub(a.sent))
	}
	k.judge()
}

func (s *server) time(d time.Duration) {
	if len(s.took) == maxTook {
		s.took = append(s.took[:0], s.took[1:]...)
	}
	s.took = append(s.took, d)
}

func (s *server) median() time.Duration {
	if len(s.took) == 0 {
		return 0
	}
	t := slices.Sorted(slices.Values(s.took))
	return t[len(t)/2]
}

// noteLost records the askings of a lookup that certainly got no answer although the
// server lives. Settle's caller has ended the test, so all is known.
func (k *Keeper) noteLost(lost []*server) {
	if len(lost) == 0 {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, s := range lost {
		s.seen.add(time.Now(), true)
	}
	k.judge()
}

// judge sets the state of every server. k.mu is held.
func (k *Keeper) judge() {
	now := time.Now()
	for i, s := range k.servers {
		asked, lost := s.seen.sum(now)
		state := stateOK
		share := 0.05
		if s.state == stateLossy {
			share = 0.03 // so that it does not go to and fro
		}
		switch {
		case s.silent:
			state = stateSilent
		case s.errors:
			state = stateErrors
		case asked >= 20 && float64(lost) >= share*float64(asked):
			state = stateLossy
		}
		if state == s.state {
			continue
		}
		k.o.Log.Info("name server of this node", "position", i+1, "state", state, "before", s.state, "left_out", s.leftOut)
		s.state, s.since = state, now
	}
}

// wantCheck asks Run for a check now. One after a slow lookup is allowed when there
// is a token left; always is for a change that a check has to look at.
func (k *Keeper) wantCheck(always bool) {
	k.mu.Lock()
	now := time.Now()
	k.tokens = min(maxTokens, k.tokens+float64(now.Sub(k.tokensAt))/float64(k.o.pace.refill))
	k.tokensAt = now
	ok := always || k.tokens >= 1
	if ok && !always {
		k.tokens--
	}
	k.mu.Unlock()
	if !ok {
		return
	}
	select {
	case k.kick <- struct{}{}:
	default:
	}
}

// Changed says that the node is on another network, for a system that tells.
func (k *Keeper) Changed() {
	k.mu.Lock()
	k.sync()
	for _, s := range k.servers {
		s.silent, s.leftOut, s.errors, s.back = false, false, false, 0
	}
	k.judge()
	k.mu.Unlock()
	k.wantCheck(true)
}

// Run checks the servers until ctx ends: at the start, then about every ten minutes,
// a server that is left out about every minute, and soon after a slow lookup.
func (k *Keeper) Run(ctx context.Context) {
	spread := func(d time.Duration) time.Duration { return time.Duration((0.8 + 0.4*rand.Float64()) * float64(d)) }
	k.check(ctx, nil)
	routine := time.Now().Add(spread(k.o.pace.routine))
	for ctx.Err() == nil {
		wait := time.Hour
		out := k.out()
		if !k.o.NoTimer {
			wait = time.Until(routine)
			if len(out) > 0 {
				wait = min(wait, spread(k.o.pace.outAgain))
			}
		}
		t := time.NewTimer(max(wait, 0))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-k.kick:
			t.Stop()
			k.check(ctx, nil)
		case <-k.back:
			t.Stop()
			k.check(ctx, k.out())
		case <-t.C:
			switch {
			case k.o.NoTimer:
			case !time.Now().Before(routine):
				k.check(ctx, nil)
				routine = time.Now().Add(spread(k.o.pace.routine))
			default:
				k.check(ctx, out)
			}
		}
	}
}

// out returns the servers that are left out.
func (k *Keeper) out() (list []*server) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, s := range k.servers {
		if s.leftOut {
			list = append(list, s)
		}
	}
	return list
}

// check asks each server of only, or all of them, until it answers, at most three
// times a second apart, and one that is left out once. Then it decides who is left out.
func (k *Keeper) check(ctx context.Context, only []*server) {
	k.mu.Lock()
	k.sync()
	list := slices.Clone(k.servers)
	if only != nil {
		list = slices.DeleteFunc(list, func(s *server) bool { return !slices.Contains(only, s) })
	}
	k.mu.Unlock()
	type result struct{ answers, errors bool }
	results := make([]result, len(list))
	var wg sync.WaitGroup
	for i, s := range list {
		wg.Go(func() {
			times := 3
			if s.isOut(k) {
				times = 1
			}
			results[i].answers, results[i].errors = k.probe(ctx, s, times)
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.checked = true
	for i, s := range list {
		r := results[i]
		s.errors = r.answers && r.errors
		switch {
		case !r.answers:
			s.silent, s.back = true, 0
		case s.leftOut:
			if s.back++; s.back >= 2 {
				s.silent = false
			}
		default:
			s.silent = false
		}
	}
	// Those of one list stand in for each other.
	lookups := map[*server]bool{}
	for i, s := range k.servers {
		lookups[s] = i < k.lookups
	}
	for _, s := range k.servers {
		was := s.leftOut
		s.leftOut = s.silent && k.o.System == nil && slices.ContainsFunc(k.servers, func(o *server) bool { return !o.silent && lookups[o] == lookups[s] })
		if was != s.leftOut {
			s.back, s.asked = 0, time.Now()
		}
	}
	k.judge()
}

// probe asks s for the Keeper's own name.
func (k *Keeper) probe(ctx context.Context, s *server, times int) (answers, failed bool) {
	p := k.o.pace
	m := new(dns.Msg)
	if k.o.Name == "" {
		m.SetQuestion(".", dns.TypeNS)
	} else {
		m.SetQuestion(k.o.Name, dns.TypeA)
	}
	type reply struct {
		n        int // of the asking
		sent, at time.Time
		ok       bool
	}
	replies := make(chan reply, times)
	asked, lost := 0, 0
	stop := make(chan struct{})
	defer close(stop)
	open := 0
	again := time.NewTimer(0)
	defer again.Stop()
	for {
		select {
		case <-ctx.Done():
			return false, false
		case <-again.C:
			open++
			times--
			n := asked
			asked++
			go func() {
				q := m.Copy()
				q.Id = newID()
				sent := time.Now()
				at, ok := k.once(ctx, s.addr, q, stop)
				replies <- reply{n, sent, at, ok}
			}()
			if times > 0 {
				again.Reset(p.rounds[1])
			}
		case r := <-replies:
			open--
			k.mu.Lock()
			s.seen.add(time.Now(), r.at.IsZero())
			if !r.at.IsZero() {
				s.time(r.at.Sub(r.sent))
				for range r.n - lost {
					s.seen.add(time.Now(), true) // asked before this one, and the server is there
				}
			}
			k.mu.Unlock()
			if r.at.IsZero() {
				lost++
				if open == 0 && times == 0 {
					return false, false
				}
				continue
			}
			return true, !r.ok
		}
	}
}

// once sends q to a and waits for the answer: zero time when none came. ok says that
// it was no error.
func (k *Keeper) once(ctx context.Context, a netip.AddrPort, q *dns.Msg, stop <-chan struct{}) (at time.Time, ok bool) {
	c, err := k.o.Dial(ctx, "udp", a.String())
	if err != nil {
		return time.Time{}, false
	}
	defer c.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-stop:
		case <-ctx.Done():
		case <-done:
			return
		}
		c.Close()
	}()
	b, err := q.Pack()
	if err != nil {
		return time.Time{}, false
	}
	_ = c.SetDeadline(time.Now().Add(k.o.pace.patience))
	if _, err := c.Write(b); err != nil {
		return time.Time{}, false
	}
	buf := make([]byte, maxAnswer)
	for {
		n, err := c.Read(buf)
		if err != nil {
			return time.Time{}, false
		}
		if m := parsed(buf[:n]); m != nil && belongs(m, q.Id, q.Question[0]) {
			return time.Now(), usable(m)
		}
	}
}

// Status is a server for the node's own status, which only its owner reads, on the
// node: it has the address, and more than the center is told.
type Status struct {
	Address string `json:"address"`
	proto.DNSServer
	// ForTests: a router's server behind its own forwarder, which only a DNS test asks.
	ForTests bool   `json:"for_dns_tests_only,omitempty"`
	LeftOut  bool   `json:"left_out,omitempty"` // not asked while others answer
	Since    string `json:"since"`              // when State began
}

// Status returns the servers with their addresses, in the owner's order.
func (k *Keeper) Status() (out []Status) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.sync()
	for i, s := range k.servers {
		o := Status{Address: s.addr.String(), DNSServer: s.told(i), ForTests: i >= k.lookups, LeftOut: s.leftOut,
			Since: s.since.UTC().Format(time.RFC3339)}
		o.State = s.state
		out = append(out, o)
	}
	return out
}

// told is what the center is told of s, the i-th. Keeper.mu is held.
func (s *server) told(i int) proto.DNSServer {
	o := proto.DNSServer{N: i + 1, Net: netOf(s.addr.Addr()), State: s.state,
		Ms: math.Round(float64(s.median())/float64(time.Microsecond)) / 1000}
	if s.state == stateErrors {
		o.State = stateOK
	}
	o.Asked, o.Lost = s.seen.sum(time.Now())
	return o
}

// State is what the center is told; false until the first check is over, when nothing is
// known yet. It is about the servers the node looks names up with and no others.
func (k *Keeper) State() (d proto.DNSState, known bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.sync()
	d = proto.DNSState{Version: proto.DNSStateV1, Servers: []proto.DNSServer{}}
	for i, s := range k.servers[:k.lookups] {
		d.Servers = append(d.Servers, s.told(i))
	}
	return d, k.checked
}
