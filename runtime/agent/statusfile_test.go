package agent_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
)

// ticks is long enough for the harness's agent to look at its status file several times (StatusEvery, 50 ms).
const ticks = 400 * time.Millisecond

// statusFile is the file as it is on the disk: every write replaces it (untouched).
func (h *harness) statusFile() os.FileInfo {
	h.t.Helper()
	st, err := os.Stat(filepath.Join(h.cfg.Profile.RunDir, agent.StatusFile))
	if err != nil {
		h.t.Fatal(err)
	}
	return st
}

// untouched reports whether nobody has written the file since. Its number alone does not tell: the next file but one may
// get it back.
func untouched(before, now os.FileInfo) bool {
	return os.SameFile(before, now) && before.ModTime().Equal(now.ModTime())
}

// connectedAndQuiet waits until the status file says connected and nothing in it moves any more.
func (h *harness) connectedAndQuiet() (s *fakegw.Session, st os.FileInfo) {
	h.t.Helper()
	s = h.session()
	eventually(h.t, "connected", func() bool { return h.status().Connected })
	time.Sleep(ticks)
	return s, h.statusFile()
}

// The status file is written when it says something new, and when it is gone; not every few seconds all day.
func TestTheStatusFileIsWrittenOnlyWhenItSaysSomethingNew(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.start()
	s, before := h.connectedAndQuiet()
	time.Sleep(ticks)
	if !untouched(before, h.statusFile()) {
		t.Fatal("written again although nothing in it had changed")
	}
	if err := s.SendTask(newTask("k1", proto.KindDNS, `{"name":"example.com"}`)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the test's traffic in the file", func() bool { return h.status().TrafficDayBytes == 1000 && h.status().BufferedResults == 0 })
	if err := os.Remove(filepath.Join(h.cfg.Profile.RunDir, agent.StatusFile)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "a file that was removed is back", func() bool { return h.status().Connected })
}

// Where the file is on flash, what every test moves waits: the counts are written with the next change of anything else, or
// after StatusCountsEvery.
func TestTheStatusFileOnFlashDoesNotFollowEveryTest(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.cfg.Profile.StatusCountsEvery = time.Hour
	h.start()
	s, before := h.connectedAndQuiet()
	for _, id := range []string{"k1", "k2"} {
		if err := s.SendTask(newTask(id, proto.KindDNS, `{"name":"example.com"}`)); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the result stored", func() bool { return h.c.ResultAcks(id) == 1 })
		time.Sleep(ticks)
	}
	if !untouched(before, h.statusFile()) {
		t.Fatal("written for a test's counts")
	}
	s.Close()
	h.session()
	eventually(t, "a new session writes it, counts and all", func() bool {
		st := h.status()
		return st.Connected && st.TrafficDayBytes == 2000 && !untouched(before, h.statusFile())
	})
}

// It is not for ever: once StatusCountsEvery has passed the counts are written by themselves.
func TestTheStatusFileOnFlashCatchesUp(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.cfg.Profile.StatusCountsEvery = time.Second
	h.start()
	s, _ := h.connectedAndQuiet()
	if err := s.SendTask(newTask("k1", proto.KindDNS, `{"name":"example.com"}`)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the counts in the file", func() bool { return h.status().TrafficDayBytes == 1000 })
}
