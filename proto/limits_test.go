package proto

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestNodeConfigNormalizedEmitsEmptyArrays(t *testing.T) {
	b, err := json.Marshal(NodeConfig{}.Normalized())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"allowed_kinds":[]`, `"blocked_cidrs":[]`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %s in %s", want, b)
		}
	}
	for _, absent := range []string{"traffic_day_mb", "traffic_month_mb", "active_windows", "window_utc_offset_min"} {
		if strings.Contains(string(b), absent) {
			t.Errorf("%s must be omitted when unset: %s", absent, b)
		}
	}
	keep := NodeConfig{AllowedKinds: []Kind{KindPing}}.Normalized()
	if len(keep.AllowedKinds) != 1 {
		t.Fatal("Normalized must keep existing slices")
	}
}

func TestOwnerLimitFieldsRoundTrip(t *testing.T) {
	in := NodeConfig{TrafficDayMB: 1024, TrafficMonthMB: 30720,
		ActiveWindows: []TimeWindow{{StartMin: 1380, EndMin: 360}}, WindowUTCOffsetMin: 480}.Normalized()
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out NodeConfig
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.TrafficDayMB != 1024 || out.TrafficMonthMB != 30720 || out.WindowUTCOffsetMin != 480 ||
		len(out.ActiveWindows) != 1 || out.ActiveWindows[0].EndMin != 360 {
		t.Fatalf("round trip = %+v", out)
	}
	hb, err := json.Marshal(Heartbeat{TrafficDayBytes: 5, TrafficMonthBytes: 7, LimitedBy: LimitTrafficDay})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(hb), `"limited_by":"traffic_day"`) || !strings.Contains(string(hb), `"traffic_month_bytes":7`) {
		t.Fatalf("heartbeat wire = %s", hb)
	}
	hb, err = json.Marshal(Heartbeat{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(hb), "traffic") || strings.Contains(string(hb), "limited_by") {
		t.Fatalf("zero traffic fields must be omitted: %s", hb)
	}
}

// GatewaysRev is the center's gateway-list revision; omitted when unset so a
// gateway that does not send it stays compatible.
func TestNodeConfigGatewaysRev(t *testing.T) {
	b, err := json.Marshal(NodeConfig{}.Normalized())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "gateways_rev") {
		t.Fatalf("gateways_rev must be omitted when empty: %s", b)
	}
	b, err = json.Marshal(NodeConfig{GatewaysRev: "r1"}.Normalized())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"gateways_rev":"r1"`) {
		t.Fatalf("wire form lacks gateways_rev: %s", b)
	}
	var out NodeConfig
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.GatewaysRev != "r1" {
		t.Fatalf("round trip = %+v", out)
	}
	var old NodeConfig
	if err := json.Unmarshal([]byte(`{"heartbeat_sec":25}`), &old); err != nil || old.GatewaysRev != "" {
		t.Fatalf("config without gateways_rev: %+v, %v", old, err)
	}
}

func TestTimeWindowContains(t *testing.T) {
	day := TimeWindow{StartMin: 480, EndMin: 1380}   // 08:00-23:00
	night := TimeWindow{StartMin: 1380, EndMin: 360} // 23:00-06:00, wraps
	all := TimeWindow{StartMin: 0, EndMin: 0}
	allFrom10 := TimeWindow{StartMin: 600, EndMin: 600} // Start == End is the whole day wherever it sits
	short := TimeWindow{StartMin: 1380, EndMin: 120}    // 23:00-02:00, wraps
	cases := []struct {
		w    TimeWindow
		min  int
		want bool
	}{
		{day, 479, false}, {day, 480, true}, {day, 1379, true}, {day, 1380, false},
		{night, 1380, true}, {night, 0, true}, {night, 359, true}, {night, 360, false}, {night, 720, false},
		{all, 0, true}, {all, 1439, true},
		{allFrom10, 0, true}, {allFrom10, 599, true}, {allFrom10, 600, true}, {allFrom10, 601, true}, {allFrom10, 1439, true},
		{short, 1379, false}, {short, 1380, true}, {short, 1439, true}, {short, 0, true}, {short, 119, true},
		{short, 120, false}, {short, 720, false},
	}
	for _, c := range cases {
		if got := c.w.Contains(c.min); got != c.want {
			t.Errorf("%+v.Contains(%d) = %v, want %v", c.w, c.min, got, c.want)
		}
	}
}

func TestTimeWindowValid(t *testing.T) {
	for _, w := range []TimeWindow{{0, 0}, {600, 600}, {480, 1380}, {1380, 120}, {0, 1439}, {1439, 0}, {1439, 1439}} {
		if !w.Valid() {
			t.Errorf("%+v not valid", w)
		}
	}
	for _, w := range []TimeWindow{{-1, 10}, {10, -1}, {-1, -1}, {0, -5}, {0, 1440}, {1440, 0}, {1440, 1440}, {0, 2000}} {
		if w.Valid() {
			t.Errorf("%+v valid", w)
		}
	}
}

// An empty list, and the list of a center that does not know the kind yet, let a
// node run what they always did, but no kind for official nodes only.
func TestNodeConfigAllows(t *testing.T) {
	older := slices.DeleteFunc(AllKinds(), func(k Kind) bool { return k == KindAPI })
	for _, c := range []struct {
		name   string
		list   []Kind
		others bool // every kind but the official-only ones
		api    bool
	}{
		{"no list", nil, true, false},
		{"an empty list", []Kind{}, true, false},
		{"an older center's", older, true, false},
		{"a community node's", DefaultKinds(), true, false},
		{"an official node's", AllKinds(), true, true},
		{"only that kind", []Kind{KindAPI}, false, true},
		{"only a kind of a newer center", []Kind{"later"}, false, false},
	} {
		cfg := NodeConfig{AllowedKinds: c.list}
		for _, k := range AllKinds() {
			want := c.others
			if slices.Contains(OfficialOnlyKinds(), k) {
				want = c.api
			}
			if got := cfg.Allows(k); got != want {
				t.Errorf("%s: %s %v, want %v", c.name, k, got, want)
			}
		}
	}
}
