// Package sysinfo reads host health from /proc (macOS: from sysctl) and checks
// that the clock is believable. Network capabilities are detected by package probe/caps, not
// here.
package sysinfo

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxCPUModelBytes caps the CPU name: it goes into the hello, which must stay
// under 16 KiB.
const maxCPUModelBytes = 128

// ParseLoadAvg returns the 1-minute load from /proc/loadavg content. Values
// that json.Marshal would refuse (NaN, Inf) and negative values are errors.
func ParseLoadAvg(s string) (float64, error) {
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0, errors.New("sysinfo: empty loadavg")
	}
	l, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(l) || math.IsInf(l, 0) || l < 0 {
		return 0, errors.New("sysinfo: loadavg out of range")
	}
	return l, nil
}

// ParseMemInfo returns MemTotal and MemAvailable in MiB from /proc/meminfo
// content. Old kernels without MemAvailable use MemFree+Buffers+Cached.
func ParseMemInfo(s string) (totalMB, availMB int, err error) {
	vals := map[string]int64{}
	for _, line := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if f := strings.Fields(v); len(f) > 0 {
			if n, err := strconv.ParseInt(f[0], 10, 64); err == nil {
				vals[strings.TrimSpace(k)] = n
			}
		}
	}
	total, ok := vals["MemTotal"]
	if !ok {
		return 0, 0, errors.New("sysinfo: no MemTotal")
	}
	avail, ok := vals["MemAvailable"]
	if !ok {
		avail = vals["MemFree"] + vals["Buffers"] + vals["Cached"]
	}
	return int(total / 1024), int(avail / 1024), nil
}

// ParseCPUModel picks a human-readable CPU name from /proc/cpuinfo content,
// covering x86, ARM, MIPS and RISC-V layouts. The result is safe to put into
// the hello: valid UTF-8 without control characters or runs of spaces, at most
// 128 bytes.
func ParseCPUModel(s string) string {
	lines := strings.Split(s, "\n")
	for _, key := range []string{"model name", "cpu model", "Hardware", "system type", "Model", "uarch", "isa"} {
		for _, line := range lines {
			k, v, ok := strings.Cut(line, ":")
			if !ok || strings.TrimSpace(k) != key {
				continue
			}
			if v = sanitizeCPUModel(v); v != "" {
				return v
			}
		}
	}
	return ""
}

// sanitizeCPUModel drops invalid UTF-8 and ASCII control characters (tab, CR,
// NUL, DEL included), collapses runs of spaces, trims, and cuts to
// maxCPUModelBytes at a character boundary.
func sanitizeCPUModel(v string) string {
	v = strings.ToValidUTF8(v, "")
	var b strings.Builder
	b.Grow(len(v))
	space := false
	for _, r := range v {
		switch {
		case r < 0x20 || r == 0x7f:
			continue
		case r == ' ':
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	v = b.String() // no leading or trailing space by construction
	if len(v) > maxCPUModelBytes {
		cut := maxCPUModelBytes
		for cut > 0 && !utf8.RuneStart(v[cut]) {
			cut--
		}
		v = strings.TrimRight(v[:cut], " ")
	}
	return v
}

// Reader reads the files under Root ("" = "/"). macOS has no /proc: with an empty
// Root the figures come from the system there (host_darwin.go).
type Reader struct{ Root string }

func (r Reader) read(rel string) string {
	root := r.Root
	if root == "" {
		root = "/"
	}
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return ""
	}
	return string(b)
}

// Load1 returns the 1-minute load average, 0 when unknown.
func (r Reader) Load1() float64 {
	if hostHas && r.Root == "" {
		return hostLoad1()
	}
	l, _ := ParseLoadAvg(r.read("proc/loadavg"))
	return l
}

// MemTotalMB returns total memory in MiB, 0 when unknown.
func (r Reader) MemTotalMB() int {
	if hostHas && r.Root == "" {
		t, _ := hostMemory()
		return t
	}
	t, _, _ := ParseMemInfo(r.read("proc/meminfo"))
	return t
}

// MemUsedMB returns MemTotal - MemAvailable in MiB, 0 when unknown.
func (r Reader) MemUsedMB() int {
	if hostHas && r.Root == "" {
		_, u := hostMemory()
		return u
	}
	t, a, err := ParseMemInfo(r.read("proc/meminfo"))
	if err != nil || a > t {
		return 0
	}
	return t - a
}

// CPUModel returns the CPU name, "" when unknown.
func (r Reader) CPUModel() string {
	if hostHas && r.Root == "" {
		return hostCPUModel()
	}
	return ParseCPUModel(r.read("proc/cpuinfo"))
}
