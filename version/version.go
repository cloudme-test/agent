// Package version reports the agent build version.
package version

import (
	"strconv"
	"time"
)

// Version is set at build time:
//
//	-ldflags "-X go.cloud.me/test-agent/version.Version=v1.2.3"
var Version = "dev"

// Arch is the canonical architecture name of this build (one of the
// proto.Arch constants, e.g. "mipsle_softfloat"). It is set at build time, like
// Version, and is never derived from runtime.GOARCH because GOARCH does not tell
// the MIPS float ABI or the ARM version, and the signed upgrade message binds
// the exact name:
//
//	-ldflags "-X go.cloud.me/test-agent/version.Arch=mipsle_softfloat"
//
// It is empty in a build that did not set it; such an agent must not apply
// upgrades, because it cannot tell which binary belongs to it.
var Arch = ""

// String returns the build version and never returns an empty string.
func String() string {
	if Version == "" {
		return "dev"
	}
	return Version
}

// BuildUnix is the build time in unix seconds, optionally set at build time:
//
//	-ldflags "-X go.cloud.me/test-agent/version.BuildUnix=1764633600"
//
// Release builds use the commit time of the tag, so the build stays
// reproducible. The agent uses it as a lower bound for a believable system
// clock; without it the bound is a fixed date (runtime/sysinfo.MinPlausible).
var BuildUnix = ""

// BuildTime returns the build time, or the zero time when BuildUnix is unset or invalid.
func BuildTime() time.Time {
	n, err := strconv.ParseInt(BuildUnix, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.Unix(n, 0)
}
