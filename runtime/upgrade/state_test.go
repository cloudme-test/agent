package upgrade

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

var now = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// boot is the wall clock of a router that has not synced yet.
var boot = time.Unix(0, 0).UTC()

func existsAll(string) bool { return true }

func TestDecideLaunch(t *testing.T) {
	self := Binary{Version: "v1.0.0", Path: "/usr/bin/cloudme-test-agent"}
	v2 := &Binary{Version: "v2.0.0", Path: "/bin/cloudme-test-agent-v2.0.0"}
	v15 := &Binary{Version: "v1.5.0", Path: "/bin/cloudme-test-agent-v1.5.0"}
	selfCopy := self

	d := DecideLaunch(State{Format: 1}, self, now, existsAll)
	if d.Exec != "" || d.Changed {
		t.Fatalf("empty state: %+v", d)
	}
	d = DecideLaunch(State{Format: 1, Current: v2, Previous: &selfCopy}, self, now, existsAll)
	if d.Exec != v2.Path || d.Changed {
		t.Fatalf("newer current: %+v", d)
	}
	d = DecideLaunch(State{Format: 1, Current: &selfCopy}, self, now, existsAll)
	if d.Exec != "" {
		t.Fatalf("current is self: %+v", d)
	}
	newerSelf := Binary{Version: "v3.0.0", Path: self.Path}
	d = DecideLaunch(State{Format: 1, Current: v2, Previous: v15}, newerSelf, now, existsAll)
	if d.Exec != "" || !d.Changed || d.State.Current != nil || d.State.Previous != nil {
		t.Fatalf("package newer than current: %+v", d)
	}
	gone := func(p string) bool { return p != v2.Path }
	d = DecideLaunch(State{Format: 1, Current: v2}, self, now, gone)
	if d.Exec != "" || !d.Changed || d.State.Current != nil {
		t.Fatalf("current file missing: %+v", d)
	}
	pending := &Pending{Version: "v2.0.0", FromVersion: "v1.5.0", DeadlineUnixMs: now.Add(time.Minute).UnixMilli()}
	d = DecideLaunch(State{Format: 1, Current: v2, Previous: v15, Pending: pending}, self, now, existsAll)
	if d.Exec != v2.Path || !d.Changed || d.State.Pending.Starts != 1 {
		t.Fatalf("pending first start: %+v", d)
	}
}

func TestDecideLaunchRollsBack(t *testing.T) {
	self := Binary{Version: "v1.0.0", Path: "/usr/bin/cloudme-test-agent"}
	v2 := &Binary{Version: "v2.0.0", Path: "/bin/cloudme-test-agent-v2.0.0"}
	v15 := &Binary{Version: "v1.5.0", Path: "/bin/cloudme-test-agent-v1.5.0"}

	crashing := &Pending{Version: "v2.0.0", FromVersion: "v1.5.0", DeadlineUnixMs: now.Add(time.Minute).UnixMilli(), Starts: MaxStarts}
	d := DecideLaunch(State{Format: 1, Current: v2, Previous: v15, Pending: crashing}, self, now, existsAll)
	if d.Exec != v15.Path || d.State.Pending != nil || d.State.Report == nil ||
		d.State.Report.Reason != "crash_loop" || d.State.Report.Outcome != proto.UpgradeRolledBack ||
		d.State.Report.ToVersion != "v2.0.0" || d.State.Report.FromVersion != "v1.5.0" {
		t.Fatalf("crash loop: %+v report %+v", d, d.State.Report)
	}
	if !d.State.IsBlocked("v2.0.0", now.Add(23*time.Hour)) || d.State.IsBlocked("v2.0.0", now.Add(25*time.Hour)) {
		t.Fatalf("rolled-back version must be blocked for 24 h: %+v", d.State.Blocked)
	}

	selfCopy := self
	stuck := &Pending{Version: "v2.0.0", FromVersion: "v1.0.0", DeadlineUnixMs: now.Add(-2 * time.Minute).UnixMilli()}
	d = DecideLaunch(State{Format: 1, Current: v2, Previous: &selfCopy, Pending: stuck}, self, now, existsAll)
	if d.Exec != "" || d.State.Report == nil || d.State.Report.Reason != "health_timeout" {
		t.Fatalf("stuck: %+v", d)
	}

	gone := func(p string) bool { return p != v15.Path }
	d = DecideLaunch(State{Format: 1, Current: v2, Previous: v15}, self, now, gone)
	if d.Exec != v2.Path || !d.Changed || d.State.Previous != nil {
		t.Fatalf("previous missing: %+v", d)
	}
}

