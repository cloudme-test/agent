// Package limits enforces the owner's and the center's limits on the node:
// concurrency, allowed kinds, working hours, daily and monthly traffic, and the
// Go memory limit.
package limits

import (
	"encoding/json"
	"math"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/fsutil"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/settings"
	"go.cloud.me/test-agent/runtime/sysinfo"
)

// maxMB bounds every MiB value before it is shifted into bytes (value << 20), so
// a huge number from the center cannot wrap around to a negative byte count. It
// is the same bound the settings package puts on the owner's traffic caps.
const maxMB = int64(1) << 40

// Bounds on the center's mem_limit_mb. The gateway delivers it, and a GC limit
// of a few MiB would keep the collector running all the time, while a huge one
// would lift a router's protection. The center sends 256 for servers and 48 for
// routers.
const (
	minCenterMemMB = 32
	maxCenterMemMB = 4096
	// routerCenterMemFactor bounds the center's value on a router to this many
	// times the platform default (48 MiB: at most 192 MiB).
	routerCenterMemFactor = 4
)

// Options configures Limits.
type Options struct {
	Profile   platform.Profile
	Settings  settings.Settings
	StorePath string // traffic counters (JSON)
	Now       func() time.Time
}

type counters struct {
	Day        string `json:"day"`
	DayBytes   int64  `json:"day_bytes"`
	Month      string `json:"month"`
	MonthBytes int64  `json:"month_bytes"`
}

// Limits is safe for concurrent use.
type Limits struct {
	saveMu sync.Mutex // serializes Save: snapshot and write happen under it
	mu     sync.Mutex // guards everything below
	o      Options
	cfg    proto.NodeConfig
	c      counters
	ver    uint64 // bumped on every change of c
	saved  uint64 // value of ver that is on disk
}

// New loads the traffic counters from StorePath. A missing or corrupt file
// counts as zero (never a partial read); negative stored counts become 0.
func New(o Options) *Limits {
	if o.Now == nil {
		o.Now = time.Now
	}
	l := &Limits{o: o}
	if b, err := os.ReadFile(o.StorePath); err == nil {
		var c counters
		if json.Unmarshal(b, &c) == nil {
			c.DayBytes, c.MonthBytes = max(c.DayBytes, 0), max(c.MonthBytes, 0)
			l.c = c
		}
	}
	return l
}

// SetConfig applies a NodeConfig from the center.
func (l *Limits) SetConfig(c proto.NodeConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cfg = c
}

func minPositive(vals ...int64) int64 {
	var m int64
	for _, v := range vals {
		if v > 0 && (m == 0 || v < m) {
			m = v
		}
	}
	return m
}

// mbToBytes converts MiB to bytes, clamping the MiB value to maxMB first.
func mbToBytes(mb int64) int64 {
	return min(mb, maxMB) << 20
}

// MaxConcurrency returns the number of tasks that may run at once.
func (l *Limits) MaxConcurrency() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := minPositive(int64(l.o.Profile.DefaultMaxConcurrency), int64(l.cfg.MaxConcurrency), int64(l.o.Settings.MaxConcurrency))
	return int(max(n, 1))
}

func (l *Limits) local(t time.Time) time.Time {
	if off := l.o.Settings.UTCOffsetMin; off != nil {
		return t.In(time.FixedZone("owner", *off*60))
	}
	return t.In(time.Local)
}

// rollLocked starts a new day and/or month when the local date moved on.
//
// It only ever rolls forward (the new date sorts after the stored one; the
// fixed-width formats sort like the dates), and never while the clock is before
// sysinfo.MinPlausible: a router without an RTC boots at 1970 or at its
// firmware's build time, and every status write before NTP (the first one comes
// before the clock wait) would otherwise reset the counters and date them
// wrongly. Until the clock can be trusted the counters keep their stored day
// and month, and what is counted meanwhile is added to them.
func (l *Limits) rollLocked(now time.Time) {
	if now.Before(sysinfo.MinPlausible) {
		return
	}
	lt := l.local(now)
	day, month := lt.Format("2006-01-02"), lt.Format("2006-01")
	if day > l.c.Day {
		l.c.Day, l.c.DayBytes = day, 0
		l.ver++
	}
	if month > l.c.Month {
		l.c.Month, l.c.MonthBytes = month, 0
		l.ver++
	}
}

// inWindows reports whether t's minute of day is inside one of the valid windows
// in ws. Invalid windows are ignored; when no valid window is left there is no
// restriction.
func inWindows(ws []proto.TimeWindow, t time.Time) bool {
	m := t.Hour()*60 + t.Minute()
	restricted := false
	for _, w := range ws {
		if !w.Valid() {
			continue
		}
		restricted = true
		if w.Contains(m) {
			return true
		}
	}
	return !restricted
}

