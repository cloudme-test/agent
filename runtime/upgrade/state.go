// Package upgrade implements self-update: binaries are downloaded into a
// writable bin directory under versioned names, bin/state.json says which one
// runs, and a launcher in every start decides whether to exec it. Package
// manager owned files are never modified.
package upgrade

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/fsutil"
	"go.cloud.me/test-agent/runtime/sysinfo"
	"go.cloud.me/test-agent/version"
)

const (
	StateFile    = "state.json"
	EnvLaunched  = "CMT_LAUNCHED"
	MaxStarts    = 3
	BinaryPrefix = "cloudme-test-agent-"
	graceMs      = int64(time.Minute / time.Millisecond)
	// launchDeadline is how long after an install the launcher goes on starting a
	// version that has not reached welcome (Pending.DeadlineUnixMs). It is no
	// judgement of the version: that one watches its own health while it runs
	// (agent healthWatch), and MaxStarts ends a crash loop. The clock goes on while
	// nothing runs, on a phone that has gone to Wi-Fi, a machine that is off, a
	// router that waits for the time, and minutes would turn every such pause into
	// a rollback and a day without the version. The launcher is the package's
	// binary, however old, so the state has to say it.
	launchDeadline = 30 * 24 * time.Hour
	// RolledBackBlock is how long a rolled-back version is not installed again.
	RolledBackBlock = 24 * time.Hour
	// RollbackWindow is how long after an install a rollback frame may undo it:
	// rollback frames are not signed, and a gateway must not be able to send a
	// node back to an older version at will. A release pulled later than that is
	// replaced by a newer one instead; the console's rollback reaches only nodes
	// that installed it within the window.
	RollbackWindow = 7 * 24 * time.Hour
	// maxBlocked bounds State.Blocked; the oldest entries go first.
	maxBlocked = 32
	// maxRequestedRollbacks bounds State.RequestedRollbacks.
	maxRequestedRollbacks = 16
)

// Binary is one installed agent binary.
type Binary struct {
	Version string `json:"version"`
	Path    string `json:"path"`
}

// Pending is an installed upgrade that has not reached welcome yet.
type Pending struct {
	Version        string `json:"version"`
	FromVersion    string `json:"from_version"`
	SHA256         string `json:"sha256"`
	URL            string `json:"url"`
	DeadlineUnixMs int64  `json:"deadline_unix_ms"`
	Starts         int    `json:"starts"`
	// ExcusedMs is how long this version was without a line to use, which did not count
	// against it (Upgrader.Excuse). An older launcher that writes the state drops it.
	ExcusedMs int64 `json:"excused_ms,omitempty"`
}

// Blocked is a version that must not be installed before UntilUnixMs: from
// any URL when URL is "" (a rolled-back version), else from that URL only (a
// download that failed: the URL is not signed, and a wrong one must not keep
// the release itself off the node). An older agent ignores URL and treats the
// entry as a block of the whole version.
//
// A block recorded while the wall clock was implausible (a router that has not
// synced yet, see sysinfo.MinPlausible) has no usable deadline: it is stored as
// ForMs, the length of the block, and holds regardless of the clock until
// State.Reanchor turns it into a deadline once the clock can be trusted.
// Without that, a crash-loop rollback at boot would record a deadline in 1970
// that is long past by the time NTP syncs, and the gateway would push the bad
// version again.
type Blocked struct {
	Version     string `json:"version"`
	URL         string `json:"url,omitempty"`
	UntilUnixMs int64  `json:"until_unix_ms"`
	ForMs       int64  `json:"for_ms,omitempty"`
}

// State is bin/state.json. Its format must stay readable by older agents: a
// package binary of any older version may be the launcher that reads it, and
// encoding/json ignores keys it does not know.
type State struct {
	Format   int                  `json:"format"`
	Current  *Binary              `json:"current,omitempty"`
	Previous *Binary              `json:"previous,omitempty"`
	Pending  *Pending             `json:"pending,omitempty"`
	Report   *proto.UpgradeReport `json:"report,omitempty"`
	Blocked  []Blocked            `json:"blocked,omitempty"`
	// RollbackUntilUnixMs ends the window in which a rollback frame may undo
	// the current upgrade: the install sets it to RollbackWindow after the
	// install (agent wall clock), a rollback clears it. 0 (also in a state an
	// older agent wrote): no rollback frame is accepted.
	RollbackUntilUnixMs int64 `json:"rollback_until_unix_ms,omitempty"`
	// RequestedRollbacks lists the versions a rollback frame has undone, the
	// newest last (at most maxRequestedRollbacks). Such a version is never
	// rolled back on request again: the console never offers a version again
	// after it rolled it back, so a second rollback can only come from a
	// gateway that should not send it.
	RequestedRollbacks []string `json:"requested_rollbacks,omitempty"`
	// TakenBack is the launcher's own version when a rollback frame has taken it
	// back and an older one was fetched in its place (takeback.go): that launcher
	// alone starts a version older than itself.
	TakenBack string `json:"taken_back,omitempty"`
}

