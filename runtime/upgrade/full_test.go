//go:build unix

package upgrade

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

// disk is a disk that may be full.
type disk struct{ full bool }

func (d *disk) save(dir string, st State) error {
	if d.full {
		return syscall.ENOSPC
	}
	return SaveState(dir, st)
}

// A new version the launcher did not start, because its start could not be
// counted, waits for the launcher once there is room again. Nothing else is
// installed meanwhile.
func TestCatchUpStartsTheNewVersion(t *testing.T) {
	f := newFixture(t)
	f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
	d := &disk{full: true}
	o := f.options(f.self, proto.ChannelStable)
	o.Save = d.save
	u := New(o)
	if !u.Behind() {
		t.Fatal("nothing left to do")
	}
	if restart, err := u.CatchUp(); restart || !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("on a full disk: %v, %v", restart, err)
	}
	if restart, err := u.Apply(t.Context(), f.offer(t, "v3.0.0", []byte("v3.0.0"), "b")); restart || err != nil {
		t.Fatalf("an offer meanwhile: %v, %v", restart, err)
	}
	d.full = false
	if restart, err := u.CatchUp(); !restart || err != nil {
		t.Fatalf("with room: %v, %v", restart, err)
	}
	if st, _ := LoadState(f.bin); st.Pending == nil || st.Pending.Version != "v2.0.0" || st.Pending.Starts != 0 {
		t.Fatalf("state = %+v", st)
	}
}

// A rollback the launcher could not save holds in the program that runs then:
// the version is not installed again, the center hears of it, and it is saved
// when there is room.
func TestCatchUpSavesTheRollback(t *testing.T) {
	f := newFixture(t)
	st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
	st.Pending.Starts = MaxStarts
	if err := SaveState(f.bin, st); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(st.Current.Path); err != nil { // by the launcher, to make room
		t.Fatal(err)
	}
	d := &disk{full: true}
	o := f.options(f.self, proto.ChannelStable)
	o.Save = d.save
	u := New(o)
	if !u.Behind() {
		t.Fatal("nothing left to do")
	}
	r := u.Report()
	if r == nil || r.ToVersion != "v2.0.0" || r.Reason != reasonCrashLoop || r.Outcome != proto.UpgradeRolledBack {
		t.Fatalf("report = %+v", r)
	}
	f.now = f.now.Add(time.Minute)
	if again := u.Report(); again == nil || *again != *r {
		t.Fatalf("another report a minute later: %+v", again)
	}
	if restart, err := u.CatchUp(); restart || !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("on a full disk: %v, %v", restart, err)
	}
	d.full = false // the center offers it again before the next try
	if restart, err := u.Apply(t.Context(), f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")); restart || err != nil {
		t.Fatalf("installed again: %v, %v", restart, err)
	}
	if restart, err := u.CatchUp(); restart || err != nil {
		t.Fatalf("with room: %v, %v", restart, err)
	}
	if got, _ := LoadState(f.bin); got.Pending != nil || !got.IsBlocked("v2.0.0", f.now) || got.Report == nil || *got.Report != *r {
		t.Fatalf("state = %+v", got)
	}
	if err := u.ClearReport(r); err != nil || u.Report() != nil {
		t.Fatalf("the report stays: %v", err)
	}
}

// A file that is gone is no rollback while the version may still be started: the
// launcher forgets it, as before, and so does nobody else.
func TestAMissingBinaryIsNoRollback(t *testing.T) {
	f := newFixture(t)
	st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
	if err := os.Remove(st.Current.Path); err != nil {
		t.Fatal(err)
	}
	if u := f.upgrader(f.self); u.Behind() || u.Report() != nil {
		t.Fatal("counts as rolled back")
	}
	d := DecideLaunch(st, f.self, f.now, exists)
	if d.State.Current != nil || len(d.State.Blocked) != 0 {
		t.Fatalf("%+v", d.State)
	}
}

// Expire makes room itself where it can, and leaves everything as it is where it
// cannot: the binary that runs is still the one the file names.
func TestExpireOnAFullDisk(t *testing.T) {
	f := newFixture(t)
	st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
	partial := filepath.Join(f.bin, ".download-1")
	if err := os.WriteFile(partial, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	full := true
	o := f.options(*st.Current, proto.ChannelStable)
	o.Save = func(dir string, st State) error {
		if full || exists(partial) {
			return syscall.ENOSPC
		}
		return SaveState(dir, st)
	}
	u := New(o)
	if restart, err := u.Expire(); restart || !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("on a full disk: %v, %v", restart, err)
	}
	if !exists(st.Current.Path) || !u.PendingForSelf() {
		t.Fatal("rolled back by half")
	}
	if err := os.WriteFile(partial, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	full = false
	if restart, err := u.Expire(); !restart || err != nil {
		t.Fatalf("where a partial download is in the way: %v, %v", restart, err)
	}
	if got, _ := LoadState(f.bin); got.Current == nil || got.Current.Version != "v1.0.0" || !got.IsBlocked("v2.0.0", f.now) {
		t.Fatalf("state = %+v", got)
	}
}
