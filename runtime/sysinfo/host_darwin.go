package sysinfo

import (
	"encoding/binary"
	"math"

	"golang.org/x/sys/unix"
)

// What macOS tells of the machine, all by sysctl: how busy it is, its memory and
// the name of its processor. Nothing that names the machine or its owner is read.
// What cannot be read is 0 or "", as on Linux.

const hostHas = true

// hostLoad1 is the 1-minute load average: struct loadavg, three fixed-point
// numbers of 32 bits and, at the next multiple of 8, their scale.
func hostLoad1() float64 {
	b, err := unix.SysctlRaw("vm.loadavg")
	if err != nil {
		return 0
	}
	return loadOf(b)
}

func loadOf(b []byte) float64 {
	if len(b) < 24 {
		return 0
	}
	scale := binary.LittleEndian.Uint64(b[16:])
	if scale == 0 || scale > math.MaxUint32 {
		return 0
	}
	return float64(binary.LittleEndian.Uint32(b)) / float64(scale)
}

// number reads a count, which the system gives in 4 or in 8 bytes.
func number(name string) (n uint64, ok bool) {
	b, err := unix.SysctlRaw(name)
	switch {
	case err == nil && len(b) == 4:
		return uint64(binary.LittleEndian.Uint32(b)), true
	case err == nil && len(b) == 8:
		return binary.LittleEndian.Uint64(b), true
	}
	return 0, false
}

// pageSize is the unit of the system's counts of pages. hw.pagesize is not: that is
// the page of this process, 4 KiB for a program for Intel on Apple silicon.
func pageSize() (uint64, bool) { return number("vm.pagesize") }

// hostMemory is the memory of the machine and what is in use of it, in MiB. As
// MemAvailable on Linux, what the system can take back at once is not in use:
// free pages, the pages of files, and purgeable ones.
func hostMemory() (totalMB, usedMB int) {
	total, ok := number("hw.memsize")
	if !ok {
		return 0, 0
	}
	size, ok := pageSize()
	if !ok {
		return int(total >> 20), 0
	}
	var available uint64
	for _, name := range []string{"vm.page_free_count", "vm.page_pageable_external_count", "vm.page_purgeable_count"} {
		n, ok := number(name)
		if !ok {
			return int(total >> 20), 0
		}
		available += n * size
	}
	return int(total >> 20), int((total - min(available, total)) >> 20)
}

// hostCPUModel is the processor's name, such as "Apple M4".
func hostCPUModel() string {
	s, err := unix.Sysctl("machdep.cpu.brand_string")
	if err != nil {
		return ""
	}
	return sanitizeCPUModel(s)
}
