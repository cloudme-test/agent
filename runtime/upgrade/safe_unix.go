//go:build unix

package upgrade

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"go.cloud.me/test-agent/proto"
)

// On OpenWrt the bin directory is /tmp/cloudme-test/bin, in the /tmp every
// local user can write to. Whatever the launcher execs, and the state that
// names it, must not be something another user could have put there: nothing on
// the way may be writable by anyone but root and the agent's own user.

// safeDir resolves dir (a symlink in the path is fine, the bin directory may be
// one) and checks the resolved path from the root down: every directory is
// owned by root or the effective user and is not writable by group or others,
// except that a directory above dir may be a sticky one of root's, like /tmp
// (nobody else can rename or remove what is in it). It returns the resolved
// path. A dir that does not exist is an error wrapping fs.ErrNotExist.
//
// androidData is the one directory above dir that gets Android's rule
// (androidDataDir; "" on every other platform): it may also belong to
// AID_SYSTEM (uid 1000, system_server, which outranks the agent anyway) and be
// writable by its group, never by others. Android's /data is system:system
// 0771, and every writable place that survives a reboot is below it. Only the
// resolved path that equals androidData exactly gets the rule; the directories
// below it keep the strict one.
func safeDir(dir, androidData string) (string, error) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if real, err = filepath.Abs(real); err != nil {
		return "", err
	}
	var chain []string
	for p := real; ; p = filepath.Dir(p) {
		chain = append(chain, p)
		if filepath.Dir(p) == p {
			break
		}
	}
	for i := len(chain) - 1; i >= 0; i-- {
		var err error
		if i > 0 && androidData != "" && chain[i] == androidData {
			err = checkAndroidData(chain[i])
		} else {
			err = checkNode(chain[i], true, i > 0)
		}
		if err != nil {
			return "", err
		}
	}
	return real, nil
}

// aidSystem is Android's AID_SYSTEM, the owner and group of /data.
const aidSystem = 1000

// androidData is Android's /data. A constant: no build flag (-X) can move the
// directory that gets Android's rule.
const androidData = "/data"

// androidDataForTest, when set (tests only), stands in for androidData. A
// function variable, which the linker's -X cannot set.
var androidDataForTest func() string

// androidDataDir is the directory that gets Android's rule in safeDir on
// platform p: /data on android, none elsewhere.
func androidDataDir(p proto.Platform) string {
	if p != proto.PlatformAndroid {
		return ""
	}
	if androidDataForTest != nil {
		return androidDataForTest()
	}
	return androidData
}

// checkAndroidData is checkNode for Android's /data (see safeDir): a directory,
// not a link, of root, the effective user or AID_SYSTEM, that others cannot
// write; its group may.
func checkAndroidData(p string) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("upgrade: %s is not a directory", p)
	}
	uid := uint32(0)
	if sys, ok := fi.Sys().(*syscall.Stat_t); ok {
		uid = sys.Uid
	}
	if uid != 0 && uid != aidSystem && int(uid) != os.Geteuid() {
		return fmt.Errorf("upgrade: %s belongs to uid %d", p, uid)
	}
	if fi.Mode().Perm()&0o002 != 0 {
		return fmt.Errorf("upgrade: %s is writable by others (mode %v)", p, fi.Mode())
	}
	return nil
}

// safeExec returns the path to exec for the binary the state names: it must be
// an upgraded binary (BinaryPrefix) directly inside the bin directory realDir
// (resolved by safeDir), and a regular file, not a symlink, owned by root or
// the effective user and not writable by group or others.
func safeExec(realDir, path string) (string, error) {
	name := filepath.Base(path)
	if !strings.HasPrefix(name, BinaryPrefix) || !samePath(filepath.Dir(path), realDir) {
		return "", fmt.Errorf("upgrade: %s is not an upgraded binary in %s", path, realDir)
	}
	p := filepath.Join(realDir, name)
	if err := checkNode(p, false, false); err != nil {
		return "", err
	}
	return p, nil
}

// safeStateFile checks bin/state.json under the rules of safeExec (a missing
// file is fine).
func safeStateFile(realDir string) error {
	err := checkNode(filepath.Join(realDir, StateFile), false, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// readOwnFile reads the regular file p, at most max bytes, when it is the
// agent's own: not a symlink, owned by root or the effective user and not
// writable by group or others (checkNode). It is opened without following a
// link and without blocking, and checked again once open, so a fifo or device
// put in its place meanwhile is refused instead of read (the stored release key
// chain, the state).
func readOwnFile(p string, max int64) ([]byte, error) {
	if err := checkNode(p, false, false); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("upgrade: %s is not a regular file", p)
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("upgrade: %s is larger than %d bytes", p, max)
	}
	return b, nil
}

// checkNode checks one path (not followed if it is a symlink): a directory
// (dir) or a regular file, owned by root or the effective user, not writable by
// group or others unless sticky is allowed and it is a sticky directory of
// root's.
func checkNode(p string, dir, sticky bool) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		return fmt.Errorf("upgrade: %s is a symlink", p)
	case dir && !fi.IsDir():
		return fmt.Errorf("upgrade: %s is not a directory", p)
	case !dir && !fi.Mode().IsRegular():
		return fmt.Errorf("upgrade: %s is not a regular file", p)
	}
	uid := uint32(0)
	if sys, ok := fi.Sys().(*syscall.Stat_t); ok {
		uid = sys.Uid
	}
	if uid != 0 && int(uid) != os.Geteuid() {
		return fmt.Errorf("upgrade: %s belongs to uid %d", p, uid)
	}
	if fi.Mode().Perm()&0o022 != 0 && !(sticky && fi.Mode()&fs.ModeSticky != 0 && uid == 0) {
		return fmt.Errorf("upgrade: %s is writable by group or others (mode %v)", p, fi.Mode())
	}
	return nil
}
