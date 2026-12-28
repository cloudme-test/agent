package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

func TestTheDaysAnOldUjailWaits(t *testing.T) {
	const day, limit = 24 * time.Hour, (1 << 31) * time.Millisecond // 24.86 days
	none := func(string) string { return "" }
	passed := func(k string) string { return map[string]string{"CMT_PLATFORM": "openwrt"}[k] }
	for up, waits := range map[time.Duration]bool{
		0: false, 24 * day: false, limit - time.Hour - time.Second: false,
		limit - time.Hour: true, limit: true, 2156040638 * time.Millisecond: true, 49 * day: true, 2*limit - time.Second: true,
		2 * limit: false, 60 * day: false, 75 * day: true, 99 * day: true, 100 * day: false,
	} {
		if err := ujailWaits(proto.PlatformOpenWrt, 1, none, up); (err != nil) != waits {
			t.Errorf("up for %v: %v, want waits = %v", up, err, waits)
		}
		// A ujail that passes the environment on has the repair; outside of a jail, and on
		// every other platform, there is no ujail.
		for name, err := range map[string]error{
			"a newer ujail": ujailWaits(proto.PlatformOpenWrt, 1, passed, up),
			"no jail":       ujailWaits(proto.PlatformOpenWrt, 4711, none, up),
			"docker":        ujailWaits(proto.PlatformDocker, 1, none, up),
			"merlin":        ujailWaits(proto.PlatformMerlin, 1, none, up),
		} {
			if err != nil {
				t.Errorf("%s, up for %v: %v", name, up, err)
			}
		}
	}
}

func TestUptime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "uptime")
	if up := uptime(path); up != 0 {
		t.Errorf("no file: %v", up)
	}
	for text, want := range map[string]time.Duration{"2156040.63 8413229.12\n": 2156040630 * time.Millisecond, "": 0, "x y\n": 0} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if up := uptime(path); up != want {
			t.Errorf("%q: %v, want %v", text, up, want)
		}
	}
}
