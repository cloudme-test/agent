package upgrade

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/fsutil"
	"go.cloud.me/test-agent/runtime/sysinfo"
	"go.cloud.me/test-agent/version"
)

// Reasons of proto.UpgradeReport.Reason. The words are part of the wire
// contract (listed on proto.UpgradeReport); the center stores them as sent.
const (
	// Outcome failed: the upgrade never became current.
	reasonNoArch          = "no_arch"
	reasonNoReleaseKey    = "no_release_key"
	reasonBadSignature    = "bad_signature"
	reasonChannelMismatch = "channel_mismatch"
	reasonBadOrigin       = "bad_origin"
	reasonDownloadFailed  = "download_failed"
	reasonSizeMismatch    = "size_mismatch"
	reasonSHA256Mismatch  = "sha256_mismatch"
	reasonVersionMismatch = "version_mismatch"
	// The bin directory cannot be created, or another local user could write
	// to it or to a directory above it: nothing is installed. It is the node's
	// own setup, not the release, so it has a word of its own.
	reasonUnsafeBinDir = "unsafe_bin_dir"
	// The agent could not be started again now (Options.NotNow): the node keeps
	// running what it runs until the router is restarted. The node's own setup too.
	reasonRouterRestart = "router_restart"

	// Outcome rolled_back: the upgrade was installed and then undone.
	reasonRequested     = "requested"      // a rollback frame
	reasonOldProgram    = "old_program"    // not gone back: the older version does not know a setting of the owner's (Options.MayGoBack)
	reasonNoWelcome     = "no_welcome"     // Expire: no welcome within the health window
	reasonHealthTimeout = "health_timeout" // the launcher: deadline passed before a welcome
	reasonCrashLoop     = "crash_loop"     // the launcher: too many starts without a welcome
)

const (
	// failedBlock is how long a version is not tried again from a URL whose
	// download failed.
	failedBlock = time.Hour
	// maxFailedURLs is how many download URLs of one version may fail within
	// failedBlock before offers from a gateway for that version are turned down
	// without a download: the URL is not signed, and a gateway sending one
	// release with a new wrong URL every time would otherwise make the node
	// download, and write state.json, without end. The center's own offer
	// (ApplyFromCenter) is not held to it.
	maxFailedURLs = 3
	// downloadTimeout bounds one download, whatever the HTTP client or ctx say:
	// a stalled server must not hold the one-upgrade-at-a-time lock forever.
	downloadTimeout = 15 * time.Minute
)

// Options configures an Upgrader.
type Options struct {
	BinDir   string
	Self     Binary // the running binary (absolute, symlinks resolved)
	Platform proto.Platform
	Arch     proto.Arch
	// Key is the built-in release key (keys.ReleasePublicKey()); nil refuses
	// every upgrade. From v1.5 it is where the release key chain starts: an
	// upgrade verifies with any key of the set the chain makes trusted (keys.Walk
	// from Key and KeyNext; ReleaseKeys lists it), Key alone while no chain is
	// known.
	Key ed25519.PublicKey
	// KeyNext is the fingerprint of the key Key commits to
	// (keys.NextReleaseKeyFingerprint()): a link from Key is followed only to
	// that key. "" commits to none (any key both sign for).
	KeyNext string
	// StateDir is the agent's state directory: the chain proofs are kept there
	// in ChainFile, written only while the directory is safe (safeDir). ""
	// keeps them in memory only.
	StateDir      string
	Channel       string // owner setting: stable accepts stable, beta accepts both
	HTTP          *http.Client
	AllowedOrigin string // center origin, e.g. "https://www.cloud.me"; downloads must come from <origin>/dl/
	// Checker, when set, guards the download connections (package netguard): the
	// host of every request, redirects included, is resolved once with
	// netguard.Resolve (a name with any blocked answer is refused as a whole),
	// the answer is checked, and the connection goes to exactly that address
	// through netguard.Dialer. A refusal fails the download as download_failed
	// like any network error. The check works on the transport: HTTP.Transport
	// must be nil or an *http.Transport (it is cloned; its Proxy is dropped, a
	// proxy would be dialed instead of the target); anything else fails the
	// download. TLS still verifies the host name of the URL. nil leaves the
	// client alone (tests of the upgrader itself).
	Checker netguard.Checker
	// Resolver looks up the host names of Checker's guarded downloads; nil is
	// the system's (egress.Resolver).
	Resolver netguard.Resolver
	// PinFile is the pin file of OpenWrt /tmp mode (--pin-file), "" elsewhere. In
	// that mode there is no package binary: the init script starts the version
	// the pin file names, downloading it first, and without a pin file it
	// downloads the build that stable.txt names. Confirm writes the confirmed
	// version into the pin file (VERSION, SHA256 and URL lines).
	//
	// A rollback (a rollback frame, Expire, and the launcher's, see Launch) only
	// removes the pin file when its VERSION is the version being rolled back, so
	// that the next boot does not download that version again. Expire and the
	// launcher roll back a version that never reached welcome, so an existing pin
	// names the confirmed version that becomes current again, and it stays as it
	// is; so does a pin file that is missing or has no VERSION line.
	PinFile    string
	Now        func() time.Time
	Log        *slog.Logger
	RunVersion func(ctx context.Context, path string) (string, error)
	// MayGoBack, when set, is asked before this program goes back to the older
	// binary at path; an error keeps this one running. The owner may have chosen
	// something the older one does not know.
	MayGoBack func(path string) error
	// NotNow, when set, says why the agent, once ended, would not be started again
	// now; nil: it would. Until then nothing is done that ends it: no upgrade is
	// installed and none is taken back.
	NotNow func() error
	// Save is SaveState; tests replace it.
	Save func(dir string, st State) error
}

