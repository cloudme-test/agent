package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

func TestProfiles(t *testing.T) {
	cases := map[proto.Platform]Profile{
		proto.PlatformLinux: {Platform: proto.PlatformLinux, ConfigDir: "/var/lib/cloudme-test", SettingsDir: "/etc/cloudme-test",
			StateDir: "/var/lib/cloudme-test", RunDir: "/run/cloudme-test", BinDir: "/var/lib/cloudme-test/bin",
			DefaultMaxConcurrency: 16, ResultBufferBytes: 8 << 20},
		proto.PlatformDocker: {Platform: proto.PlatformDocker, ConfigDir: "/data", SettingsDir: "/data", StateDir: "/data", RunDir: "/data/run",
			BinDir: "/data/bin", DefaultMaxConcurrency: 16, ResultBufferBytes: 8 << 20, StatusCountsEvery: 5 * time.Minute}, // a volume
		proto.PlatformOpenWrt: {Platform: proto.PlatformOpenWrt, Router: true, ConfigDir: "/etc/cloudme-test", SettingsDir: "/etc/cloudme-test",
			StateDir: "/etc/cloudme-test/state", RunDir: "/tmp/cloudme-test", BinDir: "/tmp/cloudme-test/bin",
			DefaultMaxConcurrency: 4, ResultBufferBytes: 1 << 20, DefaultMemLimitMB: 48},
		proto.PlatformMerlin: {Platform: proto.PlatformMerlin, Router: true, ConfigDir: "/jffs/addons/cloudme-test",
			SettingsDir: "/jffs/addons/cloudme-test", StateDir: "/jffs/addons/cloudme-test/state", RunDir: "/tmp/cloudme-test",
			BinDir: "/jffs/addons/cloudme-test/bin", DefaultMaxConcurrency: 4, ResultBufferBytes: 1 << 20, DefaultMemLimitMB: 48},
		// v1.5: a rooted phone. The agent runs as root (Magisk), so it may write its settings
		// directory; everything lives in /data/adb, outside the module directory, which a
		// module update replaces. The phone tier: 4 tasks at once, no memory limit.
		proto.PlatformAndroid: {Platform: proto.PlatformAndroid, ConfigDir: "/data/adb/cloudme-test", SettingsDir: "/data/adb/cloudme-test",
			StateDir: "/data/adb/cloudme-test/state", RunDir: "/data/adb/cloudme-test/run", BinDir: "/data/adb/cloudme-test/bin",
			DefaultMaxConcurrency: 4, ResultBufferBytes: 8 << 20, StatusCountsEvery: 5 * time.Minute}, // the phone's flash
		// A Mac: the paths the installer makes. The agent's account writes only the
		// state directory, the run directory and its log.
		proto.PlatformMacOS: {Platform: proto.PlatformMacOS, ConfigDir: "/private/var/db/cloudme-test", SettingsDir: "/Library/cloudme-test/etc",
			StateDir: "/private/var/db/cloudme-test", RunDir: "/Library/cloudme-test/run", BinDir: "/private/var/db/cloudme-test/bin",
			DefaultMaxConcurrency: 16, ResultBufferBytes: 8 << 20, StatusCountsEvery: 5 * time.Minute},
	}
	for p, want := range cases {
		got, err := For(p)
		if err != nil {
			t.Fatal(err)
		}
		// Servers save traffic counters every 5 minutes, routers every 30
		// (flash wear); check it before zeroing it for the struct comparison.
		wantSave := 5 * time.Minute
		if want.Router {
			wantSave = 30 * time.Minute
		}
		if got.TrafficSaveEvery != wantSave {
			t.Errorf("%s: TrafficSaveEvery = %v, want %v", p, got.TrafficSaveEvery, wantSave)
		}
		got.TrafficSaveEvery = 0
		if got != want {
			t.Errorf("%s:\n got %+v\nwant %+v", p, got, want)
		}
	}
	if _, err := For("windows"); err == nil {
		t.Error("unknown platform accepted")
	}
}

// detectLinux is Detect in a build for Linux, which every platform but macOS runs.
func detectLinux(root string, getenv func(string) string) proto.Platform {
	return detect(root, getenv, "linux")
}

// A build for macOS says macos, also with files of other systems around it; the
// environment still has the last word, as everywhere.
func TestDetectMacOS(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".dockerenv"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := detect(root, func(string) string { return "" }, "darwin"); got != proto.PlatformMacOS {
		t.Errorf("a Mac: %s", got)
	}
	if got := detect(root, func(string) string { return "macos" }, "linux"); got != proto.PlatformMacOS {
		t.Errorf("CMT_PLATFORM=macos: %s", got)
	}
	want := proto.PlatformDocker
	if runtime.GOOS == "darwin" {
		want = proto.PlatformMacOS
	}
	if got := Detect(root, func(string) string { return "" }); got != want {
		t.Errorf("Detect = %s in a build for %s", got, runtime.GOOS)
	}
}

func TestDetect(t *testing.T) {
	noenv := func(string) string { return "" }
	root := t.TempDir()
	if got := detectLinux(root, noenv); got != proto.PlatformLinux {
		t.Fatalf("empty root: %s", got)
	}
	if got := detectLinux(root, func(k string) string {
		if k == "CMT_PLATFORM" {
			return "merlin"
		}
		return ""
	}); got != proto.PlatformMerlin {
		t.Fatalf("env override: %s", got)
	}
	if got := detectLinux(root, func(k string) string {
		if k == "CMT_PLATFORM" {
			return "windows"
		}
		return ""
	}); got != proto.PlatformLinux {
		t.Fatalf("unknown CMT_PLATFORM must fall back to detection: %s", got)
	}
	touch := func(rel string) {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, nil, 0o644)
	}
	_ = os.MkdirAll(filepath.Join(root, "jffs"), 0o755)
	touch("usr/sbin/nvram")
	if got := detectLinux(root, noenv); got != proto.PlatformMerlin {
		t.Fatalf("merlin: %s", got)
	}
	if got := detectLinux(root, func(k string) string {
		if k == "CMT_PLATFORM" {
			return "android"
		}
		return ""
	}); got != proto.PlatformAndroid {
		t.Fatalf("env override android: %s", got)
	}
	touch("etc/openwrt_release")
	if got := detectLinux(root, noenv); got != proto.PlatformOpenWrt {
		t.Fatalf("openwrt: %s", got)
	}
	touch(".dockerenv")
	if got := detectLinux(root, noenv); got != proto.PlatformDocker {
		t.Fatalf("docker: %s", got)
	}
}

// An Android system has /system/build.prop and the zygote's app_process; a
// build.prop alone (a Linux distribution that ships one) is not Android.
func TestDetectAndroid(t *testing.T) {
	noenv := func(string) string { return "" }
	touch := func(root, rel string) {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, nil, 0o644)
	}
	for _, zygote := range []string{"system/bin/app_process64", "system/bin/app_process32", "system/bin/app_process"} {
		root := t.TempDir()
		touch(root, "system/build.prop")
		if got := detectLinux(root, noenv); got != proto.PlatformLinux {
			t.Fatalf("build.prop alone: %s", got)
		}
		touch(root, zygote)
		if got := detectLinux(root, noenv); got != proto.PlatformAndroid {
			t.Fatalf("%s: %s", zygote, got)
		}
	}
	root := t.TempDir()
	touch(root, "system/bin/app_process64")
	if got := detectLinux(root, noenv); got != proto.PlatformLinux {
		t.Fatalf("app_process alone: %s", got)
	}
}
