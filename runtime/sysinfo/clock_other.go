//go:build !linux && !darwin

package sysinfo

import "errors"

// KernelSynced cannot tell on this system: that is an error, never a "yes".
func KernelSynced() (bool, error) {
	return false, errors.New("sysinfo: this system does not tell whether its clock is kept")
}
