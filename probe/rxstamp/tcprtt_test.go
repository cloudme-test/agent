package rxstamp

import (
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

// tcpi_rtt counts as the connect's round trip only when the SYN went out once,
// the kernel has a sample, and the sample fits inside the agent's own time for
// the connect (rounded up to whole microseconds).
func TestConnectSample(t *testing.T) {
	for _, c := range []struct {
		name         string
		rtt, retrans uint32
		user         time.Duration
		want         int64
		ok           bool
	}{
		{"sample", 180, 0, 250 * time.Microsecond, 180, true},
		{"equal", 250, 0, 250 * time.Microsecond, 250, true},
		{"rounded up", 251, 0, 250*time.Microsecond + 1, 251, true},
		{"longer than the connect", 251, 0, 250 * time.Microsecond, 0, false},
		{"no sample", 0, 0, time.Millisecond, 0, false},
		{"SYN retransmitted", 1000, 1, 2 * time.Second, 0, false},
		{"no time", 1, 0, 0, 0, false},
	} {
		if us, ok := connectSample(c.rtt, c.retrans, c.user); us != c.want || ok != c.ok {
			t.Errorf("%s: %d µs, %v; want %d, %v", c.name, us, ok, c.want, c.ok)
		}
	}
}

func TestReleaseAtLeast(t *testing.T) {
	for rel, want := range map[string]bool{
		"6.6.73":                   true,
		"5.15.0-91-generic":        true,
		"4.1.27":                   true,
		"4.14.180":                 true,
		"3.15.0":                   true,
		"3.14.79":                  false,
		"3.10.14":                  false,
		"2.6.36.4brcmarm":          false,
		"10.0":                     true,
		"3":                        false,
		"":                         false,
		"linux":                    false,
		"3.x":                      false,
		"99999999999999999999.1.0": true,
	} {
		if got := releaseAtLeast(rel, 3, 15); got != want {
			t.Errorf("releaseAtLeast(%q, 3, 15) = %v", rel, got)
		}
	}
}

// ClockName names a result by how many of its RTTs ended at the kernel's
// stamp and how many at the reader's time, as Clock does.
func TestClockName(t *testing.T) {
	for _, c := range []struct {
		kernel, user int
		want         string
	}{
		{0, 0, ""},
		{3, 0, proto.RxClockKernel},
		{0, 2, proto.RxClockUser},
		{5, 1, proto.RxClockMixed},
	} {
		if got := ClockName(c.kernel, c.user); got != c.want {
			t.Errorf("ClockName(%d, %d) = %q, want %q", c.kernel, c.user, got, c.want)
		}
	}
}
