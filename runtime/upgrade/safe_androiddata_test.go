//go:build linux

package upgrade

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"go.cloud.me/test-agent/proto"
)

// v1.5: on Android /data is system:system 0771 (AID_SYSTEM, uid 1000), and the
// bin directory /data/adb/cloudme-test/bin lies below it. On the android
// platform that one directory may belong to uid 0 or 1000 and be writable by its
// group; others may never write it, and every other directory on the way keeps
// the strict rule. Other platforms keep the strict rule everywhere.
func TestSafeDirAndroidData(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Fatal("not root, so it cannot give directories to uid 1000: the tests run as root (in a container, and in the OpenWrt guests of packaging/test/openwrt-exec-all.sh)")
	}
	// mk builds <tmp>/data/adb/cloudme-test/bin, every directory 0755 and root's,
	// and returns the stand-in for /data and the bin directory.
	mk := func(t *testing.T) (data, bin string) {
		root := t.TempDir()
		chmod(t, root, 0o755)
		data = filepath.Join(root, "data")
		bin = filepath.Join(data, "adb", "cloudme-test", "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, d := range []string{data, filepath.Join(data, "adb"), filepath.Join(data, "adb", "cloudme-test"), bin} {
			chmod(t, d, 0o755)
		}
		return data, bin
	}
	chown := func(t *testing.T, p string, uid, gid int) {
		t.Helper()
		if err := os.Chown(p, uid, gid); err != nil {
			t.Fatal(err)
		}
	}
	// The temporary directory's own ancestors must pass the strict rule for any
	// case to mean something.
	if _, bin := mk(t); func() error { _, err := safeDir(bin, ""); return err }() != nil {
		t.Fatal("the temporary directory is not under a safe path: where the tests run (root, a root-owned sticky /tmp in the run-go.sh containers and the OpenWrt guests) it is")
	}

	ok := map[string]func(t *testing.T, data, bin string){
		"data of system, 0771":   func(t *testing.T, data, _ string) { chown(t, data, 1000, 1000); chmod(t, data, 0o771) },
		"data of root, 0771":     func(t *testing.T, data, _ string) { chmod(t, data, 0o771) },
		"data of system, 0755":   func(t *testing.T, data, _ string) { chown(t, data, 1000, 1000) },
		"data of root, 0755 too": func(t *testing.T, _, _ string) {},
	}
	for name, set := range ok {
		t.Run("android accepts "+name, func(t *testing.T) {
			data, bin := mk(t)
			set(t, data, bin)
			if _, err := safeDir(bin, data); err != nil {
				t.Fatalf("refused: %v", err)
			}
		})
	}
	refused := map[string]func(t *testing.T, data, bin string){
		"data writable by others":         func(t *testing.T, data, _ string) { chown(t, data, 1000, 1000); chmod(t, data, 0o773) },
		"data of another uid":             func(t *testing.T, data, _ string) { chown(t, data, 1001, 1000); chmod(t, data, 0o771) },
		"adb of system":                   func(t *testing.T, data, _ string) { chown(t, filepath.Join(data, "adb"), 1000, 1000) },
		"adb writable by the group":       func(t *testing.T, data, _ string) { chmod(t, filepath.Join(data, "adb"), 0o771) },
		"bin of system":                   func(t *testing.T, _, bin string) { chown(t, bin, 1000, 1000) },
		"bin writable by the group":       func(t *testing.T, _, bin string) { chmod(t, bin, 0o775) },
		"data sticky and others-writable": func(t *testing.T, data, _ string) { chmod(t, data, 0o777|fs.ModeSticky) },
	}
	for name, spoil := range refused {
		t.Run("android refuses "+name, func(t *testing.T) {
			data, bin := mk(t)
			spoil(t, data, bin)
			if _, err := safeDir(bin, data); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	// Linux and the routers: /data gets no exception.
	t.Run("other platforms refuse data of system", func(t *testing.T) {
		data, bin := mk(t)
		chown(t, data, 1000, 1000)
		if _, err := safeDir(bin, ""); err == nil {
			t.Fatal("accepted without the android rule")
		}
	})
	t.Run("other platforms refuse data writable by the group", func(t *testing.T) {
		data, bin := mk(t)
		chmod(t, data, 0o771)
		if _, err := safeDir(bin, ""); err == nil {
			t.Fatal("accepted without the android rule")
		}
	})
	// The exception names one directory: a link in its place resolves elsewhere
	// and gets the strict rule.
	t.Run("android rule follows no link", func(t *testing.T) {
		data, bin := mk(t)
		chown(t, data, 1000, 1000)
		chmod(t, data, 0o771)
		link := filepath.Join(filepath.Dir(data), "data-link")
		if err := os.Symlink(data, link); err != nil {
			t.Fatal(err)
		}
		if _, err := safeDir(bin, link); err == nil {
			t.Fatal("accepted through a link")
		}
	})
	t.Run("missing bin directory is ErrNotExist", func(t *testing.T) {
		data, bin := mk(t)
		if _, err := safeDir(filepath.Join(bin, "nope"), data); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestAndroidDataDir(t *testing.T) {
	for _, p := range []proto.Platform{proto.PlatformLinux, proto.PlatformDocker, proto.PlatformOpenWrt, proto.PlatformMerlin, ""} {
		if got := androidDataDir(p); got != "" {
			t.Errorf("%q: %q, want none", p, got)
		}
	}
	if got := androidDataDir(proto.PlatformAndroid); got != "/data" {
		t.Errorf("android: %q, want /data", got)
	}
}
