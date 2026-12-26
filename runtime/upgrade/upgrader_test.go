package upgrade

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

// gate holds one download in flight: the handler sends the first half of the
// file, signals started, and sends the rest only after release.
type gate struct {
	started     chan struct{}
	release     chan struct{}
	startOnce   sync.Once
	releaseOnce sync.Once
}

func (g *gate) open() { g.releaseOnce.Do(func() { close(g.release) }) }

type dlServer struct {
	*httptest.Server
	mu        sync.Mutex
	files     map[string][]byte
	hits      map[string]int
	gates     map[string]*gate
	redirects map[string]string
}

func newDL(t *testing.T) *dlServer { return newDLWith(t, httptest.NewTLSServer) }

// newDLWith serves the download handler through start, which must return a
// started server (guard_test.go uses it for a certificate with a DNS name only
// and for a listener on ::1).
func newDLWith(t *testing.T, start func(http.Handler) *httptest.Server) *dlServer {
	d := &dlServer{files: map[string][]byte{}, hits: map[string]int{}, gates: map[string]*gate{}, redirects: map[string]string{}}
	d.Server = start(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		d.hits[r.URL.Path]++
		b, ok := d.files[r.URL.Path]
		g := d.gates[r.URL.Path]
		target, redirect := d.redirects[r.URL.Path]
		d.mu.Unlock()
		if redirect {
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		if g == nil {
			_, _ = w.Write(b)
			return
		}
		half := len(b) / 2
		_, _ = w.Write(b[:half])
		w.(http.Flusher).Flush()
		g.startOnce.Do(func() { close(g.started) })
		select {
		case <-g.release:
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write(b[half:])
	}))
	t.Cleanup(d.Close)
	return d
}

func (d *dlServer) put(path string, b []byte) { d.mu.Lock(); d.files[path] = b; d.mu.Unlock() }
func (d *dlServer) count(path string) int     { d.mu.Lock(); defer d.mu.Unlock(); return d.hits[path] }

// redirect makes path answer 302 to target (absolute or relative).
func (d *dlServer) redirect(path, target string) {
	d.mu.Lock()
	d.redirects[path] = target
	d.mu.Unlock()
}

// gate makes the download of path stall half way until the gate is opened. The
// gate is opened again on cleanup (before the server is closed) so a failing
// test never hangs.
func (d *dlServer) gate(t *testing.T, path string) *gate {
	g := &gate{started: make(chan struct{}), release: make(chan struct{})}
	d.mu.Lock()
	d.gates[path] = g
	d.mu.Unlock()
	t.Cleanup(g.open)
	return g
}

// fakeRun treats the file content as the version the binary would print.
func fakeRun(_ context.Context, p string) (string, error) {
	b, err := os.ReadFile(p)
	return strings.TrimSpace(string(b)), err
}

