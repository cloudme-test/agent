package sysinfo

import (
	"math"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func sysctl(t *testing.T, name string) string {
	t.Helper()
	out, err := exec.Command("/usr/sbin/sysctl", "-n", name).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// The figures of a Mac are the ones the system's own program shows.
func TestReaderOnAMac(t *testing.T) {
	r := Reader{}
	if got, want := r.CPUModel(), sysctl(t, "machdep.cpu.brand_string"); got == "" || got != want {
		t.Errorf("CPU %q, want %q", got, want)
	}
	bytes, err := strconv.ParseInt(sysctl(t, "hw.memsize"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	total, used := r.MemTotalMB(), r.MemUsedMB()
	if int64(total) != bytes>>20 {
		t.Errorf("memory %d MiB, want %d", total, bytes>>20)
	}
	if used <= 0 || used >= total {
		t.Errorf("%d of %d MiB in use", used, total)
	}
	load, err := strconv.ParseFloat(strings.Fields(strings.Trim(sysctl(t, "vm.loadavg"), "{} "))[0], 64)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Load1(); math.Abs(got-load) > 1+load/2 { // it moves between the two
		t.Errorf("load %v, want about %v", got, load)
	}
	t.Logf("%s, %d of %d MiB in use, load %.2f", r.CPUModel(), used, total, r.Load1())
}

func TestLoadOf(t *testing.T) {
	b := make([]byte, 24)
	copy(b, []byte{0, 8, 0, 0}) // 2048
	copy(b[16:], []byte{0, 8})  // of 2048
	if l := loadOf(b); l != 1 {
		t.Errorf("load %v, want 1", l)
	}
	for _, bad := range [][]byte{nil, b[:23], make([]byte, 24)} {
		if l := loadOf(bad); l != 0 {
			t.Errorf("loadOf(%v) = %v, want 0: unknown", bad, l)
		}
	}
}

// The clock is kept while the system's time service corrects it. When it stops,
// the kernel's own flag stays as it was and only its estimate of the error grows.
func TestClockKept(t *testing.T) {
	const pll, nano, unsync = 0x1, 0x2000, 0x40
	for _, c := range []struct {
		name   string
		state  int
		status int32
		maxErr int64
		want   bool
	}{
		{"just corrected", 0, pll | nano, 47_525, true},
		{"an hour ago", 0, pll | nano, 47_525 + 3600*500, true},
		{"half a day ago", 0, pll | nano, 47_525 + 12*3600*500, false},
		{"never since the start", 5, unsync, 500_000, false},
		{"the flag alone", 0, pll | nano | unsync, 47_525, false},
		{"nonsense", 0, pll | nano, -1, false},
	} {
		if got := clockKept(c.state, c.status, c.maxErr); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	kept, err := KernelSynced()
	t.Logf("this Mac: kept %v, %v", kept, err)
}

// The counts of pages are multiplied by the system's page size, as its own program
// has it, also in a program for Intel on Apple silicon, whose own pages are smaller.
func TestPageSizeOnAMac(t *testing.T) {
	out, err := exec.Command("/usr/bin/arch", "-arm64", "/usr/bin/vm_stat").Output()
	if err != nil { // a Mac with Intel
		if out, err = exec.Command("/usr/bin/vm_stat").Output(); err != nil {
			t.Fatal(err)
		}
	}
	m := regexp.MustCompile(`page size of (\d+) bytes`).FindStringSubmatch(string(out))
	if m == nil {
		t.Fatalf("no page size in %s", out)
	}
	if size, ok := pageSize(); !ok || strconv.FormatUint(size, 10) != m[1] {
		t.Errorf("pages of %d (%v), the system's are of %s", size, ok, m[1])
	}
	t.Logf("the system's pages: %s, this program's: %d", m[1], os.Getpagesize())
}