func TestStateFileAndPrune(t *testing.T) {
	dir := t.TempDir()
	if s, err := LoadState(dir); err != nil || s.Format != 1 || s.Current != nil {
		t.Fatalf("missing state: %+v %v", s, err)
	}
	keep1 := filepath.Join(dir, BinaryPrefix+"v2.0.0")
	keep2 := filepath.Join(dir, BinaryPrefix+"v1.5.0")
	junk := filepath.Join(dir, BinaryPrefix+"v0.9.0")
	partial := filepath.Join(dir, ".download-123")
	other := filepath.Join(dir, "unrelated.txt")
	for _, p := range []string{keep1, keep2, junk, partial, other} {
		_ = os.WriteFile(p, []byte("x"), 0o755)
	}
	s := State{Format: 1, Current: &Binary{"v2.0.0", keep1}, Previous: &Binary{"v1.5.0", keep2}}
	s.Block("v3.0.0", now, time.Hour)
	if err := SaveState(dir, s); err != nil {
		t.Fatal(err)
	}
	got, err := LoadState(dir)
	if err != nil || got.Current.Path != keep1 || !got.IsBlocked("v3.0.0", now) {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	Prune(dir, got)
	for p, want := range map[string]bool{keep1: true, keep2: true, junk: false, partial: false, other: true} {
		if _, err := os.Stat(p); (err == nil) != want {
			t.Errorf("%s exists=%v, want %v", filepath.Base(p), err == nil, want)
		}
	}
	_ = os.WriteFile(filepath.Join(dir, StateFile), []byte("{"), 0o600)
	if _, err := LoadState(dir); err == nil {
		t.Fatal("corrupt state accepted")
	}
}

func TestBlockList(t *testing.T) {
	var s State
	s.Block("v2.0.0", now, time.Hour)
	s.Block("v2.0.0", now, 30*time.Minute)                  // an earlier deadline does not shorten the block
	s.Block("v1.9.0", now.Add(-2*time.Minute), time.Minute) // expired at now: dropped by the next Block
	s.Block("v2.1.0", now, time.Minute)
	if !s.IsBlocked("v2.0.0", now.Add(50*time.Minute)) || s.IsBlocked("v2.0.0", now.Add(61*time.Minute)) {
		t.Fatalf("v2.0.0 block = %+v", s.Blocked)
	}
	if s.IsBlocked("v1.9.0", now) || len(s.Blocked) != 2 {
		t.Fatalf("expired entries must be pruned: %+v", s.Blocked)
	}
	// Older agents wrote a "channel" key; it must still load.
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, StateFile), []byte(`{"format":1,"channel":"beta"}`), 0o644)
	if _, err := LoadState(dir); err != nil {
		t.Fatalf("state with an old key: %v", err)
	}
}

func TestLaunchSkipsWhenAlreadyLaunched(t *testing.T) {
	dir := t.TempDir()
	_ = SaveState(dir, State{Format: 1, Current: &Binary{"v9.0.0", "/nonexistent/should-not-exec"}})
	t.Setenv(EnvLaunched, "1")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := Launch(dir, "", proto.PlatformLinux, Binary{Version: "v1.0.0", Path: "/x"}, []string{"agent", "run"}, now, log); err != nil {
		t.Fatalf("Launch with %s=1: %v", EnvLaunched, err)
	}
	t.Setenv(EnvLaunched, "")
	// Target missing: the state is cleared and the process continues as itself.
	if err := Launch(dir, "", proto.PlatformLinux, Binary{Version: "v1.0.0", Path: "/x"}, []string{"agent", "run"}, now, log); err != nil {
		t.Fatal(err)
	}
	if s, _ := LoadState(dir); s.Current != nil {
		t.Fatalf("state not cleared: %+v", s)
	}
}

