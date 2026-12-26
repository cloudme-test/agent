package limits

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/settings"
	"go.cloud.me/test-agent/runtime/sysinfo"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newLimits(t *testing.T, s settings.Settings, c *clock) (*Limits, string) {
	t.Helper()
	prof, _ := platform.For(proto.PlatformLinux)
	store := filepath.Join(t.TempDir(), "traffic.json")
	return New(Options{Profile: prof, Settings: s, StorePath: store, Now: c.now}), store
}

func offset(m int) *int { return &m }

func TestMaxConcurrency(t *testing.T) {
	c := &clock{time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
	l, _ := newLimits(t, settings.Settings{}, c)
	if l.MaxConcurrency() != 16 {
		t.Fatalf("default = %d", l.MaxConcurrency())
	}
	l.SetConfig(proto.NodeConfig{MaxConcurrency: 8})
	if l.MaxConcurrency() != 8 {
		t.Fatalf("center = %d", l.MaxConcurrency())
	}
	l2, _ := newLimits(t, settings.Settings{MaxConcurrency: 2}, c)
	l2.SetConfig(proto.NodeConfig{MaxConcurrency: 8})
	if l2.MaxConcurrency() != 2 {
		t.Fatalf("owner = %d", l2.MaxConcurrency())
	}
	l3, _ := newLimits(t, settings.Settings{MaxConcurrency: 64}, c)
	if l3.MaxConcurrency() != 16 {
		t.Fatalf("owner cannot exceed the platform default: %d", l3.MaxConcurrency())
	}
}

func TestKinds(t *testing.T) {
	c := &clock{time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
	l, _ := newLimits(t, settings.Settings{AllowedKinds: []proto.Kind{proto.KindHTTP, proto.KindPing}}, c)
	if code, _ := l.Check(proto.KindHTTP); code != "" {
		t.Fatalf("http: %s", code)
	}
	if code, _ := l.Check(proto.KindTrace); code != proto.CodeUnsupported {
		t.Fatalf("owner-disabled trace: %s", code)
	}
	l.SetConfig(proto.NodeConfig{AllowedKinds: []proto.Kind{proto.KindPing}})
	if code, _ := l.Check(proto.KindHTTP); code != proto.CodeUnsupported {
		t.Fatalf("center-disabled http: %s", code)
	}
	if code, _ := l.Check(proto.KindPing); code != "" {
		t.Fatalf("ping: %s", code)
	}
}

// A center that sends no list lets the node run every kind but those for
// official nodes only.
func TestKindsWithoutAList(t *testing.T) {
	c := &clock{time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
	l, _ := newLimits(t, settings.Settings{}, c)
	for _, cfg := range []proto.NodeConfig{{}, {AllowedKinds: []proto.Kind{}}} {
		l.SetConfig(cfg)
		for _, k := range proto.DefaultKinds() {
			if code, _ := l.Check(k); code != "" {
				t.Errorf("%s: %s", k, code)
			}
		}
		if code, _ := l.Check(proto.KindAPI); code != proto.CodeUnsupported {
			t.Errorf("api: %q", code)
		}
	}
	l.SetConfig(proto.NodeConfig{AllowedKinds: proto.AllKinds()})
	if code, _ := l.Check(proto.KindAPI); code != "" {
		t.Errorf("api, named: %s", code)
	}
}

func TestWindows(t *testing.T) {
	c := &clock{time.Date(2026, 12, 2, 16, 0, 0, 0, time.UTC)} // 00:00 at +08:00
	l, _ := newLimits(t, settings.Settings{UTCOffsetMin: offset(480),
		ActiveWindows: []proto.TimeWindow{{StartMin: 480, EndMin: 1380}}}, c)
	if code, _ := l.Check(proto.KindPing); code != proto.CodeNodeLimit || l.LimitedBy() != proto.LimitOffHours {
		t.Fatalf("midnight local: %s / %s", code, l.LimitedBy())
	}
	c.t = time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC) // 09:00 at +08:00
	if code, _ := l.Check(proto.KindPing); code != "" {
		t.Fatalf("09:00 local: %s", code)
	}
	// The center window is evaluated at its own offset: 01:00Z is minute 60 at UTC.
	l.SetConfig(proto.NodeConfig{ActiveWindows: []proto.TimeWindow{{StartMin: 0, EndMin: 60}}})
	if l.LimitedBy() != proto.LimitOffHours {
		t.Fatalf("outside center window: %q", l.LimitedBy())
	}
	l.SetConfig(proto.NodeConfig{ActiveWindows: []proto.TimeWindow{{StartMin: 0, EndMin: 61}}})
	if l.LimitedBy() != "" {
		t.Fatalf("inside both windows: %q", l.LimitedBy())
	}
}

func TestTraffic(t *testing.T) {
	c := &clock{time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
	l, store := newLimits(t, settings.Settings{TrafficDayMB: 1, UTCOffsetMin: offset(0)}, c)
	l.SetConfig(proto.NodeConfig{TrafficMonthMB: 2})
	l.AddTraffic(1 << 20)
	if code, _ := l.Check(proto.KindPing); code != proto.CodeNodeLimit || l.LimitedBy() != proto.LimitTrafficDay {
		t.Fatalf("day cap: %s / %s", code, l.LimitedBy())
	}
	c.t = c.t.Add(24 * time.Hour)
	if l.LimitedBy() != "" {
		t.Fatalf("next day: %q", l.LimitedBy())
	}
	l.AddTraffic(1 << 20)
	if l.LimitedBy() != proto.LimitTrafficDay {
		t.Fatalf("day cap again: %q", l.LimitedBy())
	}
	day, month := l.Traffic()
	if day != 1<<20 || month != 2<<20 {
		t.Fatalf("traffic = %d %d", day, month)
	}
	c.t = c.t.Add(24 * time.Hour)
	if l.LimitedBy() != proto.LimitTrafficMonth {
		t.Fatalf("month cap: %q", l.LimitedBy())
	}
	if err := l.Save(); err != nil {
		t.Fatal(err)
	}
	prof, _ := platform.For(proto.PlatformLinux)
	again := New(Options{Profile: prof, Settings: settings.Settings{UTCOffsetMin: offset(0)}, StorePath: store, Now: c.now})
	if _, m := again.Traffic(); m != 2<<20 {
		t.Fatalf("reloaded month = %d", m)
	}
	c.t = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if d, m := again.Traffic(); d != 0 || m != 0 {
		t.Fatalf("new month = %d %d", d, m)
	}
}

func TestMemLimit(t *testing.T) {
	c := &clock{time.Now()}
	router, _ := platform.For(proto.PlatformOpenWrt)
	l := New(Options{Profile: router, StorePath: filepath.Join(t.TempDir(), "t.json"), Now: c.now})
	if l.MemLimitBytes() != 48<<20 {
		t.Fatalf("router default = %d", l.MemLimitBytes())
	}
	l.SetConfig(proto.NodeConfig{MemLimitMB: 64})
	if l.MemLimitBytes() != 64<<20 {
		t.Fatalf("center = %d", l.MemLimitBytes())
	}
	owner := New(Options{Profile: router, Settings: settings.Settings{MemLimitMB: 32},
		StorePath: filepath.Join(t.TempDir(), "t.json"), Now: c.now})
	owner.SetConfig(proto.NodeConfig{MemLimitMB: 64})
	if owner.MemLimitBytes() != 32<<20 {
		t.Fatalf("owner = %d", owner.MemLimitBytes())
	}
	if ApplyMemLimit(1<<30, func(k string) string {
		if k == "GOMEMLIMIT" {
			return "100MiB"
		}
		return ""
	}) {
		t.Fatal("explicit GOMEMLIMIT was overridden")
	}
}

// Windows that are not Valid (ends outside 0..1439) must neither restrict nor
// release: an invalid window is dropped, and a side whose windows are all
// invalid has no restriction at all.
func TestInvalidWindowsIgnored(t *testing.T) {
	win := func(ws ...proto.TimeWindow) []proto.TimeWindow { return ws }
	off := proto.LimitOffHours
	cases := []struct {
		name          string
		center, local []proto.TimeWindow
		h, m          int
		want          string
	}{
		// {-1,10} would "never" match at 12:00 and "accidentally" match 00:05;
		// {0,2000} would match everything.
		{"center only {-1,10}, noon", win(proto.TimeWindow{StartMin: -1, EndMin: 10}), nil, 12, 0, ""},
		{"center only {-1,10}, 00:05", win(proto.TimeWindow{StartMin: -1, EndMin: 10}), nil, 0, 5, ""},
		{"center only {0,2000}, noon", win(proto.TimeWindow{StartMin: 0, EndMin: 2000}), nil, 12, 0, ""},
		{"center all invalid", win(proto.TimeWindow{StartMin: -1, EndMin: 10}, proto.TimeWindow{StartMin: 0, EndMin: 2000}), nil, 12, 0, ""},
		{"center valid + invalid {0,2000} is not 'always'", win(proto.TimeWindow{StartMin: 0, EndMin: 60}, proto.TimeWindow{StartMin: 0, EndMin: 2000}), nil, 12, 0, off},
		{"center valid + invalid {-1,10} must not match 00:05", win(proto.TimeWindow{StartMin: 600, EndMin: 800}, proto.TimeWindow{StartMin: -1, EndMin: 10}), nil, 0, 5, off},
		{"center valid + invalid, inside the valid one", win(proto.TimeWindow{StartMin: 600, EndMin: 800}, proto.TimeWindow{StartMin: -1, EndMin: 10}), nil, 12, 0, ""},
		{"center valid + invalid, outside the valid one", win(proto.TimeWindow{StartMin: 600, EndMin: 800}, proto.TimeWindow{StartMin: -1, EndMin: 10}), nil, 20, 0, off},
		{"center whole day {600,600} is valid", win(proto.TimeWindow{StartMin: 600, EndMin: 600}), nil, 3, 0, ""},
		// Same rules for the owner's windows.
		{"local only {-1,10}, noon", nil, win(proto.TimeWindow{StartMin: -1, EndMin: 10}), 12, 0, ""},
		{"local only {-1,10}, 00:05", nil, win(proto.TimeWindow{StartMin: -1, EndMin: 10}), 0, 5, ""},
		{"local only {0,2000}", nil, win(proto.TimeWindow{StartMin: 0, EndMin: 2000}), 12, 0, ""},
		{"local valid + invalid {0,2000} is not 'always'", nil, win(proto.TimeWindow{StartMin: 0, EndMin: 60}, proto.TimeWindow{StartMin: 0, EndMin: 2000}), 12, 0, off},
		{"local valid + invalid {-1,10} must not match 00:05", nil, win(proto.TimeWindow{StartMin: 600, EndMin: 800}, proto.TimeWindow{StartMin: -1, EndMin: 10}), 0, 5, off},
		{"local valid + invalid, inside the valid one", nil, win(proto.TimeWindow{StartMin: 600, EndMin: 800}, proto.TimeWindow{StartMin: -1, EndMin: 10}), 12, 0, ""},
		// An all-invalid side does not release a valid restriction on the other side.
		{"center all invalid, local valid restricts", win(proto.TimeWindow{StartMin: -1, EndMin: 10}), win(proto.TimeWindow{StartMin: 600, EndMin: 800}), 0, 5, off},
		{"local all invalid, center valid restricts", win(proto.TimeWindow{StartMin: 600, EndMin: 800}), win(proto.TimeWindow{StartMin: 0, EndMin: 2000}), 0, 5, off},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &clock{time.Date(2026, 12, 2, tc.h, tc.m, 0, 0, time.UTC)}
			l, _ := newLimits(t, settings.Settings{UTCOffsetMin: offset(0), ActiveWindows: tc.local}, c)
			l.SetConfig(proto.NodeConfig{ActiveWindows: tc.center})
			if got := l.LimitedBy(); got != tc.want {
				t.Fatalf("LimitedBy = %q, want %q", got, tc.want)
			}
			code, _ := l.Check(proto.KindPing)
			if (tc.want == "") != (code == "") || (tc.want != "" && code != proto.CodeNodeLimit) {
				t.Fatalf("Check = %q, LimitedBy want %q", code, tc.want)
			}
		})
	}
}

// NodeConfig numbers come over the wire. A huge value must neither wrap into a
// negative byte count (which would limit the node forever) nor into a negative
// memory limit.
func TestHugeValuesDoNotOverflow(t *testing.T) {
	c := &clock{time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
	clamped := min(int64(math.MaxInt), int64(1)<<40) << 20 // MaxInt is 32 bits wide on armv7/mips
	centerClamped := int64(4096) << 20                     // the center's value has its own bounds
	center, _ := newLimits(t, settings.Settings{UTCOffsetMin: offset(0)}, c)
	center.SetConfig(proto.NodeConfig{TrafficDayMB: math.MaxInt64, TrafficMonthMB: math.MaxInt64, MemLimitMB: math.MaxInt})
	owner, _ := newLimits(t, settings.Settings{UTCOffsetMin: offset(0),
		TrafficDayMB: math.MaxInt64, TrafficMonthMB: math.MaxInt64, MemLimitMB: math.MaxInt}, c)
	for name, l := range map[string]*Limits{"center": center, "owner": owner} {
		l.AddTraffic(1 << 20)
		if code, why := l.Check(proto.KindPing); code != "" || l.LimitedBy() != "" {
			t.Errorf("%s: a huge cap limited the node after 1 MiB: %q %q (%q)", name, code, l.LimitedBy(), why)
		}
		want := clamped
		if name == "center" {
			want = centerClamped
		}
		if got := l.MemLimitBytes(); got != want {
			t.Errorf("%s: MemLimitBytes = %d, want %d", name, got, want)
		}
	}
	// Nonsense (negative) values from the center are "unset", not a limit.
	neg, _ := newLimits(t, settings.Settings{UTCOffsetMin: offset(0)}, c)
	neg.SetConfig(proto.NodeConfig{TrafficDayMB: -1, TrafficMonthMB: math.MinInt64, MemLimitMB: -5, MaxConcurrency: -3})
	neg.AddTraffic(1 << 20)
	if neg.LimitedBy() != "" || neg.MemLimitBytes() != 0 || neg.MaxConcurrency() != 16 {
		t.Fatalf("negative center values: limited %q, mem %d, conc %d", neg.LimitedBy(), neg.MemLimitBytes(), neg.MaxConcurrency())
	}
}

func TestCorruptCounterFile(t *testing.T) {
	c := &clock{time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
	prof, _ := platform.For(proto.PlatformLinux)
	cases := []struct {
		name, content    string
		wantDay, wantMon int64
	}{
		{"valid file", `{"day":"2026-12-02","day_bytes":3,"month":"2026-12","month_bytes":7}`, 3, 7},
		{"valid day, garbage field", `{"day":"2026-12-02","day_bytes":"x","month":"2026-12","month_bytes":5}`, 0, 0},
		{"valid day, garbage month", `{"day":"2026-12-02","day_bytes":9,"month":42,"month_bytes":5}`, 0, 0},
		{"truncated", `{"day":"2026-12-02","day_bytes":100,"month":"2026-12","month_by`, 0, 0},
		{"trailing garbage", `{"day":"2026-12-02","day_bytes":9,"month":"2026-12","month_bytes":9}x`, 0, 0},
		{"not an object", `[1,2]`, 0, 0},
		{"empty", ``, 0, 0},
		{"negative", `{"day":"2026-12-02","day_bytes":-5,"month":"2026-12","month_bytes":-7}`, 0, 0},
		{"one negative", `{"day":"2026-12-02","day_bytes":-5,"month":"2026-12","month_bytes":7}`, 0, 7},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := filepath.Join(t.TempDir(), "traffic.json")
			if err := os.WriteFile(store, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			l := New(Options{Profile: prof, Settings: settings.Settings{UTCOffsetMin: offset(0)}, StorePath: store, Now: c.now})
			if d, m := l.Traffic(); d != tc.wantDay || m != tc.wantMon {
				t.Fatalf("Traffic = %d %d, want %d %d", d, m, tc.wantDay, tc.wantMon)
			}
		})
	}
}

func TestSaveOnlyWhenChanged(t *testing.T) {
	c := &clock{time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
	l, store := newLimits(t, settings.Settings{UTCOffsetMin: offset(0)}, c)
	if err := l.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store); !os.IsNotExist(err) {
		t.Fatalf("unchanged counters were written (stat err %v)", err)
	}
	l.AddTraffic(10)
	if err := l.Save(); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(store)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", fi.Mode().Perm())
	}
	if err := os.Remove(store); err != nil {
		t.Fatal(err)
	}
	if err := l.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store); !os.IsNotExist(err) {
		t.Fatalf("saved again without a change (stat err %v)", err)
	}
}