// requested notes that a rollback frame has undone ver.
func (s *State) requested(ver string) {
	s.RequestedRollbacks = append(s.RequestedRollbacks, ver)
	s.RequestedRollbacks = s.RequestedRollbacks[max(0, len(s.RequestedRollbacks)-maxRequestedRollbacks):]
}

// sameVersion reports whether a and b are the same version: "1.2.3" and
// "v1.2.3" are (versions are only compared with version.Compare). Strings that
// do not parse are compared as strings.
func sameVersion(a, b string) bool {
	c, err := version.Compare(a, b)
	if err != nil {
		return a == b
	}
	return c == 0
}

// clone returns a copy of s that shares no memory with it.
func (s State) clone() State {
	if s.Current != nil {
		c := *s.Current
		s.Current = &c
	}
	if s.Previous != nil {
		p := *s.Previous
		s.Previous = &p
	}
	if s.Pending != nil {
		p := *s.Pending
		s.Pending = &p
	}
	if s.Report != nil {
		r := *s.Report
		s.Report = &r
	}
	s.Blocked = slices.Clone(s.Blocked)
	s.RequestedRollbacks = slices.Clone(s.RequestedRollbacks)
	return s
}

// Block refuses version from every URL until now+d (keeping a later existing
// deadline) and drops the entries that expired at now. When now is before
// sysinfo.MinPlausible the deadline cannot be computed; the block is recorded
// as a length (Blocked.ForMs) and holds until Reanchor. At most maxBlocked
// entries are kept: the oldest other ones are dropped first.
//
// Block builds a new Blocked slice: copies of s made before the call are not
// modified.
func (s *State) Block(version string, now time.Time, d time.Duration) {
	s.BlockURL(version, "", now, d)
}

// BlockURL is Block for version from url only ("" is every URL).
func (s *State) BlockURL(version, url string, now time.Time, d time.Duration) {
	nowMs := now.UnixMilli()
	target := Blocked{Version: version, URL: url}
	kept := make([]Blocked, 0, len(s.Blocked)+1)
	for _, b := range s.Blocked {
		switch {
		case sameVersion(b.Version, version) && b.URL == url:
			target.UntilUnixMs = max(target.UntilUnixMs, b.UntilUnixMs)
			target.ForMs = max(target.ForMs, b.ForMs)
		case b.ForMs > 0 || b.UntilUnixMs > nowMs:
			kept = append(kept, b)
		}
	}
	if now.Before(sysinfo.MinPlausible) {
		target.ForMs = max(target.ForMs, d.Milliseconds())
	} else {
		target.UntilUnixMs = max(target.UntilUnixMs, now.Add(d).UnixMilli())
	}
	if len(kept) >= maxBlocked {
		kept = kept[len(kept)-maxBlocked+1:]
	}
	s.Blocked = append(kept, target)
}

// IsBlocked reports whether version must not be installed at now from any
// URL. A block that is still waiting for Reanchor holds at any clock.
func (s State) IsBlocked(version string, now time.Time) bool {
	return slices.ContainsFunc(s.Blocked, func(b Blocked) bool {
		return b.URL == "" && b.inForce(version, now)
	})
}

// IsBlockedFrom reports whether version must not be installed from url at now:
// it is blocked from every URL or from this one.
func (s State) IsBlockedFrom(version, url string, now time.Time) bool {
	return slices.ContainsFunc(s.Blocked, func(b Blocked) bool {
		return (b.URL == "" || b.URL == url) && b.inForce(version, now)
	})
}

// failedURLs counts the URLs version is blocked from (not the blocks of the
// whole version) at now.
func (s State) failedURLs(version string, now time.Time) int {
	n := 0
	for _, b := range s.Blocked {
		if b.URL != "" && b.inForce(version, now) {
			n++
		}
	}
	return n
}

func (b Blocked) inForce(version string, now time.Time) bool {
	return sameVersion(b.Version, version) && (b.ForMs > 0 || now.UnixMilli() < b.UntilUnixMs)
}

// Reanchor turns the blocks recorded while the clock was implausible into
// deadlines of now+ForMs (never shortening an existing deadline) and reports
// whether anything changed. It does nothing unless now is plausible. The
// Upgrader calls it, and saves the state, once the clock is trustworthy.
func (s *State) Reanchor(now time.Time) bool {
	if now.Before(sysinfo.MinPlausible) || !slices.ContainsFunc(s.Blocked, func(b Blocked) bool { return b.ForMs > 0 }) {
		return false
	}
	blocked := slices.Clone(s.Blocked)
	for i, b := range blocked {
		if b.ForMs > 0 {
			blocked[i].UntilUnixMs = max(b.UntilUnixMs, now.UnixMilli()+b.ForMs)
			blocked[i].ForMs = 0
		}
	}
	s.Blocked = blocked
	return true
}