// ---- versions are compared with version.Compare ----

func TestSameVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"v1.2.3", "1.2.3", true},
		{"1.2.3", "v1.2.3", true},
		{"v1.2.3", "v1.2.4", false},
		{"v1.0.0-rc.1", "1.0.0-rc.1", true},
		{"v1.0.0-rc.1", "v1.0.0", false},
		// Unparsable versions fall back to string equality.
		{"dev", "dev", true},
		{"dev", "v1.0.0", false},
		{"", "", true},
		{"v1.2.3 ", "v1.2.3", false},
	} {
		if got := sameVersion(c.a, c.b); got != c.want {
			t.Errorf("sameVersion(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestBlockVersionForms(t *testing.T) {
	var s State
	s.Block("v2.0.0", now, time.Hour)
	if !s.IsBlocked("2.0.0", now) || !s.IsBlocked("v2.0.0", now) {
		t.Fatalf("blocking v2.0.0 must also block 2.0.0: %+v", s.Blocked)
	}
	var bare State
	bare.Block("2.0.0", now, time.Hour)
	if !bare.IsBlocked("v2.0.0", now) {
		t.Fatalf("blocking 2.0.0 must also block v2.0.0: %+v", bare.Blocked)
	}
	// The other spelling extends the same entry instead of adding a second one.
	s.Block("2.0.0", now, 2*time.Hour)
	if len(s.Blocked) != 1 || !s.IsBlocked("v2.0.0", now.Add(90*time.Minute)) || s.IsBlocked("v2.0.0", now.Add(121*time.Minute)) {
		t.Fatalf("spelling variants must share one entry: %+v", s.Blocked)
	}
	if s.IsBlocked("v2.0.1", now) {
		t.Fatal("another version is blocked")
	}
	s.Block("weird", now, time.Hour)
	if !s.IsBlocked("weird", now) || s.IsBlocked("other", now) {
		t.Fatalf("unparsable versions compare as strings: %+v", s.Blocked)
	}
}

func TestDecideLaunchPendingVersionForms(t *testing.T) {
	self := Binary{Version: "v1.0.0", Path: "/usr/bin/cloudme-test-agent"}
	prev := self
	cur := &Binary{Version: "v1.1.0", Path: "/bin/cloudme-test-agent-v1.1.0"}
	pending := func(starts int) *Pending {
		return &Pending{Version: "1.1.0", FromVersion: "1.0.0", DeadlineUnixMs: now.Add(time.Minute).UnixMilli(), Starts: starts}
	}
	d := DecideLaunch(State{Format: 1, Current: cur, Previous: &prev, Pending: pending(0)}, self, now, existsAll)
	if d.Exec != cur.Path || d.State.Pending == nil || d.State.Pending.Starts != 1 {
		t.Fatalf("pending 1.1.0 must count starts of current v1.1.0: %+v", d)
	}
	d = DecideLaunch(State{Format: 1, Current: cur, Previous: &prev, Pending: pending(MaxStarts)}, self, now, existsAll)
	if d.Exec != "" || d.State.Pending != nil || d.State.Report == nil || d.State.Report.Reason != "crash_loop" {
		t.Fatalf("crash loop of a differently spelled pending: %+v report %+v", d, d.State.Report)
	}
	if !d.State.IsBlocked("1.1.0", now) || !d.State.IsBlocked("v1.1.0", now) {
		t.Fatalf("both spellings must be blocked: %+v", d.State.Blocked)
	}
}

// ---- no aliasing of the caller's state ----

func TestDecideLaunchDoesNotModifyItsInput(t *testing.T) {
	self := Binary{Version: "v1.0.0", Path: "/usr/bin/cloudme-test-agent"}
	build := func(starts int) State {
		return State{
			Format:   1,
			Current:  &Binary{Version: "v2.0.0", Path: "/bin/cloudme-test-agent-v2.0.0"},
			Previous: &Binary{Version: "v1.5.0", Path: "/bin/cloudme-test-agent-v1.5.0"},
			Pending: &Pending{Version: "v2.0.0", FromVersion: "v1.5.0", SHA256: "ab", URL: "https://x/y",
				DeadlineUnixMs: now.Add(time.Minute).UnixMilli(), Starts: starts},
			Report: &proto.UpgradeReport{FromVersion: "v1.4.0", ToVersion: "v1.5.0", Outcome: proto.UpgradeFailed, Reason: "bad_signature", AtUnixMs: 1},
			Blocked: []Blocked{
				{Version: "v9.0.0", UntilUnixMs: now.Add(-time.Hour).UnixMilli()}, // expired: Block drops it
				{Version: "v8.0.0", UntilUnixMs: now.Add(time.Hour).UnixMilli()},
			},
		}
	}
	for name, starts := range map[string]int{"first start": 0, "rollback": MaxStarts} {
		in, want := build(starts), build(starts)
		d := DecideLaunch(in, self, now, existsAll)
		if !reflect.DeepEqual(in, want) {
			t.Errorf("%s: DecideLaunch modified its input:\n got %+v\nwant %+v", name, in, want)
		}
		// The result must not share memory with the input either.
		if d.State.Pending != nil && d.State.Pending == in.Pending {
			t.Errorf("%s: result shares Pending with the input", name)
		}
		if d.State.Current != nil && d.State.Current == in.Current {
			t.Errorf("%s: result shares Current with the input", name)
		}
		if len(d.State.Blocked) > 0 && &d.State.Blocked[0] == &in.Blocked[0] {
			t.Errorf("%s: result shares the Blocked array with the input", name)
		}
	}
}

func TestBlockDoesNotScribbleOnASharedSlice(t *testing.T) {
	s := State{Blocked: []Blocked{
		{Version: "v1.0.0", UntilUnixMs: now.Add(-time.Hour).UnixMilli()}, // expired: dropped by the next Block
		{Version: "v2.0.0", UntilUnixMs: now.Add(time.Hour).UnixMilli()},
	}}
	want := slices.Clone(s.Blocked)
	other := s // a copy that shares the backing array
	other.Block("v3.0.0", now, time.Hour)
	if !slices.Equal(s.Blocked, want) {
		t.Fatalf("Block on a copy changed the original's entries: %+v, want %+v", s.Blocked, want)
	}
	if len(other.Blocked) != 2 || !other.IsBlocked("v2.0.0", now) || !other.IsBlocked("v3.0.0", now) {
		t.Fatalf("copy after Block: %+v", other.Blocked)
	}
}

func TestReanchorDoesNotScribbleOnASharedSlice(t *testing.T) {
	var s State
	s.Block("v2.0.0", boot, time.Hour)
	want := slices.Clone(s.Blocked)
	other := s
	if !other.Reanchor(now) {
		t.Fatal("Reanchor changed nothing")
	}
	if !slices.Equal(s.Blocked, want) {
		t.Fatalf("Reanchor on a copy changed the original's entries: %+v, want %+v", s.Blocked, want)
	}
}

// ---- blocks recorded while the wall clock is implausible ----

func TestBlockWithImplausibleClock(t *testing.T) {
	var s State
	s.Block("v2.0.0", boot, RolledBackBlock)
	if len(s.Blocked) != 1 || s.Blocked[0].UntilUnixMs != 0 || s.Blocked[0].ForMs != RolledBackBlock.Milliseconds() {
		t.Fatalf("an implausible clock must record an unanchored entry: %+v", s.Blocked)
	}
	later := time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)
	if !s.IsBlocked("v2.0.0", boot) || !s.IsBlocked("v2.0.0", later) || !s.IsBlocked("2.0.0", later) {
		t.Fatal("an unanchored block must hold at any clock until it is re-anchored")
	}
	// Expired-entry cleanup at a plausible time never drops it.
	s.Block("v3.0.0", now, time.Minute)
	s.Block("v4.0.0", later, time.Minute)
	if !s.IsBlocked("v2.0.0", later.Add(time.Hour)) {
		t.Fatalf("cleanup dropped the unanchored entry: %+v", s.Blocked)
	}
	if s.IsBlocked("v3.0.0", later) {
		t.Fatalf("v3.0.0 should have expired and been dropped: %+v", s.Blocked)
	}
	if len(s.Blocked) != 2 {
		t.Fatalf("want the unanchored entry and v4.0.0: %+v", s.Blocked)
	}
}

func TestReanchor(t *testing.T) {
	var s State
	s.Block("v2.0.0", boot, RolledBackBlock)
	s.Block("v3.0.0", now, 2*time.Hour) // already anchored

	if s.Reanchor(boot) {
		t.Fatal("Reanchor with an implausible clock must change nothing")
	}
	if s.Blocked[0].UntilUnixMs != 0 || s.Blocked[0].ForMs == 0 {
		t.Fatalf("entry changed: %+v", s.Blocked)
	}

	at := now.Add(3 * time.Hour)
	if !s.Reanchor(at) {
		t.Fatal("Reanchor reported no change")
	}
	if !s.IsBlocked("v2.0.0", at.Add(23*time.Hour)) || s.IsBlocked("v2.0.0", at.Add(25*time.Hour)) {
		t.Fatalf("v2.0.0 must be blocked for 24 h from the re-anchor time: %+v", s.Blocked)
	}
	for _, b := range s.Blocked {
		if b.ForMs != 0 {
			t.Fatalf("ForMs not cleared: %+v", s.Blocked)
		}
	}
	// The entry that was already anchored keeps its own deadline.
	if !s.IsBlocked("v3.0.0", now.Add(time.Hour)) || s.IsBlocked("v3.0.0", now.Add(3*time.Hour)) {
		t.Fatalf("anchored entry changed: %+v", s.Blocked)
	}
	if s.Reanchor(at.Add(time.Hour)) {
		t.Fatal("a second Reanchor must report no change")
	}
	var empty State
	if empty.Reanchor(now) {
		t.Fatal("Reanchor of an empty state reported a change")
	}
}

func TestUnanchoredBlockKeepsTheLongerProtection(t *testing.T) {
	var s State
	s.Block("v2.0.0", boot, RolledBackBlock)
	s.Block("v2.0.0", boot, time.Hour)
	if len(s.Blocked) != 1 || s.Blocked[0].ForMs != RolledBackBlock.Milliseconds() {
		t.Fatalf("a shorter block shortened the protection: %+v", s.Blocked)
	}
	var t2 State
	t2.Block("v2.0.0", boot, time.Hour)
	t2.Block("2.0.0", boot, RolledBackBlock)
	if len(t2.Blocked) != 1 || t2.Blocked[0].ForMs != RolledBackBlock.Milliseconds() {
		t.Fatalf("a longer block did not extend the protection: %+v", t2.Blocked)
	}
}

func TestBlockMixingAnchoredAndUnanchored(t *testing.T) {
	// A version that is already blocked with a trusted deadline and is blocked
	// again while the clock is implausible, and the other way round, keeps both
	// protections: it holds until re-anchored and then for the longer of the two.
	var a State
	a.Block("v2.0.0", now, time.Hour)
	a.Block("v2.0.0", boot, RolledBackBlock)
	later := now.Add(2 * time.Hour) // the first deadline has passed
	if !a.IsBlocked("v2.0.0", later) {
		t.Fatalf("pending re-anchor must keep the version blocked: %+v", a.Blocked)
	}
	a.Reanchor(later)
	if !a.IsBlocked("v2.0.0", later.Add(23*time.Hour)) || a.IsBlocked("v2.0.0", later.Add(25*time.Hour)) {
		t.Fatalf("after re-anchor: %+v", a.Blocked)
	}

	var b State
	b.Block("v2.0.0", boot, RolledBackBlock)
	b.Block("v2.0.0", now, time.Hour)
	if !b.IsBlocked("v2.0.0", later) {
		t.Fatalf("unanchored entry lost when a trusted block was added: %+v", b.Blocked)
	}
	b.Reanchor(later)
	if !b.IsBlocked("v2.0.0", later.Add(23*time.Hour)) || b.IsBlocked("v2.0.0", later.Add(25*time.Hour)) {
		t.Fatalf("after re-anchor: %+v", b.Blocked)
	}
}

func TestUnanchoredBlockSurvivesSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	var s State
	s.Format = 1
	s.Block("v2.0.0", boot, RolledBackBlock)
	if err := SaveState(dir, s); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, StateFile))
	if !strings.Contains(string(raw), `"for_ms"`) {
		t.Fatalf("for_ms not written: %s", raw)
	}
	got, err := LoadState(dir)
	if err != nil || !reflect.DeepEqual(got.Blocked, s.Blocked) {
		t.Fatalf("round trip: %+v %v, want %+v", got.Blocked, err, s.Blocked)
	}
	if !got.IsBlocked("v2.0.0", time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("unanchored block lost across a restart")
	}
	// An anchored entry does not write the key at all, so older readers see the
	// same bytes as before.
	var anchored State
	anchored.Format = 1
	anchored.Block("v2.0.0", now, time.Hour)
	if err := SaveState(dir, anchored); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(filepath.Join(dir, StateFile))
	if strings.Contains(string(raw), "for_ms") {
		t.Fatalf("anchored entry wrote for_ms: %s", raw)
	}
}