// NotNowError is an upgrade or a rollback that waits (Options.NotNow).
type NotNowError struct{ Why error }

func (e *NotNowError) Error() string { return "upgrade: not now: " + e.Why.Error() }
func (e *NotNowError) Unwrap() error { return e.Why }

// notNow asks Options.NotNow.
func (u *Upgrader) notNow() error {
	if u.o.NotNow != nil {
		if err := u.o.NotNow(); err != nil {
			return &NotNowError{err}
		}
	}
	return nil
}

// Upgrader installs, confirms and rolls back upgrades. Safe for concurrent use.
//
// Two locks: applyMu makes upgrades one-at-a-time and is held across the
// download (minutes); mu guards bin/state.json and is only ever held for short
// reads and writes, so the welcome handler (Report, PendingForSelf,
// ClearReport, Confirm) and rollback frames never wait for a download. Lock
// order: applyMu, then mu.
type Upgrader struct {
	o       Options
	applyMu sync.Mutex
	mu      sync.Mutex
	// installing is set (under mu) while an Apply has a partial download or a
	// new binary on disk that the state does not reference yet: pruneLocked
	// leaves those files alone. installName is that binary's file name.
	installing  bool
	installName string
	// soft is the report of the last offer turned down before any download
	// (refuse), kept in memory only (under mu).
	soft *proto.UpgradeReport
	// unread is why the state could not be read last, as it was logged (under mu).
	unread string
	// unsaved is the state while the file says something older: a rollback of the
	// launcher that it could not save (loadLocked; under mu).
	unsaved *State
	// chain is the release key chain state (chain.go); it has a lock of its
	// own, never held together with mu.
	chain chainState
}

// New returns an Upgrader; HTTP, Now, Log and RunVersion default
// to usable values.
func New(o Options) *Upgrader {
	if o.HTTP == nil {
		o.HTTP = &http.Client{Timeout: downloadTimeout}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.RunVersion == nil {
		o.RunVersion = runVersion
	}
	if o.Save == nil {
		o.Save = SaveState
	}
	if real, err := filepath.EvalSymlinks(o.BinDir); err == nil {
		o.BinDir = real
	}
	u := &Upgrader{o: o}
	u.loadChain()
	return u
}

// runVersion runs "<bin> version" and returns its trimmed output.
func runVersion(ctx context.Context, bin string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "version").Output()
	return strings.TrimSpace(string(out)), err
}

// samePath reports whether a and b name the same file: os.SameFile when both
// exist, otherwise equal once symlinks are resolved (as far as they can be:
// for a path that does not exist, its directory is resolved).
func samePath(a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	if errA == nil && errB == nil {
		return os.SameFile(fa, fb)
	}
	return resolvePath(a) == resolvePath(b)
}

func resolvePath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		return filepath.Join(r, filepath.Base(p))
	}
	return p
}

// binDir is the bin directory when nobody else can put or change anything in it
// (safeDir), as the launcher asks before it starts something from there: the state
// is read every few seconds and written, and files are removed by it. Where it is
// not safe the launcher starts the package's binary, and the Upgrader goes by an
// empty state and leaves the directory alone.
func (u *Upgrader) binDir() (string, error) {
	return safeDir(u.o.BinDir, androidDataDir(u.o.Platform))
}

