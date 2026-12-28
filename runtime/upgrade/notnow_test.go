package upgrade

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"go.cloud.me/test-agent/proto"
)

// waiting returns an upgrader of an agent that would not be started again while why is set.
func (f *fixture) waiting(self Binary, why *error) *Upgrader {
	o := f.options(self, proto.ChannelStable)
	o.NotNow = func() error { return *why }
	return New(o)
}

var errRouter = errors.New("restart the router")

func waits(t *testing.T, what string, u *Upgrader, up proto.Upgrade) {
	t.Helper()
	restart, err := u.Apply(context.Background(), up)
	var wait *NotNowError
	if restart || !errors.As(err, &wait) || wait.Why != errRouter {
		t.Fatalf("%s: restart %v, %v", what, restart, err)
	}
	if r := u.Report(); r == nil || r.Outcome != proto.UpgradeFailed || r.Reason != "router_restart" || r.ToVersion != up.Version {
		t.Errorf("%s: the center is told %+v", what, r)
	}
}

// An offer waits without a download and without a word on the disk, and is taken as soon as
// the agent would be started again.
func TestAnOfferWaitsForTheRouter(t *testing.T) {
	f, why := newFixture(t), errRouter
	u := f.waiting(f.self, &why)
	up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
	waits(t, "offer", u, up)
	waits(t, "the same offer again", u, up)
	if n := f.dl.count(urlPath(t, up.URL)); n != 0 {
		t.Errorf("%d downloads", n)
	}
	if _, err := os.Stat(filepath.Join(f.bin, StateFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("state.json: %v", err)
	}
	if restart, err := u.Apply(context.Background(), f.offer(t, "v1.0.0", []byte("v1.0.0"), "b")); restart || err != nil {
		t.Errorf("an offer of the running version: %v, %v", restart, err)
	}
	why = nil
	if restart, err := u.Apply(context.Background(), up); !restart || err != nil {
		t.Errorf("after the restart: %v, %v", restart, err)
	}
}

// What would end the agent for the version before does not: a rollback frame, and a new
// version that has not reached the center (its line may come back).
func TestGoingBackWaitsForTheRouter(t *testing.T) {
	f, why := newFixture(t), errRouter
	st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
	u := f.waiting(*st.Current, &why)
	if restart, err := u.Expire(); restart || err != nil {
		t.Fatalf("Expire: %v, %v", restart, err)
	}
	if st, _ = LoadState(f.bin); st.Pending == nil || st.Current == nil || st.Current.Version != "v2.0.0" || len(st.Blocked) != 0 {
		t.Fatalf("Expire changed the state: %+v", st)
	}
	if err := u.Confirm(); err != nil { // the line is back
		t.Fatal(err)
	}
	back := proto.Upgrade{Version: "v1.0.0", Rollback: true}
	waits(t, "rollback", u, back)
	if st, _ = LoadState(f.bin); st.Current == nil || st.Current.Version != "v2.0.0" {
		t.Fatalf("the rollback changed the state: %+v", st)
	}
	why = nil
	if restart, err := u.Apply(context.Background(), back); !restart || err != nil {
		t.Errorf("after the restart: %v, %v", restart, err)
	}
}

// A state that could not be saved is, and the version it names waits for the next start.
func TestCatchUpWaitsForTheRouter(t *testing.T) {
	f, why := newFixture(t), errRouter
	f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
	d := &disk{full: true}
	o := f.options(f.self, proto.ChannelStable)
	o.NotNow, o.Save = func() error { return why }, d.save
	u := New(o)
	if restart, err := u.CatchUp(); restart || !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("on a full disk: %v, %v", restart, err)
	}
	d.full = false
	if restart, err := u.CatchUp(); restart || err != nil {
		t.Fatalf("with room: %v, %v", restart, err)
	}
	why = nil
	if restart, err := u.CatchUp(); !restart || err != nil {
		t.Fatalf("after the restart: %v, %v", restart, err)
	}
}
