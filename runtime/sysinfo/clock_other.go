//go:build !linux

package sysinfo

// KernelSynced is always true where adjtimex is unavailable.
func KernelSynced() (bool, error) { return true, nil }
