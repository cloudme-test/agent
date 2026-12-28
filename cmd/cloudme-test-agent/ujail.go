package main

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"go.cloud.me/test-agent/proto"
)

// errUjailWaits is shown to the owner of the router (status, log, LuCI).
var errUjailWaits = errors.New("after about 25 days without a restart, OpenWrt 21.02 does not start the node again; restart the router or update OpenWrt")

// ujailWaits says why the agent, once ended, would not be started again now or in the next hour;
// nil: it would.
//
// The agent runs in a jail there, and the ujail of OpenWrt 21.02 waits instead of starting its
// program while the router has been up for 24.9 to 49.7 days, and in the same half of every further
// 49.7 days: libubox computes with the uptime in signed 32-bit milliseconds (repaired there in
// 2021-11, in OpenWrt 22.03). An agent that ended to start an upgrade came back up to 25 days later.
// The hour covers a new version that does not reach the center and is rolled back.
//
// The jail does not show the agent its ujail. But one without the repair passes no environment on
// (that too came in 2021-11): the CMT_PLATFORM the init script sets is missing. It gives the agent
// a process namespace of its own, in which it is the first process.
func ujailWaits(p proto.Platform, pid int, getenv func(string) string, up time.Duration) error {
	const half, before = int64(1) << 31, int64(time.Hour / time.Millisecond)
	if p == proto.PlatformOpenWrt && pid == 1 && getenv("CMT_PLATFORM") == "" && up.Milliseconds()%(2*half) >= half-before {
		return errUjailWaits
	}
	return nil
}

// uptime reads /proc/uptime at path; 0 when it cannot be read.
func uptime(path string) time.Duration {
	b, _ := os.ReadFile(path)
	first, _, _ := strings.Cut(string(b), " ")
	sec, err := strconv.ParseFloat(first, 64)
	if err != nil {
		return 0
	}
	return time.Duration(sec * float64(time.Second))
}
