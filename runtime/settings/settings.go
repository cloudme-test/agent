// Package settings reads the owner's local settings: a KEY=VALUE file
// (agent.conf) overridden by environment variables of the same names.
package settings

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"go.cloud.me/test-agent/proto"
)

// maxTrafficMB is the largest accepted CMT_TRAFFIC_DAY_MB / CMT_TRAFFIC_MONTH_MB
// (MiB, about 1 EiB: far above any real cap). It keeps the MiB -> bytes
// conversion (value << 20) inside int64.
const maxTrafficMB = int64(1) << 40

// Settings are the owner's local choices. Zero numeric values mean "default".
type Settings struct {
	Token          string
	CenterURL      string
	FallbackURL    string
	ExtraCAFile    string
	Channel        string
	MaxConcurrency int
	TrafficDayMB   int64
	TrafficMonthMB int64
	AllowedKinds   []proto.Kind       // nil = every kind; empty = none (only unknown kinds listed)
	ActiveWindows  []proto.TimeWindow // nil = always
	UTCOffsetMin   *int               // nil = system time zone
	MemLimitMB     int
	ClockWait      time.Duration
	UpgradeHealth  time.Duration
	LogLevel       slog.Level
	RealLine       string   // "" off, "1", or the name of an interface (package egress)
	Warnings       []string // unknown keys in the file, unknown kinds in CMT_ALLOWED_KINDS
}

var keys = []string{
	"CMT_TOKEN", "CMT_CENTER", "CMT_FALLBACK_URL", "CMT_EXTRA_CA", "CMT_CHANNEL", "CMT_MAX_CONCURRENCY",
	"CMT_TRAFFIC_DAY_MB", "CMT_TRAFFIC_MONTH_MB", "CMT_ALLOWED_KINDS", "CMT_ACTIVE_HOURS", "CMT_TZ_OFFSET",
	"CMT_MEM_LIMIT_MB", "CMT_CLOCK_WAIT_SEC", "CMT_UPGRADE_HEALTH_SEC", "CMT_LOG_LEVEL",
	RealLineKey,
}

// RealLineKey is the setting for the option to use a Mac's own line although a VPN
// is on. A program that knows the option has this text in it: that is how the
// installer, and an agent asked to go back to an older one, tell.
const RealLineKey = "CMT_REAL_LINE"

// Load reads confFile (a missing file is fine; "" skips it) and then the
// environment. Unknown keys in the file and unknown kinds in CMT_ALLOWED_KINDS
// only add a warning; invalid values fail.
// The install token is CMT_TOKEN in the environment, else the Docker alias TOKEN
// in the environment, else CMT_TOKEN in the file.
//
// An environment variable set to the empty string counts as "not set": it does
// not clear a value from agent.conf. CMT_PLATFORM is not a settings key (the
// platform package reads it from the environment only), so it too is only an
// "unknown key" warning when it appears in the file.
func Load(confFile string, getenv func(string) string) (Settings, error) {
	raw := map[string]string{}
	var warnings []string
	if confFile != "" {
		if err := readFile(confFile, raw, &warnings); err != nil {
			return Settings{}, err
		}
	}
	for _, k := range keys {
		if v := getenv(k); v != "" {
			raw[k] = v
		}
	}
	// Docker alias: the token precedence is env CMT_TOKEN > env TOKEN > file
	// CMT_TOKEN, so `-e TOKEN=...` overrides agent.conf like every other
	// environment variable does.
	if getenv("CMT_TOKEN") == "" {
		if v := getenv("TOKEN"); v != "" {
			raw["CMT_TOKEN"] = v
		}
	}
	s, err := parse(raw)
	s.Warnings = append(warnings, s.Warnings...)
	return s, err
}

func readFile(path string, raw map[string]string, warnings *[]string) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	known := map[string]bool{}
	for _, k := range keys {
		known[k] = true
	}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("settings: %s:%d: want KEY=VALUE", path, n)
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		if !known[k] {
			*warnings = append(*warnings, fmt.Sprintf("%s:%d: unknown key %s ignored", path, n, k))
			continue
		}
		raw[k] = v
	}
	return sc.Err()
}

