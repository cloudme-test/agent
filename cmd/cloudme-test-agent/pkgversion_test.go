package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.cloud.me/test-agent/proto"
)

// v1.5: on platform openwrt the agent sends the version of the package that
// installed it (the line packaging writes to packageVersionFile, without its
// newline). A missing, unreadable or invalid file, and every other platform,
// leave hello's package_version out; it never sends an invalid value.
func TestPackageVersion(t *testing.T) {
	dir := t.TempDir()
	write := func(name, s string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ipk := write("ipk", "1.5.0-1\n")
	apk := write("apk", "1.5.0-r1\n")
	max := write("max", strings.Repeat("1", proto.MaxPackageVersionBytes)+"\n")
	for _, c := range []struct {
		name string
		p    proto.Platform
		file string
		want string
	}{
		{"ipk", proto.PlatformOpenWrt, ipk, "1.5.0-1"},
		{"apk", proto.PlatformOpenWrt, apk, "1.5.0-r1"},
		{"no newline", proto.PlatformOpenWrt, write("bare", "1.5.0-1"), "1.5.0-1"},
		{"32 bytes", proto.PlatformOpenWrt, max, strings.Repeat("1", proto.MaxPackageVersionBytes)},
		{"missing", proto.PlatformOpenWrt, filepath.Join(dir, "none"), ""},
		{"a directory", proto.PlatformOpenWrt, dir, ""},
		{"empty", proto.PlatformOpenWrt, write("empty", ""), ""},
		{"just a newline", proto.PlatformOpenWrt, write("nl", "\n"), ""},
		{"33 bytes", proto.PlatformOpenWrt, write("long", strings.Repeat("1", proto.MaxPackageVersionBytes+1)+"\n"), ""},
		{"a long file", proto.PlatformOpenWrt, write("huge", "1.5.0-1\n"+strings.Repeat("x", 4096)), ""},
		{"two lines", proto.PlatformOpenWrt, write("two", "1.5.0-1\n1.5.0-1\n"), ""},
		{"crlf", proto.PlatformOpenWrt, write("crlf", "1.5.0-1\r\n"), ""},
		{"two newlines", proto.PlatformOpenWrt, write("nlnl", "1.5.0-1\n\n"), ""},
		{"leading space", proto.PlatformOpenWrt, write("space", " 1.5.0-1\n"), ""},
		{"no digit first", proto.PlatformOpenWrt, write("v", "v1.5.0\n"), ""},
		{"package name", proto.PlatformOpenWrt, write("name", "cloudme-test-agent 1.5.0-1\n"), ""},
		{"linux", proto.PlatformLinux, ipk, ""},
		{"docker", proto.PlatformDocker, ipk, ""},
		{"android", proto.PlatformAndroid, ipk, ""},
	} {
		if got := packageVersion(c.p, c.file); got != c.want {
			t.Errorf("%s: packageVersion = %q, want %q", c.name, got, c.want)
		}
	}
}

// The path is the one both OpenWrt packages install (package.json's
// version_file) and the init script mounts into the jail.
func TestPackageVersionFileMatchesThePackages(t *testing.T) {
	for _, pkg := range []string{"openwrt", "openwrt-tmp"} {
		spec, err := os.ReadFile(filepath.Join("..", "..", "packaging", pkg, "package.json"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(spec), `"version_file": "`+packageVersionFile+`"`) {
			t.Errorf("%s/package.json does not install %s", pkg, packageVersionFile)
		}
		init, err := os.ReadFile(filepath.Join("..", "..", "packaging", pkg, "root", "etc", "init.d", "cloudme-test"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(init), "VERSION_FILE="+packageVersionFile+"\n") {
			t.Errorf("%s's init script does not mount %s", pkg, packageVersionFile)
		}
	}
}