func (l *Limits) limitedByLocked() string {
	now := l.o.Now()
	l.rollLocked(now)
	centerTZ := time.FixedZone("center", l.cfg.WindowUTCOffsetMin*60)
	if !inWindows(l.o.Settings.ActiveWindows, l.local(now)) || !inWindows(l.cfg.ActiveWindows, now.In(centerTZ)) {
		return proto.LimitOffHours
	}
	if c := minPositive(l.o.Settings.TrafficDayMB, l.cfg.TrafficDayMB); c > 0 && l.c.DayBytes >= mbToBytes(c) {
		return proto.LimitTrafficDay
	}
	if c := minPositive(l.o.Settings.TrafficMonthMB, l.cfg.TrafficMonthMB); c > 0 && l.c.MonthBytes >= mbToBytes(c) {
		return proto.LimitTrafficMonth
	}
	return ""
}

// LimitedBy reports why the node refuses new tasks, "" if it does not.
func (l *Limits) LimitedBy() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limitedByLocked()
}

// Check decides whether a task of kind may start now. Concurrency is checked by
// the task manager.
func (l *Limits) Check(kind proto.Kind) (proto.ErrorCode, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.cfg.Allows(kind) {
		return proto.CodeUnsupported, "kind not allowed by the center"
	}
	if l.o.Settings.AllowedKinds != nil && !slices.Contains(l.o.Settings.AllowedKinds, kind) {
		return proto.CodeUnsupported, "kind disabled by the node owner"
	}
	if why := l.limitedByLocked(); why != "" {
		return proto.CodeNodeLimit, why
	}
	return "", ""
}

// AddTraffic counts bytes used by a finished task.
func (l *Limits) AddTraffic(n int64) {
	if n <= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rollLocked(l.o.Now())
	l.c.DayBytes += n
	l.c.MonthBytes += n
	l.ver++
}

// Traffic returns the bytes counted in the current local day and month.
func (l *Limits) Traffic() (day, month int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rollLocked(l.o.Now())
	return l.c.DayBytes, l.c.MonthBytes
}

// Save writes the counters if they changed since the last successful save. A
// failed write is not forgotten: the next Save tries again. Concurrent Saves are
// serialized, so an older snapshot never overwrites a newer one.
func (l *Limits) Save() error {
	l.saveMu.Lock()
	defer l.saveMu.Unlock()
	l.mu.Lock()
	if l.ver == l.saved {
		l.mu.Unlock()
		return nil
	}
	snap, ver := l.c, l.ver
	l.mu.Unlock()
	b, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(l.o.StorePath, b, 0o600); err != nil {
		return err
	}
	l.mu.Lock()
	l.saved = ver // changes made during the write keep ver > saved
	l.mu.Unlock()
	return nil
}

// MemLimitBytes returns the Go memory limit to apply; 0 = none. Precedence is
// local > center > platform default. Unlike the traffic, window, concurrency and
// kind limits, which are owner limits where the stricter side wins, mem_limit_mb
// is a GC tuning knob: the owner's value is taken as is, even when it is larger
// than the center's. The center's value is held to minCenterMemMB ..
// maxCenterMemMB, and on a router to routerCenterMemFactor times the platform
// default.
func (l *Limits) MemLimitBytes() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	mb := int64(l.o.Profile.DefaultMemLimitMB)
	if c := int64(l.cfg.MemLimitMB); c > 0 {
		hi := int64(maxCenterMemMB)
		if l.o.Profile.Router && l.o.Profile.DefaultMemLimitMB > 0 {
			hi = min(hi, routerCenterMemFactor*int64(l.o.Profile.DefaultMemLimitMB))
		}
		mb = min(max(c, minCenterMemMB), hi)
	}
	if l.o.Settings.MemLimitMB > 0 {
		mb = int64(l.o.Settings.MemLimitMB)
	}
	return mbToBytes(max(mb, 0))
}

// ApplyMemLimit sets the Go soft memory limit unless GOMEMLIMIT was given
// explicitly. n <= 0 removes the limit. It reports whether it changed anything.
func ApplyMemLimit(n int64, getenv func(string) string) bool {
	if getenv("GOMEMLIMIT") != "" {
		return false
	}
	if n <= 0 {
		n = math.MaxInt64
	}
	debug.SetMemoryLimit(n)
	return true
}

// oomScore is how much more readily than others the kernel ends this process when the machine runs out of memory (0 is
// everybody's, 1000 the first of all).
const oomScore = 500

// YieldMemory makes this process one of the first the kernel ends when the machine runs out of memory: the agent is a
// guest, holds a few megabytes and is started again. Only what fills about half of the memory still goes before it. path
// is the process's oom_score_adj; raising it needs no privilege. A higher value, set by the owner, stays; a lower one is
// raised. An error means that nothing changed.
func YieldMemory(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if v, err := strconv.Atoi(strings.TrimSpace(string(b))); err != nil || v >= oomScore {
		return err
	}
	return os.WriteFile(path, []byte(strconv.Itoa(oomScore)), 0)
}