func parse(raw map[string]string) (Settings, error) {
	s := Settings{
		Token: raw["CMT_TOKEN"], CenterURL: "https://www.cloud.me", FallbackURL: "wss://agent.cloud.me/v1/ws",
		ExtraCAFile: raw["CMT_EXTRA_CA"], Channel: proto.ChannelStable,
		ClockWait: 10 * time.Minute, UpgradeHealth: 2 * time.Minute, LogLevel: slog.LevelInfo,
	}
	bad := func(k string, why string) (Settings, error) {
		return Settings{}, fmt.Errorf("settings: %s=%q: %s", k, raw[k], why)
	}
	if v := raw["CMT_CENTER"]; v != "" {
		if u, err := url.Parse(v); err != nil || u.Scheme != "https" || u.Hostname() == "" {
			return bad("CMT_CENTER", "must be an https URL")
		}
		s.CenterURL = strings.TrimRight(v, "/")
	}
	if v := raw["CMT_FALLBACK_URL"]; v != "" {
		if u, err := url.Parse(v); err != nil || u.Scheme != "wss" || u.Hostname() == "" {
			return bad("CMT_FALLBACK_URL", "must be a wss URL")
		}
		s.FallbackURL = v
	}
	if v := raw["CMT_CHANNEL"]; v != "" {
		if v != proto.ChannelStable && v != proto.ChannelBeta {
			return bad("CMT_CHANNEL", "must be stable or beta")
		}
		s.Channel = v
	}
	ints := []struct {
		key string
		dst *int64
	}{{"CMT_TRAFFIC_DAY_MB", &s.TrafficDayMB}, {"CMT_TRAFFIC_MONTH_MB", &s.TrafficMonthMB}}
	for _, it := range ints {
		if v := raw[it.key]; v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 || n > maxTrafficMB {
				return bad(it.key, "must be a non-negative integer ≤ 1099511627776")
			}
			*it.dst = n
		}
	}
	smallInts := []struct {
		key string
		dst *int
	}{{"CMT_MAX_CONCURRENCY", &s.MaxConcurrency}, {"CMT_MEM_LIMIT_MB", &s.MemLimitMB}}
	for _, it := range smallInts {
		if v := raw[it.key]; v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 1<<20 {
				return bad(it.key, "must be a non-negative integer")
			}
			*it.dst = n
		}
	}
	secs := []struct {
		key string
		dst *time.Duration
	}{{"CMT_CLOCK_WAIT_SEC", &s.ClockWait}, {"CMT_UPGRADE_HEALTH_SEC", &s.UpgradeHealth}}
	for _, it := range secs {
		if v := raw[it.key]; v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 86400 {
				return bad(it.key, "must be 0..86400 seconds")
			}
			*it.dst = time.Duration(n) * time.Second
		}
	}
	if v := raw[RealLineKey]; v != "" && v != "0" {
		if v != "1" && !macInterface(v) {
			return bad(RealLineKey, "must be 1, 0 or the name of an Ethernet or Wi-Fi interface such as en0")
		}
		s.RealLine = v
	}
	if v := raw["CMT_ALLOWED_KINDS"]; v != "" {
		// From 1.2 on, a kind this agent does not know is skipped with a
		// warning: a list written for a newer agent (or a LuCI page that
		// offers its kinds) must not stop an older one. The list still
		// restricts when nothing in it is known: it is then empty, not nil,
		// and allows no kind; it never turns into "every kind".
		s.AllowedKinds = []proto.Kind{}
		for _, part := range strings.Split(v, ",") {
			k := proto.Kind(strings.TrimSpace(part))
			if !k.Valid() {
				s.Warnings = append(s.Warnings, fmt.Sprintf("CMT_ALLOWED_KINDS: unknown kind %q ignored", k))
				continue
			}
			s.AllowedKinds = append(s.AllowedKinds, k)
		}
	}
	if v := raw["CMT_ACTIVE_HOURS"]; v != "" {
		w, err := ParseWindows(v)
		if err != nil {
			return bad("CMT_ACTIVE_HOURS", err.Error())
		}
		s.ActiveWindows = w
	}
	if v := raw["CMT_TZ_OFFSET"]; v != "" {
		off, err := ParseOffset(v)
		if err != nil {
			return bad("CMT_TZ_OFFSET", err.Error())
		}
		s.UTCOffsetMin = &off
	}
	if v := raw["CMT_LOG_LEVEL"]; v != "" {
		if err := s.LogLevel.UnmarshalText([]byte(v)); err != nil {
			return bad("CMT_LOG_LEVEL", "must be debug, info, warn or error")
		}
	}
	return s, nil
}

