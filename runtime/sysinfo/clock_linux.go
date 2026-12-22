//go:build linux

package sysinfo

import "syscall"

// KernelSynced asks the kernel (adjtimex, read-only) whether an NTP daemon
// disciplines the clock. busybox ntpd (OpenWrt sysntpd, Merlin) clears
// STA_UNSYNC once it has synced.
func KernelSynced() (bool, error) {
	const timeError = 5      // TIME_ERROR
	const staUnsync = 0x0040 // STA_UNSYNC
	var tx syscall.Timex     // Modes == 0: query only, never adjusts the clock
	state, err := syscall.Adjtimex(&tx)
	if err != nil {
		return false, err
	}
	return state != timeError && tx.Status&staUnsync == 0, nil
}
