package tasks_test

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/limits"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/resultbuf"
	"go.cloud.me/test-agent/runtime/tasks"
	"go.cloud.me/test-agent/runtime/tasks/taskstest"
)

// results counts the result frames of task id that s was given.
func results(s *recSender, id string) (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.frames {
		if r, err := proto.Payload[proto.Result](f); f.Type == proto.TypeResult && err == nil && r.TaskID == id {
			n++
		}
	}
	return n
}

func repeatEnv(t *testing.T) *env {
	prof, _ := platform.For(proto.PlatformLinux)
	e := &env{snd: &recSender{t: t}, buf: resultbuf.New(1<<20, nil), fake: &taskstest.Fake{}}
	e.lim = limits.New(limits.Options{Profile: prof, StorePath: t.TempDir() + "/t.json"})
	e.m = tasks.NewManager(tasks.Options{Runner: e.fake, Limits: e.lim, Buffer: e.buf})
	e.m.SetClock(time.Now().UnixMilli(), time.Now())
	e.m.SetSender(e.snd)
	return e
}

// A result the gateway does not confirm is sent again on the session that is open, ever
// less often, until it is confirmed.
func TestAnUnconfirmedResultIsSentAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := repeatEnv(t)
		e.m.Handle(task("k1", proto.KindDNS, `{"name":"example.com"}`))
		e.m.Handle(task("k2", proto.KindDNS, `{"name":"example.com"}`))
		synctest.Wait()
		e.m.Ack("k2")
		if a, b := results(e.snd, "k1"), results(e.snd, "k2"); a != 1 || b != 1 {
			t.Fatalf("sent %d and %d times at first", a, b)
		}
		time.Sleep(4900 * time.Millisecond)
		if n := results(e.snd, "k1"); n != 1 {
			t.Errorf("%d times within 5 s", n)
		}
		time.Sleep(3 * time.Second)
		if n := results(e.snd, "k1"); n != 2 {
			t.Errorf("%d times after 8 s, want 2", n)
		}
		time.Sleep(5 * time.Minute)
		many := results(e.snd, "k1")
		if many < 5 || many > 12 {
			t.Errorf("%d times in 5 minutes", many)
		}
		e.m.Ack("k1")
		time.Sleep(20 * time.Minute)
		if a, b := results(e.snd, "k1"), results(e.snd, "k2"); a != many || b != 1 {
			t.Errorf("sent after the confirmation: %d and %d times", a-many, b-1)
		}
	})
}

// Two minutes in which the gateway can store nothing: every result arrives once it can,
// and none goes out after it has been confirmed.
func TestAnOutageOfTheGateway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := repeatEnv(t)
		const n, one = 200, 3 // results, tasks at a time
		began := time.Now()
		stored, copies, size := map[string]int{}, 0, 0
		look := func() { // what the gateway does with the frames since the last look
			e.snd.mu.Lock()
			frames := e.snd.frames
			e.snd.frames = nil
			e.snd.mu.Unlock()
			for _, f := range frames {
				if f.Type != proto.TypeResult {
					continue
				}
				r, err := proto.Payload[proto.Result](f)
				if err != nil {
					t.Fatal(err)
				}
				copies, size = copies+1, size+len(f.Data)
				if time.Since(began) >= 2*time.Minute {
					stored[r.TaskID]++
					e.m.Ack(r.TaskID)
				}
			}
		}
		for i := range n {
			e.m.Handle(task(fmt.Sprintf("k%d", i), proto.KindDNS, `{"name":"example.com"}`))
			if i%one == 0 {
				synctest.Wait()
				time.Sleep(100 * time.Millisecond)
			}
			look()
		}
		for time.Since(began) < 5*time.Minute {
			time.Sleep(100 * time.Millisecond)
			look()
		}
		if len(stored) != n || e.buf.Len() != 0 {
			t.Errorf("%d of %d stored, %d still kept", len(stored), n, e.buf.Len())
		}
		for id, k := range stored {
			if k != 1 {
				t.Errorf("%s went out %d times to a gateway that stored it at once", id, k)
			}
		}
		if copies > 6*n {
			t.Errorf("%d copies of %d results", copies, n)
		}
		t.Logf("%d results, %d frames, %d bytes, %.1f for each", n, copies, size, float64(copies)/n)
	})
}

// A new session sends what is unconfirmed once by itself; one that has expired is not
// sent any more.
func TestTheNextSessionSendsAnUnconfirmedResultOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := repeatEnv(t)
		e.m.Handle(task("k1", proto.KindDNS, `{"name":"example.com"}`))
		synctest.Wait()
		e.m.SetSender(nil)
		time.Sleep(4 * time.Minute)
		if n := results(e.snd, "k1"); n != 1 {
			t.Errorf("%d times without a session", n)
		}
		next := &recSender{t: t}
		e.m.SetSender(next)
		e.m.FlushBuffered()
		time.Sleep(time.Second)
		if n := results(next, "k1"); n != 1 {
			t.Errorf("%d times at the beginning of the next session", n)
		}
		time.Sleep(time.Hour)
		n := results(next, "k1")
		time.Sleep(time.Hour)
		if again := results(next, "k1"); n < 2 || again != n || e.buf.Len() != 0 {
			t.Errorf("%d, then %d times, %d kept: a result that has expired", n, again, e.buf.Len())
		}
	})
}
