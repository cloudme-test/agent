//go:build linux

package upgrade

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.cloud.me/test-agent/keys"
	"go.cloud.me/test-agent/proto"
)

// The release key chain with the Android rule of safe_androiddata_test.go: a
// phone's state directory lies below /data, which is system:system 0771. The
// chain is kept there on the android platform, where safeDir gets
// androidDataDir; on another platform the same directory is not safe and the
// chain stays in memory.
//
// Preconditions (like safe_androiddata_test.go): it runs as root, to give a
// directory to uid 1000, and t.TempDir lies below a safe path (root's sticky
// /tmp). Both hold in a container that runs the tests as root, as in CI.
// Elsewhere (Linux as a user, sudo -E with a user TMPDIR) it fails by design
// instead of being skipped. Only Linux builds run on Android.
func TestChainStateDirectoryBelowAndroidData(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Fatal("not root, so it cannot give a directory to uid 1000: the tests run as root (in a container)")
	}
	for _, tc := range []struct {
		platform proto.Platform
		kept     bool
	}{{proto.PlatformAndroid, true}, {proto.PlatformLinux, false}} {
		t.Run(string(tc.platform), func(t *testing.T) {
			c := newChainFix(t)
			root := filepath.Dir(c.state)
			if _, err := safeDir(root, ""); err != nil {
				t.Fatalf("the temporary directory is not under a safe path: where the tests run (root, a root-owned sticky /tmp in the run-go.sh containers) it is: %v", err)
			}
			data := filepath.Join(root, "data")
			state := filepath.Join(data, "adb", "cloudme-test", "state")
			if err := os.MkdirAll(state, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, d := range []string{data, filepath.Join(data, "adb"), filepath.Join(data, "adb", "cloudme-test")} {
				chmod(t, d, 0o755)
			}
			if err := os.Chown(data, 1000, 1000); err != nil {
				t.Fatal(err)
			}
			chmod(t, data, 0o771)
			androidDataForTest = func() string { return data }
			t.Cleanup(func() { androidDataForTest = nil })

			c.publish(t, []keys.Link{c.link(t, 2, c.priv, c.k2, fpOf(c.k3), c.now.Add(30*24*time.Hour))})
			o := c.options(c.self, proto.ChannelStable)
			o.Platform = tc.platform
			o.KeyNext, o.StateDir = fpOf(c.k2), state
			up := c.offer(t, "v2.0.0", []byte("v2.0.0"), "agent-v2.0.0")
			sig, err := proto.SignUpgrade(c.k2, up, tc.platform, proto.ArchAMD64)
			if err != nil {
				t.Fatal(err)
			}
			up.Signature = sig
			u := New(o)
			installs(t, u, up)
			wantKeys(t, "after the walk", u.ReleaseKeys(), c.k2, c.priv)
			_, err = os.Lstat(filepath.Join(state, ChainFile))
			if kept := err == nil; kept != tc.kept {
				t.Fatalf("chain kept in %s: %v (%v), want %v", state, kept, err, tc.kept)
			}
		})
	}
}