// ParseWindows parses "HH:MM-HH:MM[,HH:MM-HH:MM...]". 24:00 is accepted as an
// end and means midnight; "00:00-24:00" is the whole day. Equal endpoints
// ("08:00-08:00") are an error: proto.TimeWindow reads Start == End as the whole
// day, which would silently lift the restriction the owner meant to set.
func ParseWindows(s string) ([]proto.TimeWindow, error) {
	var out []proto.TimeWindow
	for _, part := range strings.Split(s, ",") {
		a, b, ok := strings.Cut(strings.TrimSpace(part), "-")
		if !ok {
			return nil, fmt.Errorf("window %q: want HH:MM-HH:MM", part)
		}
		start, err := clock(a)
		if err != nil {
			return nil, err
		}
		end, err := clock(b)
		if err != nil {
			return nil, err
		}
		if start == 1440 {
			return nil, fmt.Errorf("window %q: 24:00 can only end a window", part)
		}
		if start == end {
			return nil, fmt.Errorf("window %q: start and end are the same; write 00:00-24:00 for the whole day", part)
		}
		out = append(out, proto.TimeWindow{StartMin: start, EndMin: end % 1440})
	}
	return out, nil
}

// twoDigits converts exactly two ASCII digits; unlike strconv.Atoi it refuses
// signs and whitespace.
func twoDigits(s string) (int, bool) {
	if len(s) != 2 || s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' {
		return 0, false
	}
	return int(s[0]-'0')*10 + int(s[1]-'0'), true
}

func clock(s string) (int, error) {
	s = strings.TrimSpace(s)
	h, m, ok := strings.Cut(s, ":")
	hh, okH := twoDigits(h)
	mm, okM := twoDigits(m)
	if !ok || !okH || !okM || hh > 24 || mm > 59 || hh == 24 && mm != 0 {
		return 0, fmt.Errorf("time %q: want HH:MM", s)
	}
	return hh*60 + mm, nil
}

// ParseOffset parses "+0800", "-0530" or "+08:00" into minutes east of UTC.
func ParseOffset(s string) (int, error) {
	t := strings.TrimSpace(s)
	if len(t) == 6 && t[3] == ':' {
		t = t[:3] + t[4:]
	}
	if len(t) != 5 || t[0] != '+' && t[0] != '-' {
		return 0, fmt.Errorf("offset %q: want +HHMM", s)
	}
	h, okH := twoDigits(t[1:3])
	m, okM := twoDigits(t[3:5])
	if !okH || !okM || m > 59 {
		return 0, fmt.Errorf("offset %q: want +HHMM", s)
	}
	off := h*60 + m
	if t[0] == '-' {
		off = -off
	}
	if off < -12*60 || off > 14*60 {
		return 0, fmt.Errorf("offset %q out of range", s)
	}
	return off, nil
}

// macInterface reports whether s can be the name of an Ethernet or Wi-Fi interface
// of a Mac: en and a number.
func macInterface(s string) bool {
	n, ok := strings.CutPrefix(s, "en")
	if !ok || n == "" || len(n) > 3 {
		return false
	}
	return strings.Trim(n, "0123456789") == ""
}