func TestRollbackAtBootBlocksAcrossTheClockSync(t *testing.T) {
	self := Binary{Version: "v1.0.0", Path: "/usr/bin/cloudme-test-agent"}
	v2 := &Binary{Version: "v2.0.0", Path: "/bin/cloudme-test-agent-v2.0.0"}
	v15 := &Binary{Version: "v1.5.0", Path: "/bin/cloudme-test-agent-v1.5.0"}
	crashing := &Pending{Version: "v2.0.0", FromVersion: "v1.5.0", DeadlineUnixMs: now.Add(time.Minute).UnixMilli(), Starts: MaxStarts}
	d := DecideLaunch(State{Format: 1, Current: v2, Previous: v15, Pending: crashing}, self, boot, existsAll)
	if d.Exec != v15.Path || d.State.Report == nil || d.State.Report.Reason != "crash_loop" {
		t.Fatalf("crash loop at boot: %+v", d)
	}
	st := d.State
	// The clock syncs hours later and the Upgrader re-anchors the block.
	synced := now.Add(5 * time.Hour)
	if !st.IsBlocked("v2.0.0", synced) {
		t.Fatal("the rolled-back version is not blocked after the clock synced")
	}
	st.Reanchor(synced)
	if !st.IsBlocked("v2.0.0", synced.Add(23*time.Hour)) || st.IsBlocked("v2.0.0", synced.Add(25*time.Hour)) {
		t.Fatalf("block must run 24 h from the sync: %+v", st.Blocked)
	}
}

// ---- Prune ----

func TestPruneKeepsReferencedBinariesThroughASymlinkedDir(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal("cannot create symlinks (every Linux file system the tests use can):", err)
	}
	cur := filepath.Join(real, BinaryPrefix+"v2.0.0")
	junk := filepath.Join(real, BinaryPrefix+"v0.9.0")
	for _, p := range []string{cur, junk} {
		_ = os.WriteFile(p, []byte("x"), 0o755)
	}
	// The state names the binary through the symlink, the launcher scans the real directory.
	s := State{Format: 1, Current: &Binary{Version: "v2.0.0", Path: filepath.Join(link, BinaryPrefix+"v2.0.0")}}
	Prune(real, s)
	if !exists(cur) {
		t.Fatal("Prune deleted the current binary because its path was spelled differently")
	}
	if exists(junk) {
		t.Fatal("Prune kept an unreferenced binary")
	}
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