// saveState is SaveState for a safe bin directory, or one still to be made.
func (u *Upgrader) saveState(st State) error {
	if _, err := u.binDir(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	err := u.o.Save(u.o.BinDir, st)
	if err == nil {
		u.unsaved = nil
	}
	return err
}

// loadLocked reads the state (u.mu held). Blocks recorded at an implausible
// clock are anchored as soon as the clock can be trusted, and saved.
//
// A state that names a version which is not to be started again and whose file is
// gone is a rollback the launcher could not save. It counts as rolled back here
// too: the version would else be installed once more.
func (u *Upgrader) loadLocked() State {
	if u.unsaved != nil {
		return u.unsaved.clone()
	}
	st := State{Format: 1}
	dir, err := u.binDir()
	if err == nil {
		st, err = LoadState(dir)
	}
	if err != nil {
		if text := err.Error(); !errors.Is(err, fs.ErrNotExist) && text != u.unread { // asked every few seconds
			u.unread = text
			u.o.Log.Warn("upgrade state unreadable, starting fresh", "err", err)
		}
		return State{Format: 1}
	}
	u.unread = ""
	if st.Reanchor(u.o.Now()) {
		if err := u.saveState(st); err != nil {
			u.o.Log.Warn("cannot save anchored upgrade blocks", "err", err)
		}
	}
	if p := st.pendingCurrent(); p != nil && !fsutil.Exists(st.Current.Path) {
		if reason := p.over(u.o.Now()); reason != "" {
			Rollback(&st, reason, u.o.Now())
			c := st.clone()
			u.unsaved = &c
		}
	}
	return st
}

// Behind reports whether the launcher that started this process could not save
// what it decided (Launch): it rolled a version back, or did not start a new one.
// It is asked once, before anything is installed: a new version that waits for a
// restart looks the same afterwards.
func (u *Upgrader) Behind() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.held(u.loadLocked()) || u.unsaved != nil
}

// held reports whether st names a new version that awaits its welcome and is not
// this process.
func (u *Upgrader) held(st State) bool {
	return st.pendingCurrent() != nil && !samePath(st.Current.Path, u.o.Self.Path) && fsutil.Exists(st.Current.Path)
}

// CatchUp saves what the launcher could not (Behind). restart is true when a new
// version now waits only for the launcher.
func (u *Upgrader) CatchUp() (restart bool, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	st := u.loadLocked()
	if err := u.saveState(st); err != nil {
		return false, err
	}
	return u.held(st) && u.notNow() == nil, nil // else the new version runs from the next start on
}

// pruneLocked is Prune for the Upgrader (u.mu held): it spares the files of an
// install that is in flight.
func (u *Upgrader) pruneLocked(st State) {
	if _, err := u.binDir(); err != nil {
		return
	}
	prune(u.o.BinDir, st, func(name string) bool {
		return u.installing && (strings.HasPrefix(name, ".download-") || name == u.installName)
	})
}

// Report returns the report to put into the next hello, nil if none: the newer
// of the one in state.json and the in-memory one of an offer turned down before
// any download (refuse).
func (u *Upgrader) Report() *proto.UpgradeReport {
	u.mu.Lock()
	defer u.mu.Unlock()
	r := u.loadLocked().Report
	if s := u.soft; s != nil && (r == nil || s.AtUnixMs >= r.AtUnixMs) {
		c := *s
		r = &c
	}
	return r
}

// ClearReport forgets r once a session that carried it reached welcome, and
// with it the other report (state.json or in memory) when that one is older:
// the center has the newer one. A report that is not r and not older stays.
func (u *Upgrader) ClearReport(r *proto.UpgradeReport) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if r == nil {
		return nil
	}
	st := u.loadLocked()
	soft := u.soft != nil && *u.soft == *r
	saved := st.Report != nil && *st.Report == *r
	switch {
	case soft && st.Report != nil && st.Report.AtUnixMs < r.AtUnixMs:
		saved = true
	case saved && u.soft != nil && u.soft.AtUnixMs < r.AtUnixMs:
		soft = true
	}
	if soft {
		u.soft = nil
	}
	if !saved {
		return nil
	}
	st.Report = nil
	return u.saveState(st)
}

// PendingForSelf reports whether this process is an upgrade awaiting welcome.
func (u *Upgrader) PendingForSelf() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.pendingForSelf(u.loadLocked())
}

func (u *Upgrader) pendingForSelf(st State) bool {
	return st.Pending != nil && sameVersion(st.Pending.Version, u.o.Self.Version) &&
		st.Current != nil && samePath(st.Current.Path, u.o.Self.Path)
}

// Began is called when an upgrade that awaits its welcome starts to run. A version
// before 2.2.0 that installed it gave it four minutes from the install on, for all
// its starts (launchDeadline).
func (u *Upgrader) Began() error {
	return u.changePending(func(p *Pending) bool { return u.extend(p) })
}

// extend puts p's deadline off when less than half of launchDeadline is left.
func (u *Upgrader) extend(p *Pending) bool {
	now := u.o.Now()
	if p.DeadlineUnixMs >= now.Add(launchDeadline/2).UnixMilli() {
		return false
	}
	p.DeadlineUnixMs = now.Add(launchDeadline).UnixMilli()
	return true
}

// Stopped is called when an upgrade that still awaits its welcome is told to stop:
// the owner's doing, or the phone's, and no crash. Its start does not count
// (MaxStarts).
func (u *Upgrader) Stopped() error {
	return u.changePending(func(p *Pending) bool {
		changed := u.extend(p) // a router may still have waited for the time
		if p.Starts > 0 {
			p.Starts--
			changed = true
		}
		return changed
	})
}