// maxStateBytes bounds what is read of state.json: maxBlocked entries with a URL
// each are the most it holds.
const maxStateBytes = 512 << 10

// LoadState reads binDir/state.json; a missing file is an empty state. The file
// has to be the agent's own (readOwnFile); whether binDir is safe is for the
// caller to ask (safeDir).
func LoadState(binDir string) (State, error) {
	b, err := readOwnFile(filepath.Join(binDir, StateFile), maxStateBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return State{Format: 1}, nil
	}
	if err != nil {
		return State{}, err
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return State{}, err
	}
	if s.Format == 0 {
		s.Format = 1
	}
	return s, nil
}

// SaveState writes binDir/state.json atomically.
func SaveState(binDir string, s State) error {
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	s.Format = 1
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(binDir, StateFile), append(b, '\n'), 0o644)
}

// Rollback makes the previous binary current again, records why and blocks
// the rolled-back version for RolledBackBlock.
func Rollback(s *State, reason string, now time.Time) {
	if s.Current == nil {
		return
	}
	s.Block(s.Current.Version, now, RolledBackBlock)
	from := ""
	switch {
	case s.Pending != nil:
		from = s.Pending.FromVersion
	case s.Previous != nil:
		from = s.Previous.Version
	}
	s.Report = &proto.UpgradeReport{FromVersion: from, ToVersion: s.Current.Version,
		Outcome: proto.UpgradeRolledBack, Reason: reason, AtUnixMs: now.UnixMilli()}
	s.Current, s.Previous, s.Pending = s.Previous, nil, nil
	s.RollbackUntilUnixMs = 0
}

// pendingCurrent is Pending when it is about the current binary, else nil.
func (s *State) pendingCurrent() *Pending {
	if s.Pending == nil || s.Current == nil || !sameVersion(s.Pending.Version, s.Current.Version) {
		return nil
	}
	return s.Pending
}

// over is why a version that awaits its welcome is not started once more, ""
// while it is.
func (p *Pending) over(now time.Time) string {
	switch {
	case p.Starts >= MaxStarts:
		return reasonCrashLoop
	case now.UnixMilli() > p.DeadlineUnixMs+graceMs:
		return reasonHealthTimeout
	}
	return ""
}

// LaunchDecision is the result of DecideLaunch.
type LaunchDecision struct {
	Exec    string // binary to exec; "" = keep running self
	State   State  // a copy: the State passed to DecideLaunch is never modified
	Changed bool   // State must be saved
}

// DecideLaunch applies the launcher rules (see Launch and the package doc). It
// does not modify s.
func DecideLaunch(s State, self Binary, now time.Time, exists func(string) bool) LaunchDecision {
	d := LaunchDecision{State: s.clone()}
	st := &d.State
	if st.Previous != nil && st.Previous.Path != self.Path && !exists(st.Previous.Path) {
		st.Previous, d.Changed = nil, true
	}
	for i := 0; i < 2; i++ { // at most one rollback, then decide again
		cur := st.Current
		if cur == nil || cur.Path == self.Path {
			return d
		}
		newer, err := version.Compare(cur.Version, self.Version)
		back := newer < 0 && st.TakenBack != "" && sameVersion(st.TakenBack, self.Version)
		usable := err == nil && (newer > 0 || back)
		p := st.pendingCurrent()
		if usable && p != nil {
			// Asked before whether the file is there: a rollback that could not be
			// saved has removed it (saveAndPrune), and is made up for here.
			if reason := p.over(now); reason != "" {
				Rollback(st, reason, now)
				d.Changed = true
				continue
			}
		}
		if !usable || !exists(cur.Path) {
			st.Current, st.Previous, st.Pending, st.TakenBack = nil, nil, nil, ""
			d.Changed = true
			return d
		}
		if p != nil {
			p.Starts++
			d.Changed = true
		}
		d.Exec = cur.Path
		return d
	}
	return d
}

// Prune removes binaries and partial downloads that s does not reference. A
// binary is matched by file name: the state may name it through a symlinked
// directory (or spell the directory differently from binDir), and deleting the
// binary that is about to be exec'd must never depend on that.
func Prune(binDir string, s State) { prune(binDir, s, nil) }

// prune is Prune that leaves alone the files for which skip (if not nil) says
// true: the Upgrader uses it to protect an install that is still in flight.
func prune(binDir string, s State, skip func(name string) bool) {
	keep := map[string]bool{}
	for _, b := range []*Binary{s.Current, s.Previous} {
		if b != nil {
			keep[filepath.Base(b.Path)] = true
		}
	}
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if (strings.HasPrefix(name, BinaryPrefix) || strings.HasPrefix(name, ".download-")) && !keep[name] &&
			(skip == nil || !skip(name)) {
			_ = os.Remove(filepath.Join(binDir, name))
		}
	}
}
