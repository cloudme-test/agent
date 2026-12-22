package version

import (
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestParseAccepts(t *testing.T) {
	cases := []struct {
		in   string
		want Semver
	}{
		{"v1.2.3", Semver{Major: 1, Minor: 2, Patch: 3}},
		{"1.2.3", Semver{Major: 1, Minor: 2, Patch: 3}},
		{"v0.0.1-test", Semver{Patch: 1, Pre: []string{"test"}}},
		{"v1.0.0-rc.1", Semver{Major: 1, Pre: []string{"rc", "1"}}},
		{"v10.20.30-alpha-1.x", Semver{Major: 10, Minor: 20, Patch: 30, Pre: []string{"alpha-1", "x"}}},
		{"v0.0.0-ci.0a1b2c3d4e5f", Semver{Pre: []string{"ci", "0a1b2c3d4e5f"}}},
		// The CI build format is v0.0.0-ci.g<12 hex>. The "g" keeps an all-digit
		// hash with a leading zero from being a numeric identifier, which semver
		// forbids (see the reject below).
		{"v0.0.0-ci.g0a1b2c3d4e5f", Semver{Pre: []string{"ci", "g0a1b2c3d4e5f"}}},
		{"v0.0.0-ci.g012345678901", Semver{Pre: []string{"ci", "g012345678901"}}},
		// A number field is at most 9 digits.
		{"v999999999.0.0", Semver{Major: 999999999}},
		{"v0.999999999.999999999", Semver{Minor: 999999999, Patch: 999999999}},
		// The length limit is 64 bytes.
		{"v1.0.0-" + strings.Repeat("a", maxVersionLen-len("v1.0.0-")), Semver{Major: 1, Pre: []string{strings.Repeat("a", maxVersionLen-len("v1.0.0-"))}}},
	}
	for _, c := range cases {
		got, err := Parse(c.in)
		if err != nil {
			t.Errorf("Parse(%q): %v", c.in, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("Parse(%q) = %+v, want %+v", c.in, got, c.want)
		}
	}
}

func TestParseRejects(t *testing.T) {
	for _, s := range []string{"", "dev", "v1.2", "v1.2.3.4", "v01.2.3", "v1.2.3-", "v1.2.3-rc..1",
		"v1.2.3-01", "v1.2.3+build", "v1.2.3\n", "v1.2.3 ", "v1.2.\x003", "v1.2.3-é",
		"v1234567890.0.0", "v1.0.0-" + string(make([]byte, 70)),
		// One digit past the 9-digit cap, in each field.
		"v1000000000.0.0", "v0.1000000000.0", "v0.0.1000000000",
		// 65 bytes of the allowed characters: only the length limit rejects it.
		"v1.0.0-" + strings.Repeat("a", maxVersionLen+1-len("v1.0.0-")),
		// All-digit identifier with a leading zero (why the CI format has a "g").
		"v0.0.0-ci.012345678901"} {
		if _, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) succeeded, want error", s)
		}
	}
}

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.2.3", "1.2.3", 0},
		{"v1.2.3", "v1.2.4", -1},
		{"v1.10.0", "v1.9.9", 1},
		{"v2.0.0", "v1.99.99", 1},
		{"v1.0.0-rc.1", "v1.0.0", -1},
		{"v1.0.0-alpha", "v1.0.0-alpha.1", -1},
		{"v1.0.0-alpha.1", "v1.0.0-alpha.beta", -1},
		{"v1.0.0-beta.2", "v1.0.0-beta.11", -1},
		{"v1.0.0-rc.1", "v1.0.0-beta.11", 1},
	}
	for _, c := range cases {
		got, err := Compare(c.a, c.b)
		if err != nil {
			t.Fatalf("Compare(%q,%q): %v", c.a, c.b, err)
		}
		if got != c.want {
			t.Errorf("Compare(%q,%q) = %d, want %d", c.a, c.b, got, c.want)
		}
		back, _ := Compare(c.b, c.a)
		if back != -c.want {
			t.Errorf("Compare(%q,%q) = %d, want %d", c.b, c.a, back, -c.want)
		}
	}
	if _, err := Compare("dev", "v1.0.0"); err == nil {
		t.Error("Compare with dev succeeded, want error")
	}
}

// Hand-built values are not limited by Parse's 9-digit cap; Compare must not
// overflow on them.
func TestSemverCompareExtremes(t *testing.T) {
	hi, lo := math.MaxInt, math.MinInt
	for name, pair := range map[string][2]Semver{
		"major":                 {{Major: hi}, {Major: lo}},
		"minor":                 {{Minor: hi}, {Minor: lo}},
		"patch":                 {{Patch: hi}, {Patch: lo}},
		"major with equal rest": {{Major: hi, Minor: 1}, {Major: -1, Minor: 1}},
	} {
		a, b := pair[0], pair[1]
		if got := a.Compare(b); got != 1 {
			t.Errorf("%s: Compare(%+v, %+v) = %d, want 1", name, a, b, got)
		}
		if got := b.Compare(a); got != -1 {
			t.Errorf("%s: Compare(%+v, %+v) = %d, want -1", name, b, a, got)
		}
	}
	if got := (Semver{Major: hi}).Compare(Semver{Major: hi}); got != 0 {
		t.Errorf("equal extremes compare %d", got)
	}
}