// Excuse adds d to the time that this version, which awaits its welcome, was without a
// line to use, and returns it all. With 0 it only asks.
func (u *Upgrader) Excuse(d time.Duration) (total time.Duration, err error) {
	err = u.changePending(func(p *Pending) bool {
		total = time.Duration(p.ExcusedMs) * time.Millisecond
		if d <= 0 {
			return false
		}
		p.ExcusedMs += d.Milliseconds()
		return true
	})
	if err == nil {
		total += max(d, 0)
	}
	return total, err
}

// changePending saves the state when change says that it changed the pending
// upgrade of this very binary; without one it does nothing.
func (u *Upgrader) changePending(change func(*Pending) bool) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	st := u.loadLocked()
	if !u.pendingForSelf(st) {
		return nil
	}
	p := *st.Pending
	if !change(&p) {
		return nil
	}
	st.Pending = &p
	return u.saveState(st)
}

// Confirm is called on welcome: the upgrade sticks.
func (u *Upgrader) Confirm() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	st := u.loadLocked()
	p := st.Pending
	if p == nil || !sameVersion(p.Version, u.o.Self.Version) {
		return nil
	}
	if u.o.PinFile != "" {
		u.writePin(p.Version, p.SHA256, p.URL)
		rec := u.readBack()
		rec.Version, rec.From, rec.UntilUnix = p.Version, p.FromVersion, st.RollbackUntilUnixMs/1000
		if err := u.writeBack(rec); err != nil {
			u.o.Log.Warn("cannot record where the upgrade came from; after a restart it cannot be taken back", "err", err)
		}
	}
	st.Pending = nil
	if err := u.saveState(st); err != nil {
		return err
	}
	u.pruneLocked(st)
	u.o.Log.Info("upgrade confirmed", "version", u.o.Self.Version)
	return nil
}

// removePin is removePinFile for the Upgrader's pin file (see Options.PinFile).
func (u *Upgrader) removePin(rolledBack string) { removePinFile(u.o.PinFile, rolledBack, u.o.Log) }

// pinVersion returns the version the pin file at path names (its first VERSION=
// line), "" when the file is missing, unreadable or has no such line.
func pinVersion(path string, log *slog.Logger) string {
	b, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Warn("cannot read the pin file", "path", path, "err", err)
		}
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "VERSION="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// removePinFile removes the OpenWrt /tmp mode pin file at path after rolling
// back rolledBack, but only when the pin file names that version: there is no
// package binary in that mode, so a pin that names another version is the one
// the node should keep starting (a rollback of an unconfirmed upgrade leaves
// the confirmed version's pin), and without any pin the init script would
// download whatever stable.txt names, with no health window. Versions are
// compared with sameVersion ("2.0.0" is "v2.0.0"). An empty path, a missing
// file and a pin file without a VERSION line are left alone without an error;
// another failure is logged.
func removePinFile(path, rolledBack string, log *slog.Logger) {
	if path == "" {
		return
	}
	v := pinVersion(path, log)
	if v == "" || !sameVersion(v, rolledBack) {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Warn("cannot remove the pin file after a rollback", "path", path, "err", err)
	}
}

// Expire rolls back an upgrade that did not reach welcome in time.
func (u *Upgrader) Expire() (bool, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	st := u.loadLocked()
	if st.Pending == nil || st.Current == nil || !sameVersion(st.Pending.Version, u.o.Self.Version) {
		return false, nil
	}
	if err := u.notNow(); err != nil {
		u.o.Log.Warn("the new version did not reach the center in time, but stays", "version", u.o.Self.Version, "err", err)
		return false, nil
	}
	if st.Previous != nil {
		if err := u.mayGoBack(*st.Previous); err != nil {
			return false, nil
		}
	}
	before := st.clone()
	Rollback(&st, reasonNoWelcome, u.o.Now())
	if err := u.saveState(st); err != nil {
		u.pruneLocked(before) // may make room; this binary stays while the file names it
		if err := u.saveState(st); err != nil {
			return false, err
		}
	}
	u.removePin(st.Report.ToVersion)
	u.pruneLocked(st)
	u.o.Log.Warn("upgrade did not reach the center in time, rolled back", "version", u.o.Self.Version)
	return true, nil
}

// mayGoBack asks Options.MayGoBack (u.mu held). A refusal is logged and reported with
// the next hello.
func (u *Upgrader) mayGoBack(to Binary) error {
	if u.o.MayGoBack == nil {
		return nil
	}
	err := u.o.MayGoBack(to.Path)
	if err != nil {
		u.o.Log.Error("not going back to the older version", "version", to.Version, "err", err)
		u.soft = &proto.UpgradeReport{FromVersion: u.o.Self.Version, ToVersion: to.Version, Outcome: proto.UpgradeFailed,
			Reason: reasonOldProgram, AtUnixMs: u.o.Now().UnixMilli()}
	}
	return err
}

