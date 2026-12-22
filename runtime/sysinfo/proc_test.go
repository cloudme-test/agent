package sysinfo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

const meminfo = `MemTotal:         245760 kB
MemFree:           20480 kB
MemAvailable:      61440 kB
Buffers:            4096 kB
Cached:            30720 kB
`

const meminfoOld = `MemTotal:         131072 kB
MemFree:           10240 kB
Buffers:            2048 kB
Cached:            10240 kB
`

func TestParsers(t *testing.T) {
	if l, err := ParseLoadAvg("0.42 0.30 0.25 1/123 4567\n"); err != nil || l != 0.42 {
		t.Fatalf("load = %v %v", l, err)
	}
	if _, err := ParseLoadAvg(""); err == nil {
		t.Fatal("empty loadavg accepted")
	}
	total, avail, err := ParseMemInfo(meminfo)
	if err != nil || total != 240 || avail != 60 {
		t.Fatalf("meminfo = %d %d %v", total, avail, err)
	}
	total, avail, _ = ParseMemInfo(meminfoOld) // kernels without MemAvailable
	if total != 128 || avail != 22 {
		t.Fatalf("old meminfo = %d %d", total, avail)
	}
	for in, want := range map[string]string{
		"processor\t: 0\nmodel name\t: Intel(R) Xeon(R) Gold 6148\n":                       "Intel(R) Xeon(R) Gold 6148",
		"system type\t\t: MediaTek MT7621 ver:1 eco:3\ncpu model\t\t: MIPS 1004Kc V2.15\n": "MIPS 1004Kc V2.15",
		"processor\t: 0\nBogoMIPS\t: 50.00\nHardware\t: BCM2711\n":                         "BCM2711",
		"isa\t: rv64imafdc\n": "rv64imafdc",
		"":                    "",
	} {
		if got := ParseCPUModel(in); got != want {
			t.Errorf("ParseCPUModel(%q) = %q, want %q", in, got, want)
		}
	}
}

// The load average ends up in heartbeats and results; json.Marshal refuses
// NaN and Inf, and a negative load is nonsense.
func TestParseLoadAvgRejectsBadValues(t *testing.T) {
	for _, in := range []string{
		"NaN 0 0 1/1 1\n", "nan 0 0 1/1 1\n",
		"Inf 0 0 1/1 1\n", "+Inf 0 0 1/1 1\n", "-Inf 0 0 1/1 1\n", "inf 0 0 1/1 1\n", "Infinity 0 0 1/1 1\n",
		"-0.5 0 0 1/1 1\n", "-1 0 0 1/1 1\n",
		"1e999 0 0 1/1 1\n", // overflows to +Inf
		"abc 0 0 1/1 1\n",
	} {
		if l, err := ParseLoadAvg(in); err == nil || l != 0 {
			t.Errorf("ParseLoadAvg(%q) = %v, %v; want 0 and an error", in, l, err)
		}
	}
	if l, err := ParseLoadAvg("0.00 0.00 0.00 1/1 1\n"); err != nil || l != 0 {
		t.Fatalf("zero load = %v %v", l, err)
	}
}

func TestParseCPUModelSanitizes(t *testing.T) {
	line := func(v string) string { return "model name\t: " + v + "\n" }
	check := func(name, in, want string) {
		t.Helper()
		got := ParseCPUModel(in)
		if got != want {
			t.Errorf("%s: ParseCPUModel = %q, want %q", name, got, want)
		}
		if !utf8.ValidString(got) {
			t.Errorf("%s: result is not valid UTF-8: %q", name, got)
		}
		if len(got) > 128 {
			t.Errorf("%s: result is %d bytes, want <= 128", name, len(got))
		}
		for _, r := range got {
			if r < 0x20 || r == 0x7f {
				t.Errorf("%s: control character %U left in %q", name, r, got)
			}
		}
	}

	// ASCII longer than 128 bytes is cut to exactly 128 bytes.
	check("long ascii", line(strings.Repeat("A", 300)), strings.Repeat("A", 128))

	// The 128th byte lies inside a multibyte rune: cut before the rune.
	check("2-byte rune", line(strings.Repeat("a", 127)+"é"+"tail"), strings.Repeat("a", 127))
	check("3-byte rune", line(strings.Repeat("a", 126)+"€"+"tail"), strings.Repeat("a", 126))
	check("4-byte rune", line(strings.Repeat("a", 125)+"😀"+"tail"), strings.Repeat("a", 125))
	check("rune ends at 128", line(strings.Repeat("a", 126)+"é"+"tail"), strings.Repeat("a", 126)+"é")
	check("all multibyte", line(strings.Repeat("核", 50)), strings.Repeat("核", 42)) // 42*3 = 126 bytes

	// A space left at the cut is trimmed.
	check("trailing space after cut", line(strings.Repeat("a", 127)+" bbbbbbbbbb"), strings.Repeat("a", 127))

	// Control characters (incl. tab, CR, ESC, NUL, DEL) are dropped.
	check("control chars", "model name\t: Intel\x01(R) \x1b[31mXeon\x00\x7f CPU\r\n", "Intel(R) [31mXeon CPU")
	check("embedded tab", "model name\t: Intel(R)\t Xeon\n", "Intel(R) Xeon")

	// Invalid UTF-8 is removed, valid multibyte text is kept.
	check("invalid utf8", line("Intel\xff\xfe Xeon"), "Intel Xeon")
	check("valid multibyte", line("海光 Hygon C86"), "海光 Hygon C86")

	// Runs of spaces collapse; the value is trimmed.
	check("spaces", line("  Intel(R)    Xeon(R)   Gold   6148  "), "Intel(R) Xeon(R) Gold 6148")

	// A value that is empty after sanitizing falls through to the next key.
	check("empty after sanitize", "model name\t: \x01\x02\ncpu model\t: MIPS 24Kc\n", "MIPS 24Kc")
}

func TestReader(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "proc"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "proc/loadavg"), []byte("1.50 1.00 0.50 2/100 999\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "proc/meminfo"), []byte(meminfo), 0o644)
	_ = os.WriteFile(filepath.Join(root, "proc/cpuinfo"), []byte("model name : ARMv7 Processor rev 5 (v7l)\n"), 0o644)
	r := Reader{Root: root}
	if r.Load1() != 1.5 || r.MemTotalMB() != 240 || r.MemUsedMB() != 180 || r.CPUModel() != "ARMv7 Processor rev 5 (v7l)" {
		t.Fatalf("reader: %v %d %d %q", r.Load1(), r.MemTotalMB(), r.MemUsedMB(), r.CPUModel())
	}
	empty := Reader{Root: t.TempDir()}
	if empty.Load1() != 0 || empty.MemTotalMB() != 0 || empty.CPUModel() != "" {
		t.Fatal("missing /proc must give zero values")
	}

	// A non-finite load in /proc/loadavg reads as unknown, never as NaN/Inf.
	_ = os.WriteFile(filepath.Join(root, "proc/loadavg"), []byte("NaN 1.00 0.50 2/100 999\n"), 0o644)
	if l := r.Load1(); l != 0 {
		t.Fatalf("NaN loadavg gave %v, want 0", l)
	}
}
