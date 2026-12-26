// Package platform knows where the agent keeps its files on each supported
// platform and which resource defaults apply.
package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"go.cloud.me/test-agent/proto"
)

// Profile holds the per-platform defaults.
type Profile struct {
	Platform              proto.Platform
	Router                bool
	ConfigDir             string // identity.json, which the agent writes
	SettingsDir           string // agent.conf: the owner's settings, which the agent only reads
	StateDir              string // traffic counters, bootstrap cache
	RunDir                string // status.json; RAM on routers and under /run
	BinDir                string // self-updated binaries and state.json
	DefaultMaxConcurrency int
	ResultBufferBytes     int
	DefaultMemLimitMB     int // 0 = no GOMEMLIMIT
	TrafficSaveEvery      time.Duration
	// StatusCountsEvery is how long the counts in status.json may be behind
	// where RunDir is no RAM: nothing else moves so often, and every write
	// wears the flash. 0: they are never behind for longer than a few seconds.
	StatusCountsEvery time.Duration
}

// statusCountsFlash is StatusCountsEvery on a disk or flash.
const statusCountsFlash = 5 * time.Minute

// For returns the defaults for p. An unknown platform is an error; this is
// also the validity check for a proto.Platform value.
func For(p proto.Platform) (Profile, error) {
	server := Profile{Platform: p, DefaultMaxConcurrency: 16, ResultBufferBytes: 8 << 20, TrafficSaveEvery: 5 * time.Minute}
	router := Profile{Platform: p, Router: true, DefaultMaxConcurrency: 4, ResultBufferBytes: 1 << 20,
		DefaultMemLimitMB: 48, TrafficSaveEvery: 30 * time.Minute} // flash wear: save rarely
	switch p {
	case proto.PlatformLinux:
		// /etc/cloudme-test is root's (root:cloudme-test 0750): the agent can read its
		// settings there but not change them. Everything it writes is in /var/lib.
		server.ConfigDir, server.SettingsDir, server.StateDir = "/var/lib/cloudme-test", "/etc/cloudme-test", "/var/lib/cloudme-test"
		server.RunDir, server.BinDir = "/run/cloudme-test", "/var/lib/cloudme-test/bin"
		return server, nil
	case proto.PlatformDocker:
		server.ConfigDir, server.SettingsDir, server.StateDir, server.RunDir, server.BinDir = "/data", "/data", "/data", "/data/run", "/data/bin"
		server.StatusCountsEvery = statusCountsFlash
		return server, nil
	case proto.PlatformOpenWrt:
		router.ConfigDir, router.SettingsDir, router.StateDir = "/etc/cloudme-test", "/etc/cloudme-test", "/etc/cloudme-test/state"
		router.RunDir, router.BinDir = "/tmp/cloudme-test", "/tmp/cloudme-test/bin"
		return router, nil
	case proto.PlatformMerlin:
		router.ConfigDir, router.SettingsDir = "/jffs/addons/cloudme-test", "/jffs/addons/cloudme-test"
		router.StateDir = "/jffs/addons/cloudme-test/state"
		router.RunDir, router.BinDir = "/tmp/cloudme-test", "/jffs/addons/cloudme-test/bin"
		return router, nil
	case proto.PlatformAndroid:
		// A rooted phone (v1.5): the Magisk module starts the agent as root, so, as on a
		// router, it reads its settings from the directory it writes. Everything is in
		// /data/adb (root only), outside the module's own directory, which a module
		// update replaces. The phone tier runs 4 tasks at once and has no memory limit.
		const dir = "/data/adb/cloudme-test"
		server.ConfigDir, server.SettingsDir, server.StateDir = dir, dir, dir+"/state"
		server.RunDir, server.BinDir = dir+"/run", dir+"/bin"
		server.DefaultMaxConcurrency = 4
		server.StatusCountsEvery = statusCountsFlash
		return server, nil
	case proto.PlatformMacOS:
		// launchd starts the agent under an account of its own. As on Linux it can
		// read its settings (root's directory in /Library) but not change them;
		// everything it keeps is in /private/var/db, which only that account can
		// open. status.json lies where every user can read it: status needs no sudo.
		const dir = "/private/var/db/cloudme-test"
		server.ConfigDir, server.SettingsDir, server.StateDir = dir, "/Library/cloudme-test/etc", dir
		server.RunDir, server.BinDir = "/Library/cloudme-test/run", dir+"/bin"
		server.StatusCountsEvery = statusCountsFlash
		return server, nil
	}
	return Profile{}, fmt.Errorf("platform: unknown platform %q", p)
}

// Detect guesses the platform from the filesystem under root ("/" in
// production). CMT_PLATFORM overrides the guess; packages always set it.
//
// CMT_PLATFORM is read from the environment only (the installers set it). It is
// not a settings key: writing it into agent.conf only produces an "unknown key"
// warning from the settings package.
//
// A build for macOS is on a Mac whatever lies in its filesystem.
func Detect(root string, getenv func(string) string) proto.Platform {
	return detect(root, getenv, runtime.GOOS)
}

func detect(root string, getenv func(string) string, goos string) proto.Platform {
	if p := proto.Platform(getenv("CMT_PLATFORM")); p != "" {
		if _, err := For(p); err == nil {
			return p
		}
	}
	if goos == "darwin" {
		return proto.PlatformMacOS
	}
	exists := func(rel string) bool { _, err := os.Stat(filepath.Join(root, rel)); return err == nil }
	switch {
	case exists(".dockerenv"):
		return proto.PlatformDocker
	case exists("etc/openwrt_release"):
		return proto.PlatformOpenWrt
	case exists("jffs") && (exists("usr/sbin/nvram") || exists("bin/nvram")):
		return proto.PlatformMerlin
	case exists("system/build.prop") &&
		(exists("system/bin/app_process64") || exists("system/bin/app_process32") || exists("system/bin/app_process")):
		return proto.PlatformAndroid
	}
	return proto.PlatformLinux
}