// ApplyFromCenter is Apply for the offer of a fresh bootstrap answer, which
// comes from the center over HTTPS and not through a gateway: it is not held
// to maxFailedURLs.
func (u *Upgrader) ApplyFromCenter(ctx context.Context, up proto.Upgrade) (restart bool, err error) {
	return u.apply(ctx, up, true)
}

// Apply handles an upgrade frame (also the one pushed right after welcome) or a
// bootstrap upgrade. restart reports that the state now names another binary
// (or rolled back to one) and the process should exit so that the process
// manager starts it.
func (u *Upgrader) Apply(ctx context.Context, up proto.Upgrade) (restart bool, err error) {
	return u.apply(ctx, up, false)
}

func (u *Upgrader) apply(ctx context.Context, up proto.Upgrade, fromCenter bool) (restart bool, err error) {
	if err := proto.ValidateUpgrade(up); err != nil {
		return false, err
	}
	if up.Rollback {
		if err := u.notNow(); err != nil {
			return u.refuse(up, reasonRouterRestart, err)
		}
		return u.goBack(ctx, up)
	}

	u.applyMu.Lock()
	defer u.applyMu.Unlock()
	newer, err := version.Compare(up.Version, u.o.Self.Version)
	if err != nil {
		return false, fmt.Errorf("upgrade: cannot compare with running version %q: %w", u.o.Self.Version, err)
	}
	if newer <= 0 {
		return false, nil
	}
	if err := u.notNow(); err != nil {
		return u.refuse(up, reasonRouterRestart, err)
	}
	// The launcher would refuse to start a binary from a bin directory that
	// another local user could write to, and the binary could be swapped between
	// the checks below and the start: install nothing there. This comes before
	// skipLocked, so that a directory that became unsafe after an install (the
	// launcher then keeps running the old binary while the state names the new
	// one, which skipLocked would skip quietly) is reported too. Before the
	// signature check: refused from memory like the rest.
	if reason, err := u.prepareDir(); err != nil {
		return u.refuse(up, reason, err)
	}
	u.mu.Lock()
	st := u.loadLocked()
	skip := u.skipLocked(st, up)
	limited := !fromCenter && st.failedURLs(up.Version, u.o.Now()) >= maxFailedURLs
	u.mu.Unlock()
	if skip {
		return false, nil // blocked, the running upgrade is unconfirmed, or another binary is current (see skipLocked)
	}
	if limited {
		u.o.Log.Info("upgrade offer turned down: too many of its download URLs failed this hour",
			"version", up.Version, "limit", maxFailedURLs)
		return false, nil
	}
	// Turned down before any download: reported from memory, nothing written
	// (refuse). The URL is not part of the signed message.
	if reason, err := u.admit(ctx, up); err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err() // cut short by the caller
		}
		return u.refuse(up, reason, err)
	}

	u.beginInstall(up.Version)
	defer u.endInstall()
	file, reason, err := u.fetchBinary(ctx, up)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err() // cut short by the caller: not the version's fault
		}
		return u.fail(up, reason, err)
	}
	return u.install(up, file)
}

// prepareDir makes the bin directory when it is missing and asks whether it is
// safe (safeDir). It returns the report reason and the error when it is not.
func (u *Upgrader) prepareDir() (reason string, err error) {
	if err = os.MkdirAll(u.o.BinDir, 0o755); err == nil {
		_, err = u.binDir()
	}
	if err != nil {
		return reasonUnsafeBinDir, fmt.Errorf("upgrade: not installing: %w", err)
	}
	return "", nil
}

// admit asks whether up is a build this agent may install, before anything of it
// is downloaded, and returns the report reason and the error when it is not. The
// release key chain may be fetched here (verifySignature); a refusal writes
// nothing but the chain's own file.
func (u *Upgrader) admit(ctx context.Context, up proto.Upgrade) (reason string, err error) {
	if !u.o.Arch.Valid() {
		return reasonNoArch, errors.New("upgrade: build has no valid arch")
	}
	if len(u.o.Key) == 0 {
		return reasonNoReleaseKey, errors.New("upgrade: build has no release key")
	}
	if reason, err := u.verifySignature(ctx, up); err != nil {
		return reason, err
	}
	if up.Channel == proto.ChannelBeta && u.o.Channel != proto.ChannelBeta {
		return reasonChannelMismatch, errors.New("upgrade: beta upgrade offered to a stable node")
	}
	if !u.allowedURL(up.URL) {
		return reasonBadOrigin, fmt.Errorf("upgrade: %s is not under %s/dl/", up.URL, u.o.AllowedOrigin)
	}
	return "", nil
}

