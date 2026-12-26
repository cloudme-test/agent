//go:build !linux && !darwin

package traceprobe

import (
	"errors"
	"syscall"
)

func prepareSYN(syscall.RawConn, bool, int) (int, error) {
	return 0, errors.New("traceprobe: TCP traceroute is only implemented on Linux and macOS")
}