type fixture struct {
	dl   *dlServer
	pub  ed25519.PublicKey
	priv ed25519.PrivateKey
	bin  string
	self Binary
	now  time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	selfPath := filepath.Join(root, "pkg", "cloudme-test-agent")
	if err := os.MkdirAll(filepath.Dir(selfPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(selfPath, []byte("v1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &fixture{dl: newDL(t), pub: pub, priv: priv, bin: filepath.Join(root, "bin"),
		self: Binary{Version: "v1.0.0", Path: selfPath}, now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
}

func (f *fixture) options(self Binary, channel string) Options {
	return Options{BinDir: f.bin, Self: self, Platform: proto.PlatformLinux, Arch: proto.ArchAMD64,
		Key: f.pub, Channel: channel, HTTP: f.dl.Client(), AllowedOrigin: f.dl.URL,
		PinFile: filepath.Join(filepath.Dir(f.bin), "pin"),
		Now:     func() time.Time { return f.now }, Log: discard, RunVersion: fakeRun}
}

func (f *fixture) upgrader(self Binary) *Upgrader { return f.upgraderOn(self, proto.ChannelStable) }

func (f *fixture) upgraderOn(self Binary, channel string) *Upgrader {
	return New(f.options(self, channel))
}

// sign signs up for the fixture's platform and arch with the release key.
func (f *fixture) sign(t *testing.T, up proto.Upgrade) proto.Upgrade {
	t.Helper()
	sig, err := proto.SignUpgrade(f.priv, up, proto.PlatformLinux, proto.ArchAMD64)
	if err != nil {
		t.Fatal(err)
	}
	up.Signature = sig
	return up
}

// offer publishes content at /dl/<name> and returns a signed stable upgrade for it.
func (f *fixture) offer(t *testing.T, ver string, content []byte, name string) proto.Upgrade {
	return f.offerOn(t, proto.ChannelStable, ver, content, name)
}

func (f *fixture) offerOn(t *testing.T, channel, ver string, content []byte, name string) proto.Upgrade {
	t.Helper()
	f.dl.put("/dl/"+name, content)
	sum := sha256.Sum256(content)
	return f.sign(t, proto.Upgrade{Version: ver, Channel: channel, URL: f.dl.URL + "/dl/" + name,
		SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))})
}

// installed applies up with an Upgrader running as self and returns the state.
func (f *fixture) installed(t *testing.T, self Binary, up proto.Upgrade) State {
	t.Helper()
	restart, err := f.upgrader(self).Apply(context.Background(), up)
	if err != nil || !restart {
		t.Fatalf("install %s: %v %v", up.Version, restart, err)
	}
	st, err := LoadState(f.bin)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func urlPath(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Path
}

// strays lists the files in the bin directory that a finished Apply must not
// leave behind: partial downloads and binaries the state does not reference.
func strays(t *testing.T, bin string, st State) []string {
	t.Helper()
	keep := map[string]bool{}
	for _, b := range []*Binary{st.Current, st.Previous} {
		if b != nil {
			keep[filepath.Base(b.Path)] = true
		}
	}
	entries, _ := os.ReadDir(bin)
	var out []string
	for _, e := range entries {
		n := e.Name()
		if (strings.HasPrefix(n, ".download-") || strings.HasPrefix(n, BinaryPrefix)) && !keep[n] {
			out = append(out, n)
		}
	}
	return out
}

// within runs fn and fails the test if it does not return in d.
func within(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s did not return within %v", what, d)
	}
}

func waitFor(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

type applyResult struct {
	restart bool
	err     error
}

func applyAsync(u *Upgrader, ctx context.Context, up proto.Upgrade) <-chan applyResult {
	ch := make(chan applyResult, 1)
	go func() { r, err := u.Apply(ctx, up); ch <- applyResult{r, err} }()
	return ch
}

func result(t *testing.T, ch <-chan applyResult) applyResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for Apply")
		return applyResult{}
	}
}

func TestDefaultRunVersionExecutes(t *testing.T) {
	p := filepath.Join(t.TempDir(), "fake-agent")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n[ \"$1\" = version ] && echo v2.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := runVersion(context.Background(), p)
	if err != nil || got != "v2.0.0" {
		t.Fatalf("runVersion = %q, %v", got, err)
	}
	if _, err := runVersion(context.Background(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("a missing binary must be an error")
	}
}

func TestApplyInstalls(t *testing.T) {
	f := newFixture(t)
	up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
	u := f.upgrader(f.self)
	restart, err := u.Apply(context.Background(), up)
	if err != nil || !restart {
		t.Fatalf("apply: %v %v", restart, err)
	}
	st, _ := LoadState(f.bin)
	want := filepath.Join(f.bin, BinaryPrefix+"v2.0.0")
	if st.Current == nil || st.Current.Path != want || st.Previous == nil || st.Previous.Path != f.self.Path ||
		st.Pending == nil || st.Pending.Version != "v2.0.0" {
		t.Fatalf("state = %+v", st)
	}
	if p := st.Pending; p.FromVersion != "v1.0.0" || p.SHA256 != up.SHA256 || p.URL != up.URL || p.Starts != 0 ||
		p.DeadlineUnixMs != f.now.Add(launchDeadline).UnixMilli() {
		t.Fatalf("pending = %+v", p)
	}
	if st.Report != nil || u.Report() != nil {
		t.Fatalf("a successful install carries no report: %+v", st.Report)
	}
	if fi, err := os.Stat(want); err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("binary: %v %v", fi, err)
	}
	if s := strays(t, f.bin, st); len(s) != 0 {
		t.Fatalf("leftover files: %v", s)
	}
}

// A beta node takes both channels (the center offers it the newer of beta and
// stable); a stable node takes stable only.
func TestBetaNodeAcceptsBothChannels(t *testing.T) {
	for _, ch := range []string{proto.ChannelStable, proto.ChannelBeta} {
		f := newFixture(t)
		restart, err := f.upgraderOn(f.self, proto.ChannelBeta).Apply(context.Background(),
			f.offerOn(t, ch, "v2.0.0", []byte("v2.0.0"), "a"))
		if err != nil || !restart {
			t.Fatalf("beta node, %s upgrade: %v %v", ch, restart, err)
		}
	}
}

func TestApplyIgnoresOlderOrEqual(t *testing.T) {
	for _, ver := range []string{"v1.0.0", "1.0.0", "v0.9.0", "v1.0.0-rc.1"} {
		f := newFixture(t)
		u := f.upgrader(f.self)
		up := f.offer(t, ver, []byte(ver), "same")
		if restart, err := u.Apply(context.Background(), up); restart || err != nil {
			t.Fatalf("%s: %v %v", ver, restart, err)
		}
		if f.dl.count("/dl/same") != 0 {
			t.Fatalf("%s: downloaded a version that is not newer", ver)
		}
		if u.Report() != nil {
			t.Fatalf("%s: a version that is not newer is ignored without a report", ver)
		}
	}
}

func TestApplyRefusesInvalidFramesWithoutBlocking(t *testing.T) {
	f := newFixture(t)
	u := f.upgrader(f.self)
	bad := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
	bad.Channel = "nightly"
	for name, up := range map[string]proto.Upgrade{
		"channel": bad,
		"empty hostname": func() proto.Upgrade {
			b := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
			b.URL = "https://:443/dl/a"
			return b
		}(),
		"version":          {Version: "banana", Channel: proto.ChannelStable},
		"rollback version": {Version: "banana", Rollback: true},
	} {
		restart, err := u.Apply(context.Background(), up)
		if restart || err == nil {
			t.Errorf("%s: restart=%v err=%v", name, restart, err)
		}
	}
	if u.Report() != nil || f.dl.count("/dl/a") != 0 {
		t.Fatal("an invalid frame must not be reported or downloaded")
	}
	if st, _ := LoadState(f.bin); st.IsBlocked("v2.0.0", f.now) {
		t.Fatal("an invalid frame must not block the version")
	}
}

func TestApplyFailures(t *testing.T) {
	type failCase struct {
		reason string
		hits   int // downloads of the offered URL the first Apply makes
		mk     func(f *fixture, t *testing.T) (proto.Upgrade, *Upgrader)
	}
	cases := map[string]failCase{
		"sha256_mismatch": {"sha256_mismatch", 1, func(f *fixture, t *testing.T) (proto.Upgrade, *Upgrader) {
			up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
			f.dl.put("/dl/a", []byte("v2.0.X"))
			return up, f.upgrader(f.self)
		}},
		"size_mismatch": {"size_mismatch", 1, func(f *fixture, t *testing.T) (proto.Upgrade, *Upgrader) {
			up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
			f.dl.put("/dl/a", []byte("v2.0"))
			return up, f.upgrader(f.self)
		}},
		"size_mismatch_longer": {"size_mismatch", 1, func(f *fixture, t *testing.T) (proto.Upgrade, *Upgrader) {
			up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
			f.dl.put("/dl/a", []byte("v2.0.0-and-more"))
			return up, f.upgrader(f.self)
		}},
		"version_mismatch": {"version_mismatch", 1, func(f *fixture, t *testing.T) (proto.Upgrade, *Upgrader) {
			return f.offer(t, "v2.0.0", []byte("v9.9.9"), "a"), f.upgrader(f.self)
		}},
		"download_failed": {"download_failed", 1, func(f *fixture, t *testing.T) (proto.Upgrade, *Upgrader) {
			up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
			up.URL = f.dl.URL + "/dl/missing"
			return up, f.upgrader(f.self)
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			up, u := c.mk(f, t)
			path := urlPath(t, up.URL)
			restart, err := u.Apply(context.Background(), up)
			if restart || err == nil {
				t.Fatalf("restart=%v err=%v", restart, err)
			}
			r := u.Report()
			if r == nil || r.Outcome != proto.UpgradeFailed || r.Reason != c.reason || r.ToVersion != "v2.0.0" ||
				r.FromVersion != "v1.0.0" || r.AtUnixMs != f.now.UnixMilli() {
				t.Fatalf("report = %+v", r)
			}
			st, _ := LoadState(f.bin)
			if st.Current != nil || st.Previous != nil || st.Pending != nil {
				t.Fatalf("failed upgrade changed the binaries: %+v", st)
			}
			if s := strays(t, f.bin, st); len(s) != 0 {
				t.Fatalf("leftover files: %v", s)
			}
			if got := f.dl.count(path); got != c.hits {
				t.Fatalf("%d downloads of %s, want %d", got, path, c.hits)
			}
			if !st.IsBlockedFrom("v2.0.0", up.URL, f.now.Add(59*time.Minute)) || st.IsBlockedFrom("v2.0.0", up.URL, f.now.Add(61*time.Minute)) {
				t.Fatalf("failed version must be blocked from its URL for one hour: %+v", st.Blocked)
			}
			if st.IsBlocked("v2.0.0", f.now) {
				t.Fatalf("a failed download blocks the version from that URL only: %+v", st.Blocked)
			}
			// Within the hour the version is ignored quietly: same upgrader, and a
			// fresh one as after a restart. No new download, no new report.
			f.now = f.now.Add(10 * time.Minute)
			for _, again := range []*Upgrader{u, f.upgrader(f.self)} {
				if restart, err := again.Apply(context.Background(), up); restart || err != nil {
					t.Fatalf("blocked version: restart=%v err=%v", restart, err)
				}
			}
			if got := f.dl.count(path); got != c.hits {
				t.Fatalf("blocked version downloaded again: %d downloads of %s, want %d", got, path, c.hits)
			}
			if r2 := u.Report(); r2 == nil || *r2 != *r {
				t.Fatalf("a blocked retry rewrote the report: %+v", r2)
			}
		})
	}
}

func TestConfirmExpireAndRollbackFrame(t *testing.T) {
	f := newFixture(t)
	if _, err := f.upgrader(f.self).Apply(context.Background(), f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")); err != nil {
		t.Fatal(err)
	}
	st, _ := LoadState(f.bin)
	v2 := *st.Current
	u2 := f.upgrader(v2) // the new binary after the launcher exec'd it
	if !u2.PendingForSelf() || f.upgrader(f.self).PendingForSelf() {
		t.Fatal("PendingForSelf wrong")
	}
	if err := u2.Confirm(); err != nil {
		t.Fatal(err)
	}
	pin, _ := os.ReadFile(filepath.Join(filepath.Dir(f.bin), "pin"))
	if !strings.Contains(string(pin), "VERSION=v2.0.0\n") || !strings.Contains(string(pin), "URL="+f.dl.URL+"/dl/a\n") ||
		!strings.Contains(string(pin), "SHA256="+st.Pending.SHA256+"\n") {
		t.Fatalf("pin = %q", pin)
	}
	if u2.PendingForSelf() {
		t.Fatal("still pending after Confirm")
	}
	if restart, _ := u2.Apply(context.Background(), proto.Upgrade{Version: "v0.5.0", Rollback: true}); restart {
		t.Fatal("rollback to a version that is not kept")
	}
	restart, err := u2.Apply(context.Background(), proto.Upgrade{Version: "v1.0.0", Rollback: true})
	if err != nil || !restart {
		t.Fatalf("rollback frame: %v %v", restart, err)
	}
	st, _ = LoadState(f.bin)
	if st.Current == nil || st.Current.Path != f.self.Path || st.Report == nil || st.Report.Reason != "requested" ||
		st.Report.Outcome != proto.UpgradeRolledBack || st.Report.ToVersion != "v2.0.0" || st.Report.FromVersion != "v1.0.0" {
		t.Fatalf("after rollback: %+v", st)
	}
	if !st.IsBlocked("v2.0.0", f.now.Add(23*time.Hour)) || st.IsBlocked("v2.0.0", f.now.Add(25*time.Hour)) {
		t.Fatalf("rolled-back version must be blocked for 24 hours: %+v", st.Blocked)
	}
	if _, err := os.Stat(v2.Path); err == nil {
		t.Fatal("rolled-back binary not pruned")
	}
	// The gateway pushes upgrades after every welcome: the rolled-back version
	// must not be installed again right away.
	hits := f.dl.count("/dl/a")
	if restart, _ := f.upgrader(f.self).Apply(context.Background(), f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")); restart ||
		f.dl.count("/dl/a") != hits {
		t.Fatal("rolled-back version installed again")
	}
}

func TestPinFileIsOptional(t *testing.T) {
	f := newFixture(t)
	st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
	o := f.options(*st.Current, proto.ChannelStable)
	o.PinFile = ""
	if err := New(o).Confirm(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(f.bin), "pin")); err == nil {
		t.Fatal("pin file written although no path was given")
	}
	if st, _ := LoadState(f.bin); st.Pending != nil {
		t.Fatal("Confirm without a pin file must still confirm")
	}
}

// In OpenWrt /tmp mode the init script reads the pin file on boot and starts
// (downloading it first) the version it names; with no pin file it downloads
// the build stable.txt names, and there is no package binary to fall back to. A
// rollback of the Upgrader (a rollback frame, Expire) therefore removes the pin
// file only when it names the version being rolled back. Expire rolls back an
// UNCONFIRMED version, so an existing pin names the good version that becomes
// current again and must stay untouched. A missing or unparsable pin file is
// left alone; files beside it stay.
func TestRollbacksTouchThePinFileOnlyWhenItNamesTheRolledBackVersion(t *testing.T) {
	ctx := context.Background()
	pinOf := func(f *fixture) string { return filepath.Join(filepath.Dir(f.bin), "pin") }
	other := func(t *testing.T, f *fixture) string {
		p := filepath.Join(filepath.Dir(f.bin), "pin.other")
		if err := os.WriteFile(p, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// confirmedV2 installs and confirms v2.0.0 (Confirm writes the pin) and
	// returns the upgrader running as v2.0.0.
	confirmedV2 := func(t *testing.T) (*fixture, *Upgrader) {
		f := newFixture(t)
		st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
		u2 := f.upgrader(*st.Current)
		if err := u2.Confirm(); err != nil {
			t.Fatal(err)
		}
		if !fileExists(pinOf(f)) {
			t.Fatal("Confirm wrote no pin file")
		}
		return f, u2
	}
	readPin := func(t *testing.T, f *fixture) []byte {
		t.Helper()
		b, err := os.ReadFile(pinOf(f))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	t.Run("rollback frame removes the pin of the rolled-back version", func(t *testing.T) {
		f, u2 := confirmedV2(t)
		keep := other(t, f)
		if restart, err := u2.Apply(ctx, proto.Upgrade{Version: "v1.0.0", Rollback: true}); err != nil || !restart {
			t.Fatalf("rollback frame: %v %v", restart, err)
		}
		if fileExists(pinOf(f)) {
			t.Fatal("the pin file still names the rolled-back version")
		}
		if !fileExists(keep) {
			t.Fatal("a file beside the pin file was removed")
		}
	})
	t.Run("rollback frame removes a differently spelled pin", func(t *testing.T) {
		f, u2 := confirmedV2(t)
		if err := os.WriteFile(pinOf(f), []byte("VERSION=2.0.0\nSHA256=x\nURL=y\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if restart, err := u2.Apply(ctx, proto.Upgrade{Version: "v1.0.0", Rollback: true}); err != nil || !restart {
			t.Fatalf("rollback frame: %v %v", restart, err)
		}
		if fileExists(pinOf(f)) {
			t.Fatal("2.0.0 and v2.0.0 are the same version: the pin must go")
		}
	})
	t.Run("rollback frame keeps a pin that names another version", func(t *testing.T) {
		f, u2 := confirmedV2(t)
		pin := []byte("VERSION=v1.0.0\nSHA256=x\nURL=y\n")
		if err := os.WriteFile(pinOf(f), pin, 0o644); err != nil {
			t.Fatal(err)
		}
		if restart, err := u2.Apply(ctx, proto.Upgrade{Version: "v1.0.0", Rollback: true}); err != nil || !restart {
			t.Fatalf("rollback frame: %v %v", restart, err)
		}
		if !bytes.Equal(readPin(t, f), pin) {
			t.Fatal("a pin that does not name the rolled-back version was changed")
		}
	})
	t.Run("ignored rollback frame keeps the pin", func(t *testing.T) {
		f, u2 := confirmedV2(t)
		before := readPin(t, f)
		if restart, _ := u2.Apply(ctx, proto.Upgrade{Version: "v0.5.0", Rollback: true}); restart {
			t.Fatal("rollback to a version that is not kept")
		}
		if !bytes.Equal(readPin(t, f), before) {
			t.Fatal("an ignored rollback frame touched the pin file")
		}
	})
	t.Run("expire keeps the pin of the confirmed version", func(t *testing.T) {
		f := newFixture(t)
		st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
		// v2.0.0 never reached welcome: the pin names the version confirmed
		// before, the one Expire goes back to.
		pin := []byte("VERSION=v1.0.0\nSHA256=aa\nURL=https://x/dl/v1\n")
		if err := os.WriteFile(pinOf(f), pin, 0o644); err != nil {
			t.Fatal(err)
		}
		keep := other(t, f)
		if restart, err := f.upgrader(*st.Current).Expire(); err != nil || !restart {
			t.Fatalf("expire: %v %v", restart, err)
		}
		if !bytes.Equal(readPin(t, f), pin) {
			t.Fatal("Expire changed the pin of the good version it rolled back to")
		}
		if !fileExists(keep) {
			t.Fatal("a file beside the pin file was removed")
		}
	})
	t.Run("expire removes a pin that names the rolled-back version", func(t *testing.T) {
		f := newFixture(t)
		st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
		if err := os.WriteFile(pinOf(f), []byte("VERSION=v2.0.0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if restart, err := f.upgrader(*st.Current).Expire(); err != nil || !restart {
			t.Fatalf("expire: %v %v", restart, err)
		}
		if fileExists(pinOf(f)) {
			t.Fatal("the pin file survived Expire although it names the rolled-back version")
		}
	})
	t.Run("an unparsable pin file is left alone", func(t *testing.T) {
		for name, content := range map[string]string{
			"empty":      "",
			"no version": "SHA256=aa\nURL=https://x/dl/v2\n",
			"empty name": "VERSION=\n",
			"garbage":    "\x00\x01 not a pin file",
		} {
			f := newFixture(t)
			st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
			if err := os.WriteFile(pinOf(f), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			if restart, err := f.upgrader(*st.Current).Expire(); err != nil || !restart {
				t.Fatalf("%s: expire: %v %v", name, restart, err)
			}
			if got := readPin(t, f); string(got) != content {
				t.Fatalf("%s: the pin file was changed to %q", name, got)
			}
		}
	})
	t.Run("no pin file", func(t *testing.T) {
		f := newFixture(t)
		st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
		if restart, err := f.upgrader(*st.Current).Expire(); err != nil || !restart {
			t.Fatalf("expire without a pin file: %v %v", restart, err)
		}
		f2 := newFixture(t)
		st = f2.installed(t, f2.self, f2.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
		o := f2.options(*st.Current, proto.ChannelStable)
		o.PinFile = ""
		if restart, err := New(o).Apply(ctx, proto.Upgrade{Version: "v1.0.0", Rollback: true}); err != nil || !restart {
			t.Fatalf("rollback frame without a pin path: %v %v", restart, err)
		}
	})
}

func TestRollbackFrameIgnoredCases(t *testing.T) {
	ctx := context.Background()
	t.Run("nothing kept", func(t *testing.T) {
		f := newFixture(t)
		if restart, err := f.upgrader(f.self).Apply(ctx, proto.Upgrade{Version: "v0.9.0", Rollback: true}); restart || err != nil {
			t.Fatalf("restart=%v err=%v", restart, err)
		}
		if st, _ := LoadState(f.bin); st.Report != nil || len(st.Blocked) != 0 {
			t.Fatalf("an ignored rollback changed the state: %+v", st)
		}
	})
	t.Run("kept binary is gone", func(t *testing.T) {
		f := newFixture(t)
		st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
		if err := os.Remove(f.self.Path); err != nil {
			t.Fatal(err)
		}
		before, _ := os.ReadFile(filepath.Join(f.bin, StateFile))
		if restart, err := f.upgrader(*st.Current).Apply(ctx, proto.Upgrade{Version: "v1.0.0", Rollback: true}); restart || err != nil {
			t.Fatalf("restart=%v err=%v", restart, err)
		}
		after, _ := os.ReadFile(filepath.Join(f.bin, StateFile))
		if string(before) != string(after) {
			t.Fatal("an ignored rollback changed the state file")
		}
	})
	t.Run("another version", func(t *testing.T) {
		f := newFixture(t)
		st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
		if restart, err := f.upgrader(*st.Current).Apply(ctx, proto.Upgrade{Version: "v1.5.0", Rollback: true}); restart || err != nil {
			t.Fatalf("restart=%v err=%v", restart, err)
		}
	})
}

func TestExpireRollsBack(t *testing.T) {
	f := newFixture(t)
	_, _ = f.upgrader(f.self).Apply(context.Background(), f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
	st, _ := LoadState(f.bin)
	u2 := f.upgrader(*st.Current)
	restart, err := u2.Expire()
	if err != nil || !restart {
		t.Fatalf("expire: %v %v", restart, err)
	}
	r := u2.Report()
	if r == nil || r.Outcome != proto.UpgradeRolledBack || r.Reason != "no_welcome" || r.ToVersion != "v2.0.0" || r.FromVersion != "v1.0.0" {
		t.Fatalf("report = %+v", r)
	}
	st, _ = LoadState(f.bin)
	if st.Pending != nil || st.Current == nil || st.Current.Path != f.self.Path ||
		!st.IsBlocked("v2.0.0", f.now.Add(23*time.Hour)) || st.IsBlocked("v2.0.0", f.now.Add(25*time.Hour)) {
		t.Fatalf("state after Expire: %+v", st)
	}
	if err := u2.ClearReport(r); err != nil || u2.Report() != nil {
		t.Fatal("ClearReport did not clear")
	}
	if restart, _ := f.upgrader(f.self).Expire(); restart {
		t.Fatal("Expire without a pending upgrade for self")
	}
}

func TestClearReportOnlyClearsTheSameReport(t *testing.T) {
	f := newFixture(t)
	u := f.upgrader(f.self)
	bad := f.offer(t, "v2.0.0", []byte("v9.9.9"), "a")
	_, _ = u.Apply(context.Background(), bad)
	first := u.Report()
	if first == nil {
		t.Fatal("no report")
	}
	f.now = f.now.Add(time.Minute)
	_, _ = u.Apply(context.Background(), f.offer(t, "v3.0.0", []byte("v9.9.9"), "b")) // a newer failure replaces it
	second := u.Report()
	if second == nil || *second == *first {
		t.Fatalf("second report = %+v", second)
	}
	if err := u.ClearReport(first); err != nil {
		t.Fatal(err)
	}
	if got := u.Report(); got == nil || *got != *second {
		t.Fatalf("ClearReport(old) removed the new report: %+v", got)
	}
	if err := u.ClearReport(nil); err != nil || u.Report() == nil {
		t.Fatal("ClearReport(nil) must be a no-op")
	}
	if err := u.ClearReport(second); err != nil || u.Report() != nil {
		t.Fatal("ClearReport(current) did not clear")
	}
}

func TestSuccessiveUpgradesKeepOnePrevious(t *testing.T) {
	f := newFixture(t)
	st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
	v2 := *st.Current
	if err := f.upgrader(v2).Confirm(); err != nil {
		t.Fatal(err)
	}
	st = f.installed(t, v2, f.offer(t, "v3.0.0", []byte("v3.0.0"), "b"))
	v3 := *st.Current
	if st.Previous == nil || st.Previous.Path != v2.Path || !fileExists(v2.Path) {
		t.Fatalf("v2 must be kept as the previous binary: %+v", st)
	}
	if err := f.upgrader(v3).Confirm(); err != nil {
		t.Fatal(err)
	}
	st = f.installed(t, v3, f.offer(t, "v4.0.0", []byte("v4.0.0"), "c"))
	if fileExists(v2.Path) || !fileExists(v3.Path) || !fileExists(st.Current.Path) || !fileExists(f.self.Path) {
		t.Fatalf("v2 must be pruned, v3 and v4 kept, the package binary never touched: %+v", st)
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// A newer version that is already installed and waits for its restart is not
// replaced by an older offer, and the same version is not downloaded twice.
func TestApplyIgnoresWhatIsAlreadyInstalled(t *testing.T) {
	f := newFixture(t)
	u := f.upgrader(f.self)
	v3 := f.offer(t, "v3.0.0", []byte("v3.0.0"), "c")
	v2 := f.offer(t, "v2.0.0", []byte("v2.0.0"), "b")
	if restart, err := u.Apply(context.Background(), v3); err != nil || !restart {
		t.Fatalf("v3: %v %v", restart, err)
	}
	for _, up := range []proto.Upgrade{v2, v3} {
		if restart, err := u.Apply(context.Background(), up); restart || err != nil {
			t.Fatalf("%s while v3 waits for its restart: %v %v", up.Version, restart, err)
		}
	}
	if f.dl.count("/dl/b") != 0 || f.dl.count("/dl/c") != 1 {
		t.Fatalf("downloads: v2=%d v3=%d", f.dl.count("/dl/b"), f.dl.count("/dl/c"))
	}
	if st, _ := LoadState(f.bin); st.Current == nil || st.Current.Version != "v3.0.0" || st.Previous == nil || st.Previous.Path != f.self.Path {
		t.Fatalf("state = %+v", st)
	}
}

// Versions are compared with version.Compare, so "2.0.0" and "v2.0.0" are the
// same version wherever the center, the binary and the state spell them
// differently.
func TestVersionSpellings(t *testing.T) {
	ctx := context.Background()
	runOutput := func(out string) func(context.Context, string) (string, error) {
		return func(context.Context, string) (string, error) { return out, nil }
	}
	t.Run("test run output", func(t *testing.T) {
		for _, c := range []struct{ offered, printed string }{
			{"2.0.0", "v2.0.0\n"}, {"v2.0.0", "2.0.0"}, {"v2.0.0", "  v2.0.0 \r\n"}, {"v2.0.0", "v2.0.0"},
		} {
			f := newFixture(t)
			o := f.options(f.self, proto.ChannelStable)
			o.RunVersion = runOutput(c.printed)
			restart, err := New(o).Apply(ctx, f.offer(t, c.offered, []byte("x"), "a"))
			if err != nil || !restart {
				t.Fatalf("offered %q, binary prints %q: %v %v", c.offered, c.printed, restart, err)
			}
		}
		f := newFixture(t)
		o := f.options(f.self, proto.ChannelStable)
		o.RunVersion = runOutput("v2.0.1\n")
		if restart, err := New(o).Apply(ctx, f.offer(t, "v2.0.0", []byte("x"), "a")); restart || err == nil {
			t.Fatalf("a binary printing another version must fail: %v %v", restart, err)
		}
		if r := New(o).Report(); r == nil || r.Reason != "version_mismatch" {
			t.Fatalf("report = %+v", r)
		}
	})
	t.Run("pending, confirm and expire", func(t *testing.T) {
		for _, c := range []struct{ offered, running string }{{"2.0.0", "v2.0.0"}, {"v2.0.0", "2.0.0"}} {
			f := newFixture(t)
			st := f.installed(t, f.self, f.offer(t, c.offered, []byte("v2.0.0"), "a"))
			if st.Pending.Version != c.offered {
				t.Fatalf("pending = %+v", st.Pending)
			}
			running := Binary{Version: c.running, Path: st.Current.Path}
			if !f.upgrader(running).PendingForSelf() {
				t.Fatalf("offered %q, running %q: not pending for self", c.offered, c.running)
			}
			if restart, err := f.upgrader(running).Expire(); err != nil || !restart {
				t.Fatalf("offered %q, running %q: Expire = %v %v", c.offered, c.running, restart, err)
			}
			f = newFixture(t)
			st = f.installed(t, f.self, f.offer(t, c.offered, []byte("v2.0.0"), "a"))
			running = Binary{Version: c.running, Path: st.Current.Path}
			if err := f.upgrader(running).Confirm(); err != nil {
				t.Fatal(err)
			}
			if st, _ := LoadState(f.bin); st.Pending != nil {
				t.Fatalf("offered %q, running %q: Confirm left the upgrade pending", c.offered, c.running)
			}
		}
	})
	t.Run("rollback frame", func(t *testing.T) {
		for _, c := range []struct{ kept, frame string }{{"v1.0.0", "1.0.0"}, {"1.0.0", "v1.0.0"}} {
			f := newFixture(t)
			f.self.Version = c.kept
			st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
			restart, err := f.upgrader(*st.Current).Apply(ctx, proto.Upgrade{Version: c.frame, Rollback: true})
			if err != nil || !restart {
				t.Fatalf("kept %q, frame %q: %v %v", c.kept, c.frame, restart, err)
			}
		}
	})
}

// Blocks written while the clock was implausible hold until Reanchor; every
// entry point that loads the state re-anchors them (once the clock is good).
func TestUnanchoredBlocksAreAnchoredByEveryEntryPoint(t *testing.T) {
	forMs := (24 * time.Hour).Milliseconds()
	entry := map[string]func(t *testing.T, f *fixture, u *Upgrader){
		"Apply": func(t *testing.T, f *fixture, u *Upgrader) {
			if restart, err := u.Apply(context.Background(), f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")); restart || err != nil {
				t.Fatalf("blocked version: %v %v", restart, err)
			}
			if f.dl.count("/dl/a") != 0 {
				t.Fatal("a blocked version was downloaded")
			}
		},
		"Report":         func(t *testing.T, f *fixture, u *Upgrader) { u.Report() },
		"PendingForSelf": func(t *testing.T, f *fixture, u *Upgrader) { u.PendingForSelf() },
		"Confirm": func(t *testing.T, f *fixture, u *Upgrader) {
			if err := u.Confirm(); err != nil {
				t.Fatal(err)
			}
		},
		"Expire": func(t *testing.T, f *fixture, u *Upgrader) {
			if _, err := u.Expire(); err != nil {
				t.Fatal(err)
			}
		},
		"ClearReport": func(t *testing.T, f *fixture, u *Upgrader) {
			if err := u.ClearReport(&proto.UpgradeReport{ToVersion: "v9"}); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, call := range entry {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			if err := SaveState(f.bin, State{Format: 1, Blocked: []Blocked{{Version: "v2.0.0", ForMs: forMs}}}); err != nil {
				t.Fatal(err)
			}
			call(t, f, f.upgrader(f.self))
			st, err := LoadState(f.bin)
			if err != nil {
				t.Fatal(err)
			}
			want := f.now.Add(24 * time.Hour).UnixMilli()
			if len(st.Blocked) != 1 || st.Blocked[0].ForMs != 0 || st.Blocked[0].UntilUnixMs != want {
				t.Fatalf("blocked = %+v, want until %d", st.Blocked, want)
			}
			if !st.IsBlocked("v2.0.0", f.now.Add(23*time.Hour)) || st.IsBlocked("v2.0.0", f.now.Add(25*time.Hour)) {
				t.Fatalf("anchored block has the wrong length: %+v", st.Blocked)
			}
		})
	}
}

func TestBlockSurvivesAnImplausibleClock(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.now = boot // a router that has not synced its clock yet
	up := f.offer(t, "v2.0.0", []byte("v9.9.9"), "a")
	if _, err := f.upgrader(f.self).Apply(ctx, up); err == nil {
		t.Fatal("version_mismatch expected")
	}
	st, _ := LoadState(f.bin)
	if len(st.Blocked) != 1 || st.Blocked[0].ForMs != time.Hour.Milliseconds() {
		t.Fatalf("a block at an implausible clock is stored as a length: %+v", st.Blocked)
	}
	hits := f.dl.count("/dl/a")
	if restart, err := f.upgrader(f.self).Apply(ctx, up); restart || err != nil || f.dl.count("/dl/a") != hits {
		t.Fatal("blocked version retried at the same implausible clock")
	}
	if st, _ := LoadState(f.bin); len(st.Blocked) != 1 || st.Blocked[0].ForMs == 0 {
		t.Fatalf("Reanchor must wait for a plausible clock: %+v", st.Blocked)
	}
	f.now = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC) // NTP caught up
	if restart, err := f.upgrader(f.self).Apply(ctx, up); restart || err != nil || f.dl.count("/dl/a") != hits {
		t.Fatalf("blocked version retried once the clock synced: %v %v", restart, err)
	}
	st, _ = LoadState(f.bin)
	if len(st.Blocked) != 1 || st.Blocked[0].ForMs != 0 || st.Blocked[0].UntilUnixMs != f.now.Add(time.Hour).UnixMilli() {
		t.Fatalf("blocked = %+v", st.Blocked)
	}
}

func TestAllowedURL(t *testing.T) {
	cases := []struct {
		origin, url string
		want        bool
	}{
		{"https://www.cloud.me", "https://www.cloud.me/dl/agent/v2/x", true},
		{"https://www.cloud.me", "https://WWW.Cloud.ME/dl/x", true},
		{"https://WWW.cloud.me", "https://www.cloud.me/dl/x", true},
		{"https://www.cloud.me", "https://www.cloud.me:443/dl/x", true},
		{"https://www.cloud.me:443", "https://www.cloud.me/dl/x", true},
		{"https://www.cloud.me", "https://www.cloud.me/dl//x", true},
		{"https://www.cloud.me", "https://www.cloud.me/dl/x?token=1", true},
		{"https://127.0.0.1:8443", "https://127.0.0.1:8443/dl/x", true},
		{"https://[::1]:8443", "https://[::1]:8443/dl/x", true},

		{"https://www.cloud.me", "https://www.cloud.me:8443/dl/x", false},
		{"https://www.cloud.me:8443", "https://www.cloud.me/dl/x", false},
		{"https://127.0.0.1:8443", "https://127.0.0.1/dl/x", false},
		{"https://www.cloud.me", "http://www.cloud.me/dl/x", false},
		{"http://www.cloud.me", "http://www.cloud.me/dl/x", false},
		{"https://www.cloud.me", "https://user:pw@www.cloud.me/dl/x", false},
		{"https://www.cloud.me", "https://user@www.cloud.me/dl/x", false},
		{"https://www.cloud.me", "https://www.cloud.me@evil.example/dl/x", false},
		{"https://www.cloud.me", "https://evil.example/dl/x", false},
		{"https://www.cloud.me", "https://www.cloud.me.evil.example/dl/x", false},
		{"https://www.cloud.me", "https://evil.www.cloud.me/dl/x", false},
		{"https://www.cloud.me", "https://:443/dl/x", false},
		{"https://www.cloud.me", "https://www.cloud.me/dl/../admin", false},
		{"https://www.cloud.me", "https://www.cloud.me/dl/%2e%2e/admin", false},
		{"https://www.cloud.me", "https://www.cloud.me/dl/a/../../admin", false},
		{"https://www.cloud.me", "https://www.cloud.me/dlx/a", false},
		{"https://www.cloud.me", "https://www.cloud.me/dl", false},
		{"https://www.cloud.me", "https://www.cloud.me/dl/", false},
		{"https://www.cloud.me", "https://www.cloud.me/", false},
		{"https://www.cloud.me", "https://www.cloud.me", false},
		{"https://www.cloud.me", "/dl/x", false},
		{"https://www.cloud.me", "https://www.cloud.me/%zz", false},
		{"", "https://www.cloud.me/dl/x", false},
		{"https:///", "https://www.cloud.me/dl/x", false},
		{"%zz", "https://www.cloud.me/dl/x", false},
	}
	for _, c := range cases {
		u := &Upgrader{o: Options{AllowedOrigin: c.origin}}
		if got := u.allowedURL(c.url); got != c.want {
			t.Errorf("allowedURL(origin %q, %q) = %v, want %v", c.origin, c.url, got, c.want)
		}
	}
}

// While a download is in flight the state stays usable: the welcome handler
// of a reconnected session must not wait for it.
func TestStateQueriesDoNotWaitForADownload(t *testing.T) {
	f := newFixture(t)
	up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
	g := f.dl.gate(t, "/dl/a")
	u := f.upgrader(f.self)
	done := applyAsync(u, context.Background(), up)
	waitFor(t, g.started, "the download to start")

	within(t, time.Second, "the state queries during a download", func() {
		_ = u.Report()
		_ = u.PendingForSelf()
		if err := u.ClearReport(&proto.UpgradeReport{ToVersion: "v9.9.9"}); err != nil {
			t.Error(err)
		}
		if err := u.Confirm(); err != nil {
			t.Error(err)
		}
		if restart, err := u.Expire(); restart || err != nil {
			t.Errorf("Expire: %v %v", restart, err)
		}
		if restart, err := u.Apply(context.Background(), proto.Upgrade{Version: "v0.1.0", Rollback: true}); restart || err != nil {
			t.Errorf("rollback frame: %v %v", restart, err)
		}
	})
	g.open()
	if r := result(t, done); r.err != nil || !r.restart {
		t.Fatalf("apply: %+v", r)
	}
}

// Only one upgrade is installed at a time: a second Apply waits for the first
// and then sees that its version is already installed.
func TestConcurrentApplyDownloadsOnce(t *testing.T) {
	f := newFixture(t)
	up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
	g := f.dl.gate(t, "/dl/a")
	u := f.upgrader(f.self)
	first := applyAsync(u, context.Background(), up)
	waitFor(t, g.started, "the download to start")
	second := applyAsync(u, context.Background(), up)
	time.Sleep(50 * time.Millisecond)
	g.open()
	r1, r2 := result(t, first), result(t, second)
	if r1.err != nil || r2.err != nil || r1.restart == r2.restart {
		t.Fatalf("exactly one Apply installs: %+v %+v", r1, r2)
	}
	if f.dl.count("/dl/a") != 1 {
		t.Fatalf("downloaded %d times", f.dl.count("/dl/a"))
	}
}

// confirmedV2 installs v2 from the package binary and confirms it, so that a
// running, confirmed v2 (Previous: the package v1) is what the next upgrade
// starts from.
func confirmedV2(t *testing.T) (*fixture, Binary) {
	t.Helper()
	f := newFixture(t)
	st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
	v2 := *st.Current
	if err := f.upgrader(v2).Confirm(); err != nil {
		t.Fatal(err)
	}
	return f, v2
}

// requireSuperseded checks the state after "v2 confirmed, v3 install in
// flight, rollback frame to v1, install finished": the rollback stands
// untouched and the dropped v3 left nothing behind (no report, no block).
func requireSuperseded(t *testing.T, f *fixture) {
	t.Helper()
	st, err := LoadState(f.bin)
	if err != nil {
		t.Fatal(err)
	}
	if st.Current == nil || st.Current.Path != f.self.Path || st.Previous != nil || st.Pending != nil {
		t.Fatalf("the rollback must stand: %+v", st)
	}
	if r := st.Report; r == nil || r.Outcome != proto.UpgradeRolledBack || r.Reason != "requested" || r.ToVersion != "v2.0.0" {
		t.Fatalf("report must still be the rollback's: %+v", r)
	}
	if blockedAtAll(st, "v3.0.0", f.now) {
		t.Fatal("a superseded install must not block the version")
	}
	if fileExists(filepath.Join(f.bin, BinaryPrefix+"v3.0.0")) {
		t.Fatal("the superseded binary was kept")
	}
	if s := strays(t, f.bin, st); len(s) != 0 {
		t.Fatalf("leftover files: %v", s)
	}
}

// A rollback frame prunes the bin directory while an Apply may be in the
// middle of installing: the partial download and the new binary that the state
// does not reference yet must survive the prune (otherwise the install would
// fail with a bogus report and block), and the install is then dropped quietly
// because the rollback superseded it.
func TestPruneLeavesTheInstallInFlightAlone(t *testing.T) {
	ctx := context.Background()
	t.Run("during the download", func(t *testing.T) {
		f, v2 := confirmedV2(t)
		up := f.offer(t, "v3.0.0", []byte("v3.0.0"), "b")
		g := f.dl.gate(t, "/dl/b")
		u := f.upgrader(v2)
		done := applyAsync(u, ctx, up)
		waitFor(t, g.started, "the download to start")
		tmpFiles := func() []string { m, _ := filepath.Glob(filepath.Join(f.bin, ".download-*")); return m }
		for deadline := time.Now().Add(10 * time.Second); len(tmpFiles()) == 0 && time.Now().Before(deadline); {
			time.Sleep(5 * time.Millisecond) // the client creates the file once it has the response headers
		}
		if len(tmpFiles()) != 1 {
			t.Fatalf("no partial download on disk: %v", tmpFiles())
		}
		if restart, err := u.Apply(ctx, proto.Upgrade{Version: "v1.0.0", Rollback: true}); err != nil || !restart { // prunes
			t.Fatalf("rollback frame: %v %v", restart, err)
		}
		if tmp := tmpFiles(); len(tmp) != 1 {
			t.Fatalf("the partial download was pruned: %v", tmp)
		}
		g.open()
		if r := result(t, done); r.err != nil || r.restart {
			t.Fatalf("apply: %+v", r)
		}
		requireSuperseded(t, f)
	})
	t.Run("during the test run", func(t *testing.T) {
		f, v2 := confirmedV2(t)
		up := f.offer(t, "v3.0.0", []byte("v3.0.0"), "b")
		entered, proceed := make(chan struct{}), make(chan struct{})
		t.Cleanup(func() {
			select {
			case <-proceed:
			default:
				close(proceed)
			}
		})
		o := f.options(v2, proto.ChannelStable)
		o.RunVersion = func(ctx context.Context, p string) (string, error) {
			close(entered)
			<-proceed
			return fakeRun(ctx, p)
		}
		u := New(o)
		done := applyAsync(u, ctx, up)
		waitFor(t, entered, "the test run")
		if restart, err := u.Apply(ctx, proto.Upgrade{Version: "v1.0.0", Rollback: true}); err != nil || !restart { // prunes
			t.Fatalf("rollback frame: %v %v", restart, err)
		}
		if !fileExists(filepath.Join(f.bin, BinaryPrefix+"v3.0.0")) {
			t.Fatal("the new binary was pruned before the state referenced it")
		}
		close(proceed)
		if r := result(t, done); r.err != nil || r.restart {
			t.Fatalf("apply: %+v", r)
		}
		requireSuperseded(t, f)
	})
}

// The running binary must still be the current one when the new state is
// written: a rollback frame that lands during the download wins, v3 is not
// installed over it, and v3 can be offered again right after the restart.
func TestRollbackDuringTheDownloadSupersedesTheInstall(t *testing.T) {
	ctx := context.Background()
	f, v2 := confirmedV2(t)
	up := f.offer(t, "v3.0.0", []byte("v3.0.0"), "b")
	g := f.dl.gate(t, "/dl/b")
	u := f.upgrader(v2) // one Upgrader per process: it knows its own install is in flight
	done := applyAsync(u, ctx, up)
	waitFor(t, g.started, "the download to start")
	if restart, err := u.Apply(ctx, proto.Upgrade{Version: "v1.0.0", Rollback: true}); err != nil || !restart {
		t.Fatalf("rollback frame: %v %v", restart, err)
	}
	g.open()
	if r := result(t, done); r.err != nil || r.restart {
		t.Fatalf("a superseded install returns (false, nil): %+v", r)
	}
	requireSuperseded(t, f)
	// Restarted as the package binary: the same offer is accepted (nothing was blocked).
	restart, err := f.upgrader(f.self).Apply(ctx, up)
	if err != nil || !restart {
		t.Fatalf("v3 offered again after the restart: %v %v", restart, err)
	}
	if st, _ := LoadState(f.bin); st.Current == nil || st.Current.Version != "v3.0.0" || st.Previous == nil || st.Previous.Path != f.self.Path {
		t.Fatalf("state = %+v", st)
	}
}

// While the running binary is an upgrade that has not reached welcome, a
// further upgrade is not installed (boot.Upgrade reaches Apply before any
// session): it would make the unconfirmed binary the rollback target, so a bad
// next version would leave the unconfirmed one permanent and lose the last
// confirmed one. The 2-minute rule must keep working, and the offer is taken
// once the running upgrade is confirmed, or after it was rolled back.
func TestApplyWaitsForTheRunningUpgradeToBeConfirmed(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct{ offered, running string }{{"v2.0.0", "v2.0.0"}, {"2.0.0", "v2.0.0"}, {"v2.0.0", "2.0.0"}} {
		f := newFixture(t)
		st := f.installed(t, f.self, f.offer(t, c.offered, []byte("v2.0.0"), "a"))
		running := Binary{Version: c.running, Path: st.Current.Path}
		u := f.upgrader(running)
		before, err := os.ReadFile(filepath.Join(f.bin, StateFile))
		if err != nil {
			t.Fatal(err)
		}
		up3 := f.offer(t, "v3.0.0", []byte("v3.0.0"), "b")
		if restart, err := u.Apply(ctx, up3); restart || err != nil {
			t.Fatalf("offered %q running %q: v3 while v2 is unconfirmed: %v %v", c.offered, c.running, restart, err)
		}
		if n := f.dl.count("/dl/b"); n != 0 {
			t.Fatalf("%d downloads while the running upgrade is unconfirmed", n)
		}
		if after, _ := os.ReadFile(filepath.Join(f.bin, StateFile)); string(after) != string(before) {
			t.Fatalf("an ignored offer changed the state:\n%s\n%s", before, after)
		}
		if u.Report() != nil {
			t.Fatalf("an ignored offer is not reported: %+v", u.Report())
		}
		// No welcome: v2 rolls back to v1, which is still there.
		if restart, err := u.Expire(); err != nil || !restart {
			t.Fatalf("Expire: %v %v", restart, err)
		}
		st, _ = LoadState(f.bin)
		if st.Current == nil || st.Current.Path != f.self.Path || st.Pending != nil {
			t.Fatalf("after Expire: %+v", st)
		}
		if r := st.Report; r == nil || r.Reason != "no_welcome" || r.ToVersion != c.offered || r.FromVersion != "v1.0.0" {
			t.Fatalf("report = %+v", r)
		}
		// v3 was never blocked: the package binary takes it.
		if restart, err := f.upgrader(f.self).Apply(ctx, up3); err != nil || !restart {
			t.Fatalf("v3 after the rollback: %v %v", restart, err)
		}
	}

	t.Run("after Confirm", func(t *testing.T) {
		f := newFixture(t)
		st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
		v2 := *st.Current
		u := f.upgrader(v2)
		up3 := f.offer(t, "v3.0.0", []byte("v3.0.0"), "b")
		if restart, _ := u.Apply(ctx, up3); restart {
			t.Fatal("installed on top of an unconfirmed upgrade")
		}
		if err := u.Confirm(); err != nil {
			t.Fatal(err)
		}
		restart, err := u.Apply(ctx, up3)
		if err != nil || !restart {
			t.Fatalf("after Confirm: %v %v", restart, err)
		}
		st, _ = LoadState(f.bin)
		if st.Current == nil || st.Current.Version != "v3.0.0" || st.Previous == nil || st.Previous.Path != v2.Path ||
			st.Pending == nil || st.Pending.FromVersion != "v2.0.0" {
			t.Fatalf("state = %+v", st)
		}
		if f.dl.count("/dl/b") != 1 {
			t.Fatalf("downloads of v3: %d", f.dl.count("/dl/b"))
		}
	})
}

// The center serves /dl/ itself. A redirect is followed only while every hop
// is a URL that would have been accepted as the download URL.
func TestRedirectsStayInsideTheAllowedOrigin(t *testing.T) {
	ctx := context.Background()
	t.Run("refused", func(t *testing.T) {
		var plainHits atomic.Int32
		plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			plainHits.Add(1)
			_, _ = w.Write([]byte("v2.0.0"))
		}))
		t.Cleanup(plain.Close)
		other := newDL(t) // another https origin (different port) with the real file
		other.put("/dl/a", []byte("v2.0.0"))
		for name, target := range map[string]func(f *fixture) string{
			"other origin":      func(f *fixture) string { return other.URL + "/dl/a" },
			"http":              func(f *fixture) string { return plain.URL + "/dl/a" },
			"outside /dl/":      func(f *fixture) string { return f.dl.URL + "/admin/a" },
			"credentials":       func(f *fixture) string { return strings.Replace(f.dl.URL, "https://", "https://user:pw@", 1) + "/dl/b" },
			"other port, local": func(f *fixture) string { return "https://127.0.0.1:1/dl/a" },
		} {
			t.Run(name, func(t *testing.T) {
				f := newFixture(t)
				up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
				f.dl.put("/dl/b", []byte("v2.0.0"))
				f.dl.redirect("/dl/a", target(f))
				u := f.upgrader(f.self)
				restart, err := u.Apply(ctx, up)
				if restart || err == nil {
					t.Fatalf("restart=%v err=%v", restart, err)
				}
				if r := u.Report(); r == nil || r.Outcome != proto.UpgradeFailed || r.Reason != "bad_origin" || r.ToVersion != "v2.0.0" {
					t.Fatalf("report = %+v", r)
				}
				st, _ := LoadState(f.bin)
				if st.Current != nil || !st.IsBlockedFrom("v2.0.0", up.URL, f.now.Add(59*time.Minute)) ||
					st.IsBlockedFrom("v2.0.0", up.URL, f.now.Add(61*time.Minute)) {
					t.Fatalf("a refused redirect is a download failure (1 h block of that URL): %+v", st)
				}
				if s := strays(t, f.bin, st); len(s) != 0 {
					t.Fatalf("leftover files: %v", s)
				}
				if other.count("/dl/a") != 0 || plainHits.Load() != 0 || f.dl.count("/admin/a") != 0 || f.dl.count("/dl/b") != 0 {
					t.Fatal("the redirect target was contacted")
				}
			})
		}
	})
	for name, target := range map[string]string{"same origin, absolute": "", "same origin, relative": "/dl/b"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
			f.dl.put("/dl/b", []byte("v2.0.0"))
			if target == "" {
				target = f.dl.URL + "/dl/b"
			}
			f.dl.redirect("/dl/a", target)
			if restart, err := f.upgrader(f.self).Apply(ctx, up); err != nil || !restart {
				t.Fatalf("apply: %v %v", restart, err)
			}
			if f.dl.count("/dl/a") != 1 || f.dl.count("/dl/b") != 1 {
				t.Fatalf("hits: a=%d b=%d", f.dl.count("/dl/a"), f.dl.count("/dl/b"))
			}
		})
	}
	t.Run("loop", func(t *testing.T) {
		f := newFixture(t)
		up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
		f.dl.redirect("/dl/a", "/dl/a")
		u := f.upgrader(f.self)
		if restart, err := u.Apply(ctx, up); restart || err == nil {
			t.Fatalf("restart=%v err=%v", restart, err)
		}
		if r := u.Report(); r == nil || r.Reason != "download_failed" {
			t.Fatalf("a redirect loop is a failed download: %+v", r)
		}
		if n := f.dl.count("/dl/a"); n < 2 || n > 11 {
			t.Fatalf("%d requests: the redirect limit is not applied", n)
		}
	})
	t.Run("caller's CheckRedirect still runs", func(t *testing.T) {
		f := newFixture(t)
		up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
		f.dl.put("/dl/b", []byte("v2.0.0"))
		f.dl.redirect("/dl/a", "/dl/b")
		o := f.options(f.self, proto.ChannelStable)
		hc := *o.HTTP
		var calls int
		hc.CheckRedirect = func(*http.Request, []*http.Request) error { calls++; return errors.New("no redirects here") }
		o.HTTP = &hc
		if restart, err := New(o).Apply(ctx, up); restart || err == nil || calls != 1 {
			t.Fatalf("restart=%v err=%v calls=%d", restart, err, calls)
		}
	})
}

// A download cut short by the caller (shutdown, session gone) is not a failed
// upgrade: nothing is reported and the version is not blocked.
func TestCancelledDownloadIsNotAFailure(t *testing.T) {
	f := newFixture(t)
	up := f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")
	g := f.dl.gate(t, "/dl/a")
	u := f.upgrader(f.self)
	ctx, cancel := context.WithCancel(context.Background())
	done := applyAsync(u, ctx, up)
	waitFor(t, g.started, "the download to start")
	cancel()
	r := result(t, done)
	if r.restart || !errors.Is(r.err, context.Canceled) {
		t.Fatalf("apply: %+v", r)
	}
	if u.Report() != nil {
		t.Fatalf("report = %+v", u.Report())
	}
	st, _ := LoadState(f.bin)
	if blockedAtAll(st, "v2.0.0", f.now) || len(strays(t, f.bin, st)) != 0 {
		t.Fatalf("state = %+v strays = %v", st, strays(t, f.bin, st))
	}
	g.open()
	if restart, err := f.upgrader(f.self).Apply(context.Background(), up); err != nil || !restart {
		t.Fatalf("retry after cancel: %v %v", restart, err)
	}
}

func TestSamePath(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(realDir, link); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a", "b"} {
		if err := os.WriteFile(filepath.Join(realDir, n), []byte(n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name, a, b string
		want       bool
	}{
		{"same string", filepath.Join(realDir, "a"), filepath.Join(realDir, "a"), true},
		{"through a symlinked dir", filepath.Join(realDir, "a"), filepath.Join(link, "a"), true},
		{"unclean spelling", filepath.Join(realDir, "a"), realDir + "/./sub/../a", true},
		{"different files", filepath.Join(realDir, "a"), filepath.Join(link, "b"), false},
		{"neither exists, same spelling", filepath.Join(realDir, "x"), filepath.Join(realDir, "x"), true},
		{"neither exists, symlinked dir", filepath.Join(realDir, "x"), filepath.Join(link, "x"), true},
		{"neither exists, different", filepath.Join(realDir, "x"), filepath.Join(link, "y"), false},
		{"neither exists, no dir", "/nonexistent-cmt/dir/x", "/nonexistent-cmt/dir/./x", true},
		{"one exists", filepath.Join(realDir, "a"), filepath.Join(link, "x"), false},
		{"empty", "", filepath.Join(realDir, "a"), false},
		{"both empty", "", "", true},
	}
	for _, c := range cases {
		if got := samePath(c.a, c.b); got != c.want {
			t.Errorf("%s: samePath(%q, %q) = %v, want %v", c.name, c.a, c.b, got, c.want)
		}
		if got := samePath(c.b, c.a); got != c.want {
			t.Errorf("%s (swapped): samePath = %v, want %v", c.name, got, c.want)
		}
	}
}

// The agent may build the Upgrader before the directories exist; a symlink in
// the path must not make a healthy upgrade look unconfirmed (it would be
// rolled back).
func TestSymlinkedBinDir(t *testing.T) {
	f := newFixture(t)
	realRoot, linkRoot := t.TempDir(), filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(realRoot, linkRoot); err != nil {
		t.Fatal(err)
	}
	f.bin = filepath.Join(linkRoot, "state", "bin") // neither "state" nor "bin" exists yet
	o := f.options(f.self, proto.ChannelStable)
	o.PinFile = ""
	u := New(o)
	if restart, err := u.Apply(context.Background(), f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")); err != nil || !restart {
		t.Fatalf("apply: %v %v", restart, err)
	}
	st, err := LoadState(f.bin)
	if err != nil || st.Current == nil {
		t.Fatalf("state: %+v %v", st, err)
	}
	realBin, err := filepath.EvalSymlinks(f.bin)
	if err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]string{
		"resolved path":      filepath.Join(realBin, BinaryPrefix+"v2.0.0"),
		"symlinked path":     filepath.Join(f.bin, BinaryPrefix+"v2.0.0"),
		"path the state has": st.Current.Path,
	} {
		o := f.options(Binary{Version: "v2.0.0", Path: p}, proto.ChannelStable)
		if !New(o).PendingForSelf() {
			t.Errorf("running as %s (%s): PendingForSelf is false, the upgrade would be rolled back", name, p)
		}
	}
	// A state that spells the path through the symlink, a process that knows
	// the resolved path (main resolves os.Executable).
	hand := State{Format: 1, Current: &Binary{Version: "v2.0.0", Path: filepath.Join(f.bin, BinaryPrefix+"v2.0.0")},
		Pending: &Pending{Version: "v2.0.0", FromVersion: "v1.0.0"}}
	if err := SaveState(f.bin, hand); err != nil {
		t.Fatal(err)
	}
	o = f.options(Binary{Version: "v2.0.0", Path: filepath.Join(realBin, BinaryPrefix+"v2.0.0")}, proto.ChannelStable)
	if !New(o).PendingForSelf() {
		t.Error("unresolved path in the state, resolved Self.Path: not pending for self")
	}
	// The package binary is not the pending one.
	if New(f.options(f.self, proto.ChannelStable)).PendingForSelf() {
		t.Error("the package binary is not the pending upgrade")
	}
}

// blockedAtAll reports whether st blocks version at now from any URL or from
// some URL.
func blockedAtAll(st State, version string, now time.Time) bool {
	for _, b := range st.Blocked {
		if b.inForce(version, now) {
			return true
		}
	}
	return false
}

// An upgrade that awaits its welcome is started again after any pause: the phone was on Wi-Fi, the machine was off, the
// router waited for the time. Being told to stop is no crash, and only crashes are counted. A version before 2.2.0 left
// it four minutes for all of that: the new one puts them right when it runs.
func TestAPauseIsNoReasonToRollBack(t *testing.T) {
	f := newFixture(t)
	if restart, err := f.upgrader(f.self).Apply(context.Background(), f.offer(t, "v2.0.0", []byte("v2.0.0"), "a")); err != nil || !restart {
		t.Fatal(restart, err)
	}
	v2 := Binary{Version: "v2.0.0", Path: filepath.Join(f.bin, BinaryPrefix+"v2.0.0")}
	launch := func() LaunchDecision {
		t.Helper()
		st, err := LoadState(f.bin)
		if err != nil {
			t.Fatal(err)
		}
		d := DecideLaunch(st, f.self, f.now, func(string) bool { return true })
		if d.Changed {
			if err := SaveState(f.bin, d.State); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	for i := range 3 * MaxStarts {
		f.now = f.now.Add(3 * 24 * time.Hour)
		if d := launch(); d.Exec != v2.Path || d.State.Pending.Starts != 1 {
			t.Fatalf("start %d after a pause: %+v, %+v", i, d, d.State.Pending)
		}
		u := f.upgrader(v2)
		if err := u.Began(); err != nil {
			t.Fatal(err)
		}
		if err := u.Stopped(); err != nil {
			t.Fatal(err)
		}
	}
	// As a version before 2.2.0 installed it, and stopped in its first minute.
	st, _ := LoadState(f.bin)
	st.Pending.DeadlineUnixMs = f.now.Add(3 * time.Minute).UnixMilli()
	if err := SaveState(f.bin, st); err != nil {
		t.Fatal(err)
	}
	launch()
	if err := f.upgrader(v2).Stopped(); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Hour)
	if d := launch(); d.Exec != v2.Path {
		t.Fatalf("an hour later: %+v", d)
	}
	// Crashes are counted as before: nobody told it to stop.
	for range MaxStarts - 1 {
		if d := launch(); d.Exec != v2.Path {
			t.Fatalf("%+v", d)
		}
	}
	if d := launch(); d.Exec != "" || d.State.Report == nil || d.State.Report.Reason != reasonCrashLoop {
		t.Fatalf("after %d crashes: %+v", MaxStarts, d)
	}
}

// ramRouter is a router that keeps the program in memory: v2.0.0 is confirmed there, and then a restart leaves the pin
// file and what lies beside it.
func ramRouter(t *testing.T) (f *fixture, v2 Binary, back proto.Upgrade) {
	t.Helper()
	f = newFixture(t)
	st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "new"))
	if err := f.upgrader(*st.Current).Confirm(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(f.bin); err != nil {
		t.Fatal(err)
	}
	back = f.offer(t, "v1.0.0", []byte("v1.0.0"), "old")
	back.Rollback = true
	return f, Binary{Version: "v2.0.0", Path: filepath.Join(filepath.Dir(f.bin), "pkg")}, back
}

func (f *fixture) pin(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(filepath.Dir(f.bin), "pin"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// After a restart there is nothing to go back to on a router that keeps the program in memory. A rollback frame that names
// the signed build has it fetched again: the launcher starts it although it is older, the pin names it for the next boot,
// and this happens once.
func TestGoingBackAfterARestart(t *testing.T) {
	f, v2, back := ramRouter(t)
	u := f.upgrader(v2)
	if restart, err := u.Apply(t.Context(), back); err != nil || !restart {
		t.Fatalf("%v, %v", restart, err)
	}
	st, err := LoadState(f.bin)
	if err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(f.bin, BinaryPrefix+"v1.0.0")
	if st.Current == nil || st.Current.Path != old || st.Pending != nil || st.TakenBack != "v2.0.0" || !st.IsBlocked("v2.0.0", f.now.Add(23*time.Hour)) ||
		st.Report == nil || st.Report.Outcome != proto.UpgradeRolledBack || st.Report.ToVersion != "v2.0.0" || st.Report.FromVersion != "v1.0.0" {
		t.Fatalf("state %+v, report %+v", st, st.Report)
	}
	if d := DecideLaunch(st, v2, f.now, exists); d.Exec != old || d.State.Current == nil {
		t.Fatalf("the launcher that was taken back does not start the older version: %+v", d)
	}
	if d := DecideLaunch(st, Binary{Version: "v3.0.0", Path: v2.Path}, f.now, exists); d.Exec != "" || d.State.Current != nil || d.State.TakenBack != "" {
		t.Fatalf("another launcher starts a version older than itself: %+v", d)
	}
	if p := f.pin(t); p != "VERSION=v1.0.0\nSHA256="+back.SHA256+"\nURL="+back.URL+"\n" {
		t.Fatalf("pin %q", p)
	}
	// Once: v2.0.0 comes back (by hand, say) and the frame is sent again.
	if err := os.RemoveAll(f.bin); err != nil {
		t.Fatal(err)
	}
	if restart, err := f.upgrader(v2).Apply(t.Context(), back); err != nil || restart || f.dl.count("/dl/old") != 1 {
		t.Fatalf("a second time: %v, %v, %d downloads", restart, err, f.dl.count("/dl/old"))
	}
}

// What a frame may not do, the frame itself being signed by nobody: nothing is downloaded, and the pin stays.
func TestWhatIsNotGoneBackTo(t *testing.T) {
	for name, c := range map[string]struct {
		change  func(t *testing.T, f *fixture, up *proto.Upgrade)
		wantErr bool
	}{
		"another old version, signed as well": {func(t *testing.T, f *fixture, up *proto.Upgrade) {
			*up = f.offer(t, "v0.9.0", []byte("v0.9.0"), "old")
			up.Rollback = true
		}, false},
		"a build nobody signed":  {func(_ *testing.T, _ *fixture, up *proto.Upgrade) { up.Size++ }, true},
		"a build from elsewhere": {func(_ *testing.T, _ *fixture, up *proto.Upgrade) { up.URL = "https://elsewhere.example/dl/old" }, true},
		"no build, as older centers": {func(_ *testing.T, _ *fixture, up *proto.Upgrade) {
			*up = proto.Upgrade{Version: "v1.0.0", Channel: "stable", Rollback: true}
		}, false},
		"after the seven days":         {func(_ *testing.T, f *fixture, _ *proto.Upgrade) { f.now = f.now.Add(RollbackWindow) }, false},
		"with a clock that is not set": {func(_ *testing.T, f *fixture, _ *proto.Upgrade) { f.now = time.Unix(1000, 0) }, false},
		"without the record": {func(t *testing.T, f *fixture, _ *proto.Upgrade) {
			if err := os.Remove(filepath.Join(filepath.Dir(f.bin), "pin.back")); err != nil {
				t.Fatal(err)
			}
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f, v2, back := ramRouter(t)
			c.change(t, f, &back)
			before := f.pin(t)
			restart, err := f.upgrader(v2).Apply(t.Context(), back)
			if restart || (err != nil) != c.wantErr || f.dl.count("/dl/old") != 0 || f.pin(t) != before {
				t.Fatalf("restart %v, %v, %d downloads, pin %q", restart, err, f.dl.count("/dl/old"), f.pin(t))
			}
		})
	}
}

// A download that fails while the router runs is no use of the one time: it can be tried again (from that address after an
// hour). One that a power cut ends is: the attempt is on record before it begins.
func TestAFailedWayBackIsNotTheOneTime(t *testing.T) {
	f, v2, back := ramRouter(t)
	recordOf := func() string {
		b, err := os.ReadFile(filepath.Join(filepath.Dir(f.bin), "pin.back"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	before, pin := recordOf(), f.pin(t)
	o := f.options(v2, proto.ChannelStable)
	var during string
	o.RunVersion = func(context.Context, string) (string, error) {
		during = recordOf()
		return "", errors.New("does not run")
	}
	if restart, err := New(o).Apply(t.Context(), back); restart || err == nil {
		t.Fatalf("%v, %v", restart, err)
	}
	if !strings.Contains(during, "TAKEN=v2.0.0\n") {
		t.Fatalf("not on record while it goes on: %q", during)
	}
	if recordOf() != before || f.pin(t) != pin {
		t.Fatalf("after the failure: record %q, pin %q", recordOf(), f.pin(t))
	}
	if restart, _ := f.upgrader(v2).Apply(t.Context(), back); restart {
		t.Fatal("tried again at once from an address that has just failed")
	}
	f.now = f.now.Add(2 * time.Hour)
	if restart, err := f.upgrader(v2).Apply(t.Context(), back); err != nil || !restart {
		t.Fatalf("two hours later: %v, %v", restart, err)
	}
}

// Without a restart in between the kept binary is there, and nothing is fetched. The pin names it when the frame says which
// build it is, so that the next boot does not bring the bad version back; and what was taken back once stays so.
func TestGoingBackToTheKeptBinaryIsForTheNextBootToo(t *testing.T) {
	f := newFixture(t)
	st := f.installed(t, f.self, f.offer(t, "v2.0.0", []byte("v2.0.0"), "new"))
	v2 := *st.Current
	u2 := f.upgrader(v2)
	if err := u2.Confirm(); err != nil {
		t.Fatal(err)
	}
	back := f.offer(t, "v1.0.0", []byte("v1.0.0"), "old")
	back.Rollback = true
	if restart, err := u2.Apply(t.Context(), back); err != nil || !restart || f.dl.count("/dl/old") != 0 {
		t.Fatalf("%v, %v, %d downloads", restart, err, f.dl.count("/dl/old"))
	}
	if p := f.pin(t); !strings.HasPrefix(p, "VERSION=v1.0.0\nSHA256="+back.SHA256) {
		t.Fatalf("pin %q", p)
	}
	if err := os.RemoveAll(f.bin); err != nil {
		t.Fatal(err)
	}
	if restart, err := f.upgrader(v2).Apply(t.Context(), back); err != nil || restart {
		t.Fatalf("a second time, after a restart: %v, %v", restart, err)
	}
}