// fetchBinary downloads up and has it say its version. It returns the file, or
// the report reason and the error. The caller has set the install-in-flight mark.
func (u *Upgrader) fetchBinary(ctx context.Context, up proto.Upgrade) (file, reason string, err error) {
	if file, reason, err = u.download(ctx, up); err != nil {
		return "", reason, err
	}
	got, err := u.o.RunVersion(ctx, file)
	if err != nil || !sameVersion(strings.TrimSpace(got), up.Version) {
		_ = os.Remove(file)
		return "", reasonVersionMismatch, fmt.Errorf("upgrade: new binary reports %q (%v), want %s", got, err, up.Version)
	}
	return file, "", nil
}

func (u *Upgrader) beginInstall(ver string) {
	u.mu.Lock()
	u.installing, u.installName = true, BinaryPrefix+ver
	u.mu.Unlock()
}

func (u *Upgrader) endInstall() {
	u.mu.Lock()
	u.installing, u.installName = false, ""
	u.mu.Unlock()
}

// skipLocked reports whether up is not to be installed now (u.mu held). The
// answer is quiet: no report, no block. It is asked before the download and
// again, on the fresh state, before the new state is written.
//
//   - The version is blocked from this URL or from every URL (its download
//     from this URL failed, or it was rolled back, recently).
//   - The running binary is itself an upgrade that has not reached welcome yet.
//     Installing on top would make this unconfirmed binary the rollback target
//     (Previous): if the next one failed, the unconfirmed one would become
//     permanent and the last confirmed one would be lost, which defeats the
//     rule "no welcome within the health window rolls back". The offer comes
//     back with the push after welcome, or after Expire rolled back.
//   - The state names another binary that exists as the current one: an
//     upgrade is installed and only waits for its restart, or a rollback frame
//     or Expire switched the state while we were downloading. The running
//     binary is not the one the state is about any more.
func (u *Upgrader) skipLocked(st State, up proto.Upgrade) bool {
	if st.IsBlockedFrom(up.Version, up.URL, u.o.Now()) {
		return true
	}
	if p := st.Pending; p != nil && sameVersion(p.Version, u.o.Self.Version) {
		return true
	}
	if c := st.Current; c != nil && !samePath(c.Path, u.o.Self.Path) && fsutil.Exists(c.Path) {
		return true
	}
	return false
}

// install records the verified binary at file as the current one. The state
// is read again: a rollback frame may have changed it during the download, in
// which case the install is superseded and dropped without a report or block.
func (u *Upgrader) install(up proto.Upgrade, file string) (bool, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	st := u.loadLocked()
	if u.skipLocked(st, up) {
		u.installing = false
		u.pruneLocked(st) // drops file: the state does not reference it
		u.o.Log.Info("upgrade superseded during the download, dropped", "version", up.Version)
		return false, nil
	}
	self := u.o.Self
	now := u.o.Now()
	st.Previous = &self
	st.Current = &Binary{Version: up.Version, Path: file}
	st.Pending = &Pending{Version: up.Version, FromVersion: self.Version, SHA256: up.SHA256, URL: up.URL,
		DeadlineUnixMs: now.Add(launchDeadline).UnixMilli()}
	st.RollbackUntilUnixMs = now.Add(RollbackWindow).UnixMilli()
	if err := u.saveState(st); err != nil {
		_ = os.Remove(file)
		return false, err
	}
	u.installing = false // the state references file now
	u.pruneLocked(st)
	u.o.Log.Info("upgrade installed, restarting", "from", self.Version, "to", up.Version)
	return true, nil
}

// allowedURL reports whether raw is a download URL the agent accepts: https,
// no credentials, the same host and effective port as AllowedOrigin (host
// names compare case-insensitively, a missing port is 443), and a path that
// stays under /dl/ once cleaned ("/dl/../admin" does not).
func (u *Upgrader) allowedURL(raw string) bool {
	got, err := url.Parse(raw)
	if err != nil {
		return false
	}
	want, err := url.Parse(u.o.AllowedOrigin)
	if err != nil {
		return false
	}
	if got.Scheme != "https" || want.Scheme != "https" || got.User != nil || want.User != nil {
		return false
	}
	if got.Hostname() == "" || !strings.EqualFold(got.Hostname(), want.Hostname()) || port(got) != port(want) {
		return false
	}
	return strings.HasPrefix(path.Clean(got.Path), "/dl/")
}

// errRedirectOrigin marks a redirect to a URL that allowedURL would have
// refused as the download URL.
var errRedirectOrigin = errors.New("upgrade: redirect outside the allowed origin")

// maxRedirects is net/http's default limit.
const maxRedirects = 10

