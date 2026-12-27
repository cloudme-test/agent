package settings

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestDefaults(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "missing.conf"), env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if s.CenterURL != "https://www.cloud.me" || s.FallbackURL != "wss://agent.cloud.me/v1/ws" ||
		s.Channel != "stable" || s.ClockWait != 10*time.Minute || s.UpgradeHealth != 2*time.Minute ||
		s.LogLevel != slog.LevelInfo || s.AllowedKinds != nil || s.UTCOffsetMin != nil {
		t.Fatalf("defaults = %+v", s)
	}
}

func TestFileAndEnv(t *testing.T) {
	p := filepath.Join(t.TempDir(), "agent.conf")
	conf := `# owner settings
CMT_TOKEN="tok-file"
CMT_MAX_CONCURRENCY=2
CMT_TRAFFIC_MONTH_MB = 30720
CMT_ALLOWED_KINDS=ping, http ,dns
CMT_ACTIVE_HOURS='08:00-23:00,23:30-02:00'
CMT_TZ_OFFSET=+0800
CMT_FUTURE_KEY=1
`
	if err := os.WriteFile(p, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(p, env(map[string]string{"CMT_MAX_CONCURRENCY": "3", "CMT_LOG_LEVEL": "debug"}))
	if err != nil {
		t.Fatal(err)
	}
	if s.Token != "tok-file" || s.MaxConcurrency != 3 || s.TrafficMonthMB != 30720 || s.LogLevel != slog.LevelDebug {
		t.Fatalf("settings = %+v", s)
	}
	if !slices.Equal(s.AllowedKinds, []proto.Kind{proto.KindPing, proto.KindHTTP, proto.KindDNS}) {
		t.Fatalf("kinds = %v", s.AllowedKinds)
	}
	if len(s.ActiveWindows) != 2 || s.ActiveWindows[1] != (proto.TimeWindow{StartMin: 1410, EndMin: 120}) {
		t.Fatalf("windows = %v", s.ActiveWindows)
	}
	if s.UTCOffsetMin == nil || *s.UTCOffsetMin != 480 {
		t.Fatalf("offset = %v", s.UTCOffsetMin)
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], "CMT_FUTURE_KEY") {
		t.Fatalf("warnings = %v", s.Warnings)
	}
}

func TestEmptyEnvDoesNotClearFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "agent.conf")
	if err := os.WriteFile(p, []byte("CMT_MAX_CONCURRENCY=2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(p, env(map[string]string{"CMT_MAX_CONCURRENCY": ""}))
	if err != nil || s.MaxConcurrency != 2 {
		t.Fatalf("MaxConcurrency = %d, err %v", s.MaxConcurrency, err)
	}
}

func TestPlatformKeyIsEnvOnly(t *testing.T) {
	p := filepath.Join(t.TempDir(), "agent.conf")
	if err := os.WriteFile(p, []byte("CMT_PLATFORM=merlin\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(p, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], "CMT_PLATFORM") {
		t.Fatalf("warnings = %v", s.Warnings)
	}
}

func TestDockerTokenAlias(t *testing.T) {
	s, err := Load("", env(map[string]string{"TOKEN": "tok-docker"}))
	if err != nil || s.Token != "tok-docker" {
		t.Fatalf("token = %q, err %v", s.Token, err)
	}
	s, _ = Load("", env(map[string]string{"TOKEN": "a", "CMT_TOKEN": "b"}))
	if s.Token != "b" {
		t.Fatalf("CMT_TOKEN must win over TOKEN, got %q", s.Token)
	}
}

// Precedence of the install token: env CMT_TOKEN > env TOKEN (Docker alias) >
// CMT_TOKEN in agent.conf. Environment variables override the file.
func TestDockerTokenBeatsFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "agent.conf")
	if err := os.WriteFile(p, []byte("CMT_TOKEN=old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(p, env(map[string]string{"TOKEN": "new"}))
	if err != nil || s.Token != "new" {
		t.Fatalf("env TOKEN must beat file CMT_TOKEN, got %q, err %v", s.Token, err)
	}
	s, err = Load(p, env(map[string]string{"CMT_TOKEN": "a", "TOKEN": "b"}))
	if err != nil || s.Token != "a" {
		t.Fatalf("env CMT_TOKEN must beat env TOKEN, got %q, err %v", s.Token, err)
	}
	// An empty TOKEN does not clear the file value (same rule as every other key).
	s, err = Load(p, env(map[string]string{"TOKEN": ""}))
	if err != nil || s.Token != "old" {
		t.Fatalf("empty env TOKEN must not clear the file, got %q, err %v", s.Token, err)
	}
	// An empty env CMT_TOKEN counts as unset, so the alias still applies.
	s, err = Load(p, env(map[string]string{"CMT_TOKEN": "", "TOKEN": "new"}))
	if err != nil || s.Token != "new" {
		t.Fatalf("empty env CMT_TOKEN + env TOKEN: got %q, err %v", s.Token, err)
	}
}

func TestInvalidValues(t *testing.T) {
	for k, v := range map[string]string{
		"CMT_CENTER": "http://www.cloud.me", "CMT_FALLBACK_URL": "https://agent.cloud.me",
		"CMT_CHANNEL": "nightly", "CMT_MAX_CONCURRENCY": "-1", "CMT_TRAFFIC_DAY_MB": "x",
		"CMT_ACTIVE_HOURS": "25:00-01:00", "CMT_TZ_OFFSET": "+1500",
		"CMT_LOG_LEVEL": "loud", "CMT_CLOCK_WAIT_SEC": "-5",
	} {
		if _, err := Load("", env(map[string]string{k: v})); err == nil {
			t.Errorf("%s=%s accepted", k, v)
		}
	}
	p := filepath.Join(t.TempDir(), "bad.conf")
	_ = os.WriteFile(p, []byte("no equals sign here\n"), 0o600)
	if _, err := Load(p, env(nil)); err == nil {
		t.Error("malformed line accepted")
	}
}

// From 1.2 on an unknown kind in CMT_ALLOWED_KINDS (one of a newer agent) is
// a warning, not a reason to exit; a list of only unknown kinds still
// restricts (empty, not nil: no kind, never every kind).
func TestUnknownAllowedKinds(t *testing.T) {
	s, err := Load("", env(map[string]string{"CMT_ALLOWED_KINDS": "ping,x_newer, dns"}))
	if err != nil || !slices.Equal(s.AllowedKinds, []proto.Kind{proto.KindPing, proto.KindDNS}) {
		t.Fatalf("known and unknown kinds: %v, %v", s.AllowedKinds, err)
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], `"x_newer"`) {
		t.Fatalf("warnings = %v", s.Warnings)
	}
	s, err = Load("", env(map[string]string{"CMT_ALLOWED_KINDS": "x_newer,cdn"}))
	if err != nil || s.AllowedKinds == nil || len(s.AllowedKinds) != 0 || len(s.Warnings) != 2 {
		t.Fatalf("only unknown kinds: %#v, warnings %v, %v; want an empty restriction", s.AllowedKinds, s.Warnings, err)
	}
	// File warnings come first, then the kinds'.
	p := filepath.Join(t.TempDir(), "agent.conf")
	if err := os.WriteFile(p, []byte("CMT_FUTURE_KEY=1\nCMT_ALLOWED_KINDS=x_newer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err = Load(p, env(nil))
	if err != nil || s.AllowedKinds == nil || len(s.AllowedKinds) != 0 || len(s.Warnings) != 2 ||
		!strings.Contains(s.Warnings[0], "CMT_FUTURE_KEY") || !strings.Contains(s.Warnings[1], "x_newer") {
		t.Fatalf("file: %#v, warnings %v, %v", s.AllowedKinds, s.Warnings, err)
	}
}

func TestURLsNeedAHostname(t *testing.T) {
	for k, v := range map[string]string{
		"CMT_CENTER": "https://:443", "CMT_FALLBACK_URL": "wss://:443/x",
	} {
		if _, err := Load("", env(map[string]string{k: v})); err == nil {
			t.Errorf("%s=%s accepted", k, v)
		}
	}
	s, err := Load("", env(map[string]string{"CMT_CENTER": "https://center.example:8443/", "CMT_FALLBACK_URL": "wss://gw.example:8443/v1/ws"}))
	if err != nil || s.CenterURL != "https://center.example:8443" || s.FallbackURL != "wss://gw.example:8443/v1/ws" {
		t.Fatalf("valid URLs: %+v, %v", s, err)
	}
}

func TestTrafficCapBounds(t *testing.T) {
	const limit = int64(1) << 40
	fields := map[string]func(Settings) int64{
		"CMT_TRAFFIC_DAY_MB":   func(s Settings) int64 { return s.TrafficDayMB },
		"CMT_TRAFFIC_MONTH_MB": func(s Settings) int64 { return s.TrafficMonthMB },
	}
	for k, get := range fields {
		s, err := Load("", env(map[string]string{k: "1099511627776"}))
		if err != nil {
			t.Fatalf("%s at the limit rejected: %v", k, err)
		}
		got := get(s)
		if got != limit {
			t.Fatalf("%s: stored %d, want %d", k, got, limit)
		}
		// The accepted maximum, converted MiB -> bytes (package limits shifts by
		// 20), must still be a positive int64.
		if got<<20 <= 0 {
			t.Fatalf("%s: %d MiB overflows int64 bytes", k, got)
		}
		for _, tooBig := range []string{"1099511627777", "9223372036854775807"} {
			if _, err := Load("", env(map[string]string{k: tooBig})); err == nil {
				t.Errorf("%s=%s accepted", k, tooBig)
			}
		}
	}
}

// proto.TimeWindow treats Start == End as the whole day, so an owner who writes
// 08:00-08:00 would silently lift the restriction they meant to set. Equal
// endpoints are a configuration error; only the explicit 00:00-24:00 is allowed.
func TestEqualWindowEndpointsRejected(t *testing.T) {
	for _, bad := range []string{"08:00-08:00", "00:00-00:00", "23:59-23:59", "12:00-12:00",
		"08:00-08:00,10:00-12:00", "10:00-12:00,08:00-08:00", " 08:00 - 08:00 "} {
		if w, err := ParseWindows(bad); err == nil {
			t.Errorf("ParseWindows(%q) = %v, want an error", bad, w)
		}
		if _, err := Load("", env(map[string]string{"CMT_ACTIVE_HOURS": bad})); err == nil {
			t.Errorf("CMT_ACTIVE_HOURS=%q accepted", bad)
		}
	}
	w, err := ParseWindows("00:00-24:00,08:00-09:00")
	if err != nil || len(w) != 2 || w[0] != (proto.TimeWindow{StartMin: 0, EndMin: 0}) {
		t.Fatalf("explicit whole day = %v, %v", w, err)
	}
	s, err := Load("", env(map[string]string{"CMT_ACTIVE_HOURS": "00:00-24:00"}))
	if err != nil || len(s.ActiveWindows) != 1 || s.ActiveWindows[0] != (proto.TimeWindow{}) {
		t.Fatalf("Load whole day = %+v, %v", s.ActiveWindows, err)
	}
}

func TestParseWindowsAndOffset(t *testing.T) {
	w, err := ParseWindows("00:00-24:00")
	if err != nil || len(w) != 1 || w[0] != (proto.TimeWindow{StartMin: 0, EndMin: 0}) {
		t.Fatalf("whole day = %v, %v", w, err)
	}
	// An explicit end of 24:00 is the only whole-day form that is not an error.
	if w, err := ParseWindows("08:00-24:00"); err != nil || len(w) != 1 || w[0] != (proto.TimeWindow{StartMin: 480, EndMin: 0}) {
		t.Fatalf("08:00-24:00 = %v, %v", w, err)
	}
	for _, bad := range []string{"8-9", "08:00", "08:60-09:00", "24:30-01:00", "+8:00-09:00", "08:00-+9:00", "-8:00-09:00", "0a:00-09:00", "08:0a-09:00", "08:+5-09:00", "08:00-09:-5"} {
		if _, err := ParseWindows(bad); err == nil {
			t.Errorf("ParseWindows(%q) accepted", bad)
		}
	}
	for in, want := range map[string]int{"+0800": 480, "-0530": -330, "+08:00": 480, "+0000": 0, "+1400": 840, "-1200": -720} {
		got, err := ParseOffset(in)
		if err != nil || got != want {
			t.Errorf("ParseOffset(%q) = %d, %v", in, got, err)
		}
	}
	for _, bad := range []string{"+-800", "+08:0a", "8:00", "+8:00", "+1401", "-1201", "0800", "+08", "+0860", "+0 800", "++800", "+0:800", "+080:0", "+0800:", ""} {
		if _, err := ParseOffset(bad); err == nil {
			t.Errorf("ParseOffset(%q) accepted", bad)
		}
	}
}

// The OpenWrt init script writes the settings for a ujail that does not pass the environment
// on as KEY='VALUE' lines, the value as it is: whatever one line holds reads back exactly
// (blanks at either end, quotes inside, an "=" or a "#").
func TestQuotedLinesReadBackExactly(t *testing.T) {
	for _, tok := range []string{"a b'c ", " lead", `"x"`, "'y'", "k=v#w", "it's"} {
		p := filepath.Join(t.TempDir(), "jail.conf")
		if err := os.WriteFile(p, []byte("CMT_TZ_OFFSET='+0200'\nCMT_TOKEN='"+tok+"'\nCMT_ALLOWED_KINDS='ping,dns'\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := Load(p, env(nil))
		if err != nil {
			t.Fatal(err)
		}
		if s.Token != tok || s.UTCOffsetMin == nil || *s.UTCOffsetMin != 120 ||
			!slices.Equal(s.AllowedKinds, []proto.Kind{proto.KindPing, proto.KindDNS}) {
			t.Errorf("token %q: read back %q, offset %v, kinds %v", tok, s.Token, s.UTCOffsetMin, s.AllowedKinds)
		}
	}
}

// The option to use a Mac's own line: off, on, or a certain interface. Anything else
// is an error, not off: the node would measure by the VPN.
func TestRealLine(t *testing.T) {
	for v, want := range map[string]string{"": "", "0": "", "1": "1", "en0": "en0", "en12": "en12"} {
		s, err := Load("", env(map[string]string{RealLineKey: v}))
		if err != nil || s.RealLine != want || len(s.Warnings) != 0 {
			t.Errorf("%q: %q, %v, %v", v, s.RealLine, err, s.Warnings)
		}
	}
	for _, v := range []string{"yes", "true", "on", "2", "utun4", "en", "en0x", "en-1", "en1234", "EN0", "en0,en1"} {
		if s, err := Load("", env(map[string]string{RealLineKey: v})); err == nil {
			t.Errorf("%q is accepted as %q", v, s.RealLine)
		}
	}
}
