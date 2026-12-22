package version

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
)

// Semver is a parsed semantic version without build metadata.
type Semver struct {
	Major, Minor, Patch int
	Pre                 []string // pre-release identifiers; nil for a release
}

const maxVersionLen = 64

// Parse accepts "v1.2.3" or "1.2.3" with an optional "-pre.release" suffix.
// Only [0-9A-Za-z.-] may appear, so control characters, spaces and newlines are
// rejected and a version is always safe in a file name or a signed message.
// It is the only version parser of the project: the agent, the gateway and the
// release tooling all call it.
func Parse(s string) (Semver, error) {
	bad := func() (Semver, error) { return Semver{}, fmt.Errorf("version: invalid version %q", s) }
	if s == "" || len(s) > maxVersionLen {
		return bad()
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '.' || c == '-') {
			return bad()
		}
	}
	core := strings.TrimPrefix(s, "v")
	pre := ""
	hasPre := false
	if i := strings.IndexByte(core, '-'); i >= 0 {
		core, pre, hasPre = core[:i], core[i+1:], true
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return bad()
	}
	var n [3]int
	for i, p := range parts {
		v, ok := number(p)
		if !ok {
			return bad()
		}
		n[i] = v
	}
	v := Semver{Major: n[0], Minor: n[1], Patch: n[2]}
	if hasPre {
		if pre == "" {
			return bad()
		}
		v.Pre = strings.Split(pre, ".")
		for _, id := range v.Pre {
			if id == "" || allDigits(id) && len(id) > 1 && id[0] == '0' {
				return bad()
			}
		}
	}
	return v, nil
}

func number(p string) (int, bool) {
	if p == "" || len(p) > 9 || !allDigits(p) || len(p) > 1 && p[0] == '0' {
		return 0, false
	}
	v, err := strconv.Atoi(p)
	return v, err == nil
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func sign(d int) int {
	switch {
	case d < 0:
		return -1
	case d > 0:
		return 1
	}
	return 0
}

// Compare returns -1, 0 or 1 following semver 2.0 precedence.
func (a Semver) Compare(b Semver) int {
	// cmp.Compare, not subtraction: Parse caps every field at 9 digits, but a
	// hand-built Semver can hold any int and a difference of two of them overflows.
	for _, c := range [...]int{cmp.Compare(a.Major, b.Major), cmp.Compare(a.Minor, b.Minor), cmp.Compare(a.Patch, b.Patch)} {
		if c != 0 {
			return c
		}
	}
	switch {
	case len(a.Pre) == 0 && len(b.Pre) == 0:
		return 0
	case len(a.Pre) == 0:
		return 1
	case len(b.Pre) == 0:
		return -1
	}
	for i := 0; i < len(a.Pre) && i < len(b.Pre); i++ {
		if c := comparePre(a.Pre[i], b.Pre[i]); c != 0 {
			return c
		}
	}
	return sign(len(a.Pre) - len(b.Pre))
}

func comparePre(x, y string) int {
	xn, yn := allDigits(x), allDigits(y)
	switch {
	case xn && yn:
		if len(x) != len(y) {
			return sign(len(x) - len(y))
		}
		return strings.Compare(x, y)
	case xn:
		return -1
	case yn:
		return 1
	}
	return strings.Compare(x, y)
}

// Compare parses both versions and compares them.
func Compare(a, b string) (int, error) {
	va, err := Parse(a)
	if err != nil {
		return 0, err
	}
	vb, err := Parse(b)
	if err != nil {
		return 0, err
	}
	return va.Compare(vb), nil
}