// client returns a copy of Options.HTTP that checks every redirect hop with
// allowedURL: the center serves /dl/ itself, so a redirect to another origin,
// to http, or out of /dl/ fails the download as bad_origin. A CheckRedirect set
// on Options.HTTP still runs afterwards; without one, the default limit of ten
// redirects applies. With Options.Checker the copy dials through the guard (see
// guardedTransport); release must be called when the download is over.
func (u *Upgrader) client() (c *http.Client, release func(), err error) {
	cp := *u.o.HTTP
	c, release = &cp, func() {}
	if u.o.Checker != nil {
		tr, err := u.guardedTransport(c.Transport)
		if err != nil {
			return nil, nil, err
		}
		c.Transport, release = tr, tr.CloseIdleConnections
	}
	next := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !u.allowedURL(req.URL.String()) {
			return fmt.Errorf("%w: %s", errRedirectOrigin, req.URL.Redacted())
		}
		if next != nil {
			return next(req, via)
		}
		if len(via) >= maxRedirects {
			return fmt.Errorf("upgrade: stopped after %d redirects", maxRedirects)
		}
		return nil
	}
	return c, release, nil
}

// guardDialTimeout bounds one guarded connection attempt, as net/http's
// default transport does.
const guardDialTimeout = 30 * time.Second

// guardedTransport returns a clone of base (nil: http.DefaultTransport) whose
// connections are made by guardedDial and that never uses a proxy. A base that
// is not an *http.Transport cannot be guarded: the download fails rather than
// go unchecked.
func (u *Upgrader) guardedTransport(base http.RoundTripper) (*http.Transport, error) {
	if base == nil {
		base = http.DefaultTransport
	}
	t, ok := base.(*http.Transport)
	if !ok {
		return nil, fmt.Errorf("upgrade: cannot guard a %T; the download needs an *http.Transport", base)
	}
	t = t.Clone()
	t.Proxy = nil // a proxy would be dialed instead of the checked target
	t.DialContext = u.guardedDial
	// None of the other dial hooks may bypass guardedDial.
	t.DialTLSContext, t.Dial, t.DialTLS = nil, nil, nil
	return t, nil
}

// guardedDial resolves host, checks every answer and connects to the one
// address Resolve returned (netguard.Dialer checks it once more, on the socket).
// Dialing the host name directly would not be all-or-nothing safe.
//
// Resolve(0) prefers IPv4. On an IPv6-only node (NAT64, no IPv4 route) that
// address cannot be reached, so when its connection fails the name is resolved
// again for IPv6 (every answer is checked again, and one blocked answer refuses
// the name) and that address is dialed. A refusal by the guard is final:
// nothing else is tried. The name itself is never dialed.
func (u *Upgrader) guardedDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	var r netguard.Resolver = egress.Resolver()
	if u.o.Resolver != nil {
		r = u.o.Resolver
	}
	d := netguard.Dialer(u.o.Checker)
	d.Timeout = guardDialTimeout
	ip, err := netguard.Resolve(ctx, u.o.Checker, r, host, 0)
	if err != nil {
		return nil, err
	}
	conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
	if err == nil || !ip.Is4() || ctx.Err() != nil || netguard.IsBlocked(err) {
		return conn, err
	}
	ip6, rerr := netguard.Resolve(ctx, u.o.Checker, r, host, 6)
	if rerr != nil {
		return nil, err // no IPv6 answer (or one the guard refuses): the IPv4 failure stands
	}
	conn, err6 := d.DialContext(ctx, network, net.JoinHostPort(ip6.String(), port))
	if err6 != nil {
		return nil, errors.Join(err, err6)
	}
	return conn, nil
}

// port is the effective port of an https URL.
func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	return "443"
}

// refuse records that up was turned down before any download, for reason.
// Making such an offer needs no release key (the URL is not signed either), so
// a gateway could send one with a new version every time: nothing is written to
// disk and the version is not blocked. The report is kept in memory and goes
// into the next hello (Report); it is logged when it differs from the last one.
func (u *Upgrader) refuse(up proto.Upgrade, reason string, err error) (bool, error) {
	u.mu.Lock()
	r := &proto.UpgradeReport{FromVersion: u.o.Self.Version, ToVersion: up.Version,
		Outcome: proto.UpgradeFailed, Reason: reason, AtUnixMs: u.o.Now().UnixMilli()}
	repeated := u.soft != nil && u.soft.ToVersion == r.ToVersion && u.soft.Reason == r.Reason
	u.soft = r
	u.mu.Unlock()
	if repeated {
		u.o.Log.Debug("upgrade refused again", "version", up.Version, "reason", reason, "err", err)
	} else {
		u.o.Log.Warn("upgrade refused", "version", up.Version, "reason", reason, "err", err)
	}
	return false, err
}