// A failed write must not lose the change: the next Save retries.
func TestSaveFailureIsRetried(t *testing.T) {
	c := &clock{time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
	prof, _ := platform.For(proto.PlatformLinux)
	dir := filepath.Join(t.TempDir(), "state") // does not exist yet
	store := filepath.Join(dir, "traffic.json")
	opts := Options{Profile: prof, Settings: settings.Settings{UTCOffsetMin: offset(0)}, StorePath: store, Now: c.now}
	l := New(opts)
	l.AddTraffic(5)
	if err := l.Save(); err == nil {
		t.Fatal("Save into a missing directory succeeded")
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := l.Save(); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if d, m := New(opts).Traffic(); d != 5 || m != 5 {
		t.Fatalf("after retry on disk: %d %d, want 5 5", d, m)
	}
}

// Concurrent Saves are serialized: an older snapshot never overwrites a newer one.
func TestConcurrentSaveKeepsNewest(t *testing.T) {
	c := &clock{time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
	prof, _ := platform.For(proto.PlatformLinux)
	store := filepath.Join(t.TempDir(), "traffic.json")
	opts := Options{Profile: prof, Settings: settings.Settings{UTCOffsetMin: offset(0)}, StorePath: store, Now: c.now}
	l := New(opts)
	const workers, rounds = 8, 40
	var wg sync.WaitGroup
	for g := 0; g < workers; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				l.AddTraffic(1)
				if err := l.Save(); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if err := l.Save(); err != nil {
		t.Fatal(err)
	}
	if d, m := l.Traffic(); d != workers*rounds || m != workers*rounds {
		t.Fatalf("in memory: %d %d", d, m)
	}
	if d, m := New(opts).Traffic(); d != workers*rounds || m != workers*rounds {
		t.Fatalf("on disk: %d %d, want %d", d, m, workers*rounds)
	}
}

func TestApplyMemLimit(t *testing.T) {
	prev := debug.SetMemoryLimit(-1) // a negative argument only reads the limit
	t.Cleanup(func() { debug.SetMemoryLimit(prev) })
	unset := func(string) string { return "" }
	explicit := func(k string) string {
		if k == "GOMEMLIMIT" {
			return "100MiB"
		}
		return ""
	}
	current := func() int64 { return debug.SetMemoryLimit(-1) }

	if ApplyMemLimit(512<<20, explicit) || current() != prev {
		t.Fatalf("explicit GOMEMLIMIT: changed anything (limit %d, was %d)", current(), prev)
	}
	if ApplyMemLimit(0, explicit) || current() != prev {
		t.Fatalf("explicit GOMEMLIMIT with n=0 changed the limit (%d, was %d)", current(), prev)
	}
	if !ApplyMemLimit(512<<20, unset) || current() != 512<<20 {
		t.Fatalf("unset: limit = %d, want %d", current(), int64(512<<20))
	}
	if !ApplyMemLimit(0, unset) || current() != math.MaxInt64 {
		t.Fatalf("n = 0 must remove the limit: %d", current())
	}
	ApplyMemLimit(256<<20, unset)
	if !ApplyMemLimit(-5, unset) || current() != math.MaxInt64 {
		t.Fatalf("n < 0 must remove the limit: %d", current())
	}
}

// storeCounters writes a traffic counter file as an earlier run would have.
func storeCounters(t *testing.T, store string, c counters) {
	t.Helper()
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func loadCounters(t *testing.T, store string) counters {
	t.Helper()
	b, err := os.ReadFile(store)
	if err != nil {
		t.Fatal(err)
	}
	var c counters
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// A router without an RTC boots at 1970 (or at its firmware's build time). Its
// counters must survive that: the day and the month only ever roll forward, and
// never at a clock before sysinfo.MinPlausible.
func TestTrafficRollsOnlyForward(t *testing.T) {
	stored := counters{Day: "2027-01-05", DayBytes: 5 << 20, Month: "2027-01", MonthBytes: 50 << 20}
	open := func(t *testing.T, now time.Time) (*Limits, *clock, string) {
		c := &clock{now}
		prof, _ := platform.For(proto.PlatformLinux)
		store := filepath.Join(t.TempDir(), "traffic.json")
		storeCounters(t, store, stored)
		return New(Options{Profile: prof, Settings: settings.Settings{UTCOffsetMin: offset(0)}, StorePath: store, Now: c.now}), c, store
	}
	at := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 12, 0, 0, 0, time.UTC) }

	t.Run("clock at 1970", func(t *testing.T) {
		l, _, store := open(t, time.Unix(0, 0).UTC())
		if d, m := l.Traffic(); d != 5<<20 || m != 50<<20 {
			t.Fatalf("traffic at 1970 = %d %d, want the stored counters", d, m)
		}
		_ = l.LimitedBy()
		l.AddTraffic(1 << 20) // counted into the stored day
		if err := l.Save(); err != nil {
			t.Fatal(err)
		}
		if got := loadCounters(t, store); got.Day != "2027-01-05" || got.Month != "2027-01" ||
			got.DayBytes != 6<<20 || got.MonthBytes != 51<<20 {
			t.Fatalf("saved %+v, want the stored date with the new bytes added", got)
		}
	})
	t.Run("clock just before MinPlausible", func(t *testing.T) {
		l, _, _ := open(t, sysinfo.MinPlausible.Add(-time.Second))
		if d, m := l.Traffic(); d != 5<<20 || m != 50<<20 {
			t.Fatalf("traffic = %d %d, want the stored counters", d, m)
		}
	})
	t.Run("clock backwards", func(t *testing.T) {
		l, _, store := open(t, at(2027, 1, 4))
		if d, m := l.Traffic(); d != 5<<20 || m != 50<<20 {
			t.Fatalf("traffic a day back = %d %d, want the stored counters", d, m)
		}
		if err := l.Save(); err != nil {
			t.Fatal(err)
		}
		if got := loadCounters(t, store); got != stored {
			t.Fatalf("saved %+v, want %+v", got, stored)
		}
		l2, _, _ := open(t, at(2026, 12, 31)) // the previous month
		if d, m := l2.Traffic(); d != 5<<20 || m != 50<<20 {
			t.Fatalf("traffic a month back = %d %d, want the stored counters", d, m)
		}
	})
	t.Run("next day", func(t *testing.T) {
		l, _, _ := open(t, at(2027, 1, 6))
		if d, m := l.Traffic(); d != 0 || m != 50<<20 {
			t.Fatalf("traffic the next day = %d %d, want 0 and the month kept", d, m)
		}
	})
	t.Run("next month", func(t *testing.T) {
		l, c, _ := open(t, at(2027, 1, 31))
		if d, m := l.Traffic(); d != 0 || m != 50<<20 {
			t.Fatalf("traffic on the last day = %d %d", d, m)
		}
		l.AddTraffic(1 << 20)
		c.t = at(2027, 2, 1)
		if d, m := l.Traffic(); d != 0 || m != 0 {
			t.Fatalf("traffic in the next month = %d %d, want 0 0", d, m)
		}
		// And back to 1970 (a reboot without RTC): nothing is reset again.
		l.AddTraffic(1 << 20)
		c.t = time.Unix(0, 0).UTC()
		if d, m := l.Traffic(); d != 1<<20 || m != 1<<20 {
			t.Fatalf("traffic after the clock fell back = %d %d", d, m)
		}
	})
	t.Run("fresh install at 1970", func(t *testing.T) {
		c := &clock{time.Unix(0, 0).UTC()}
		l, store := newLimits(t, settings.Settings{UTCOffsetMin: offset(0)}, c)
		l.AddTraffic(1 << 20)
		_ = l.LimitedBy()
		if err := l.Save(); err != nil {
			t.Fatal(err)
		}
		if got := loadCounters(t, store); got.Day != "" || got.Month != "" {
			t.Fatalf("saved %+v: a 1970 date was stored", got)
		}
		c.t = at(2027, 1, 5) // NTP: the bytes counted before belong to an unknown day
		if d, m := l.Traffic(); d != 0 || m != 0 {
			t.Fatalf("traffic after the clock came = %d %d", d, m)
		}
	})
}

// The mem_limit_mb from the center is a GC knob the gateway can set. A tiny
// value would keep the GC running all the time, a huge one would lift the
// router's protection. The center's value is held to [32, 4096] MiB, and on a
// router to at most four times the platform default (192 MiB); what the
// server sends (48 for routers, 256 for servers) is kept. The owner's own
// value is taken as it is.
func TestCenterMemLimitIsClamped(t *testing.T) {
	c := &clock{time.Now()}
	router, _ := platform.For(proto.PlatformOpenWrt)
	server, _ := platform.For(proto.PlatformLinux)
	for _, tc := range []struct {
		name   string
		prof   platform.Profile
		center int
		owner  int
		want   int64
	}{
		{"router default", router, 0, 0, 48},
		{"router center 48", router, 48, 0, 48},
		{"router center 1", router, 1, 0, 32},
		{"router center huge", router, 1 << 30, 0, 192},
		{"server center 256", server, 256, 0, 256},
		{"server center 1", server, 1, 0, 32},
		{"server center huge", server, 1 << 30, 0, 4096},
		{"owner small", router, 1 << 30, 8, 8},
		{"owner large", server, 1, 100000, 100000},
	} {
		l := New(Options{Profile: tc.prof, Settings: settings.Settings{MemLimitMB: tc.owner},
			StorePath: filepath.Join(t.TempDir(), "t.json"), Now: c.now})
		l.SetConfig(proto.NodeConfig{MemLimitMB: tc.center})
		if got := l.MemLimitBytes(); got != tc.want<<20 {
			t.Errorf("%s: MemLimitBytes = %d MiB, want %d", tc.name, got>>20, tc.want)
		}
	}
}

func TestYieldMemory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oom_score_adj")
	for _, c := range []struct{ before, after string }{{"0\n", "500"}, {"-1000\n", "500"}, {"200\n", "500"}, {"500\n", "500\n"}, {"900\n", "900\n"}} {
		if err := os.WriteFile(path, []byte(c.before), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := YieldMemory(path); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(path); string(b) != c.after {
			t.Errorf("%q became %q, want %q", c.before, b, c.after)
		}
	}
	if YieldMemory(filepath.Join(t.TempDir(), "none")) == nil {
		t.Error("a system without the file: no error")
	}
}
