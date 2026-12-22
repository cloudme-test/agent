package proto

import (
	"slices"
	"testing"
)

// The bootstrap classes of the encrypted DNS kinds.
func TestBootstrapClassNames(t *testing.T) {
	want := []string{"expected", "refused_private", "refused_fakeip", "unexpected_public", "nxdomain", "servfail", "timeout",
		"refused_local"}
	got := []string{BootstrapExpected, BootstrapRefusedPrivate, BootstrapRefusedFakeIP, BootstrapUnexpectedPublic,
		BootstrapNXDomain, BootstrapServFail, BootstrapTimeout, BootstrapRefusedLocal}
	if !slices.Equal(got, want) || !slices.Equal(BootstrapClasses(), want) {
		t.Errorf("classes %v / %v, want %v", got, BootstrapClasses(), want)
	}
	if MaxBootstrapIPs != 8 {
		t.Errorf("MaxBootstrapIPs %d", MaxBootstrapIPs)
	}
	if PerfVersion != PerfV2 || PerfV1 != 1 || PerfV2 != 2 {
		t.Errorf("PerfVersion %d (v1 %d, v2 %d): agents 1.3 measure the tail and send v2", PerfVersion, PerfV1, PerfV2)
	}
	if CapDoQ != "doq" || KindDoQ != "doq" {
		t.Errorf("doq names %q %q", CapDoQ, KindDoQ)
	}
}