// fail records that up failed for reason: the version is not tried again from
// up.URL for failedBlock (from another URL it may be), and the report goes into
// the next hello.
func (u *Upgrader) fail(up proto.Upgrade, reason string, err error) (bool, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := u.o.Now()
	st := u.loadLocked()
	st.BlockURL(up.Version, up.URL, now, failedBlock)
	st.Report = &proto.UpgradeReport{FromVersion: u.o.Self.Version, ToVersion: up.Version,
		Outcome: proto.UpgradeFailed, Reason: reason, AtUnixMs: now.UnixMilli()}
	if serr := u.saveState(st); serr != nil {
		u.o.Log.Warn("cannot save upgrade report", "err", serr)
	}
	u.o.Log.Warn("upgrade failed", "version", up.Version, "reason", reason, "err", err)
	return false, err
}

// download fetches up.URL into BinDir/BinaryPrefix+version, checking size and
// sha256 on the way. It returns the file's path, or the report reason and the
// error. No lock is held: the caller has set the install-in-flight mark.
func (u *Upgrader) download(ctx context.Context, up proto.Upgrade) (file, reason string, err error) {
	// Name the binary through the resolved directory, so that the path in the
	// state is the one os.Executable (resolved by main) reports.
	dir := resolvePath(u.o.BinDir)
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, up.URL, nil)
	if err != nil {
		return "", reasonDownloadFailed, err
	}
	client, release, err := u.client()
	if err != nil {
		return "", reasonDownloadFailed, err
	}
	defer release()
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, errRedirectOrigin) {
			return "", reasonBadOrigin, err
		}
		return "", reasonDownloadFailed, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", reasonDownloadFailed, fmt.Errorf("upgrade: download HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > up.Size {
		return "", reasonSizeMismatch, fmt.Errorf("upgrade: server announces %d bytes, want %d", resp.ContentLength, up.Size)
	}
	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return "", reasonDownloadFailed, err
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, up.Size+1))
	if err == nil {
		err = tmp.Chmod(0o755)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", reasonDownloadFailed, err
	}
	if n != up.Size {
		return "", reasonSizeMismatch, fmt.Errorf("upgrade: got %d bytes, want %d", n, up.Size)
	}
	if hex.EncodeToString(h.Sum(nil)) != up.SHA256 {
		return "", reasonSHA256Mismatch, errors.New("upgrade: sha256 mismatch")
	}
	final := filepath.Join(dir, BinaryPrefix+up.Version)
	if err := os.Rename(tmp.Name(), final); err != nil {
		return "", reasonDownloadFailed, err
	}
	return final, "", nil
}

// rollbackLocked switches back to the kept previous binary if its version is
// ver and its file is still there (u.mu held). Nothing is downloaded; kept is
// false when there is no such binary.
//
// A rollback frame is not signed, so it is accepted only within RollbackWindow
// of the install it undoes (State.RollbackUntilUnixMs, with a plausible clock),
// and never for a version that a rollback frame undid before
// (State.RequestedRollbacks). Anything else is ignored without a change.
func (u *Upgrader) rollbackLocked(ver string) (restart, kept bool, err error) {
	st := u.loadLocked()
	prev := st.Previous
	if prev == nil || !sameVersion(prev.Version, ver) || !fsutil.Exists(prev.Path) {
		u.o.Log.Info("no kept binary with the version to go back to", "version", ver)
		return false, false, nil
	}
	if err := u.mayGoBack(*prev); err != nil {
		return false, true, nil
	}
	if st.Current == nil {
		self := u.o.Self
		st.Current = &self
	}
	now := u.o.Now()
	cur := st.Current.Version
	if now.Before(sysinfo.MinPlausible) || now.UnixMilli() >= st.RollbackUntilUnixMs {
		u.o.Log.Warn("ignoring rollback: the upgrade is older than the rollback window", "version", ver, "current", cur)
		return false, true, nil
	}
	var rec backRecord // what a restart has lost of RequestedRollbacks
	if u.o.PinFile != "" {
		rec = u.readBack()
	}
	if slices.ContainsFunc(slices.Concat(st.RequestedRollbacks, rec.Taken), func(v string) bool { return sameVersion(v, cur) }) {
		u.o.Log.Warn("ignoring rollback: this version was rolled back on request before", "version", ver, "current", cur)
		return false, true, nil
	}
	until := st.RollbackUntilUnixMs / 1000
	Rollback(&st, reasonRequested, now)
	st.requested(cur)
	if err := u.saveState(st); err != nil {
		return false, true, err
	}
	if u.o.PinFile != "" {
		rec.UntilUnix, rec.Taken = until, append(rec.Taken, cur)
		if err := u.writeBack(rec); err != nil {
			u.o.Log.Warn("cannot record the rollback for after a restart", "err", err)
		}
	}
	u.removePin(st.Report.ToVersion) // the version that was current, now rolled back
	u.pruneLocked(st)
	u.o.Log.Warn("rolling back on request", "to", ver)
	return true, true, nil
}
