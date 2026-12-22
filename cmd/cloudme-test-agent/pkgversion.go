package main

import (
	"io"
	"os"
	"strings"

	"go.cloud.me/test-agent/proto"
)

// packageVersionFile is where both OpenWrt packages install their own version
// (v1.5; package.json's version_file): one line, such as 1.5.0-1 (ipk) or
// 1.5.0-r1 (apk). The init script mounts it read-only into the jail.
const packageVersionFile = "/usr/share/cloudme-test/package-version"

// packageVersion is hello's package_version (v1.5): the line in file without
// its trailing newline, on platform openwrt only. Any other platform, a file
// that is missing or unreadable, and a line that is not
// proto.ValidPackageVersion give "", so the hello leaves the field out. It
// reads at most MaxPackageVersionBytes plus two bytes, enough to tell a valid
// line and its newline from a longer file.
func packageVersion(p proto.Platform, file string) string {
	if p != proto.PlatformOpenWrt {
		return ""
	}
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, proto.MaxPackageVersionBytes+2))
	if err != nil {
		return ""
	}
	if s := strings.TrimSuffix(string(b), "\n"); proto.ValidPackageVersion(s) {
		return s
	}
	return ""
}
