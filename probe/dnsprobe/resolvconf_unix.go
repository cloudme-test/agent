//go:build unix

package dnsprobe

import (
	"errors"
	"io"
	"os"
	"syscall"
)

// trustedUID is the owner a resolver file under /tmp must have. Tests change
// it; the CI container runs as root and tests as other users still work.
var trustedUID uint32

var errUntrustedFile = errors.New("dnsprobe: resolver file is not a regular file owned by root and closed to others")

// readTrusted opens path without following a symlink, checks the file that
// was opened (not the path again) and reads it. The open is non-blocking
// because a FIFO that a local user made at the path would otherwise block it
// until someone writes; the regular-file check then rejects the FIFO before
// anything is read. O_NONBLOCK changes nothing for a regular file.
func readTrusted(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || !fi.Mode().IsRegular() || st.Uid != trustedUID || fi.Mode().Perm()&0o022 != 0 {
		return nil, errUntrustedFile
	}
	return io.ReadAll(io.LimitReader(f, maxResolvFileBytes))
}
