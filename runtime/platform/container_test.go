package platform

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"go.cloud.me/test-agent/proto"
)

func boolPtr(b bool) *bool { return &b }

func showBool(b *bool) string {
	if b == nil {
		return "nil"
	}
	return strconv.FormatBool(*b)
}

// Container tells Docker from Podman by the file each engine puts into its containers, and a
// Podman container that runs without root by the rootless= line of /run/.containerenv (Podman writes it for
// privileged containers only) or, without one, by the agent's user namespace (/proc/self/uid_map other than the
// identity map of the initial namespace). A container of platform docker with neither file is Docker's; outside a
// container there is no engine. A file it cannot read only leaves the answer out. Only the container image (platform
// docker) reports anything: any other platform, in a container or not, reports nothing: no
// container facts are collected from a node that did not install the container image.
func TestContainer(t *testing.T) {
	identity := "         0          0 4294967295\n"
	userns := "         0       1000          1\n         1     100000      65536\n"
	podman, docker := proto.ContainerPodman, proto.ContainerDocker
	for _, c := range []struct {
		name     string
		p        proto.Platform
		files    map[string]string // path under the root -> contents; a path ending in "/" is a directory
		engine   string
		rootless *bool
	}{
		{"no container", proto.PlatformLinux, nil, "", nil},
		{"no container, a user namespace", proto.PlatformLinux, map[string]string{"proc/self/uid_map": userns}, "", nil},
		{"the image's platform alone", proto.PlatformDocker, nil, docker, boolPtr(false)},
		{"docker", proto.PlatformDocker, map[string]string{".dockerenv": "", "proc/self/uid_map": identity}, docker, boolPtr(false)},
		{"docker, the linux build reports nothing", proto.PlatformLinux, map[string]string{".dockerenv": ""}, "", nil},
		{"docker, the openwrt build reports nothing", proto.PlatformOpenWrt, map[string]string{".dockerenv": "", "proc/self/uid_map": identity}, "", nil},
		{"docker, the merlin build reports nothing", proto.PlatformMerlin, map[string]string{".dockerenv": ""}, "", nil},
		{"rootless docker is not told apart", proto.PlatformDocker, map[string]string{".dockerenv": "", "proc/self/uid_map": userns}, docker, boolPtr(false)},
		{"podman with root", proto.PlatformDocker, map[string]string{"run/.containerenv": "", "proc/self/uid_map": identity}, podman, boolPtr(false)},
		{"podman without root", proto.PlatformDocker, map[string]string{"run/.containerenv": "", "proc/self/uid_map": userns}, podman, boolPtr(true)},
		{"privileged podman without root", proto.PlatformDocker,
			map[string]string{"run/.containerenv": "engine=\"podman-5.4.2\"\nname=\"x\"\nrootless=1\n", "proc/self/uid_map": identity}, podman, boolPtr(true)},
		{"privileged podman with root", proto.PlatformDocker,
			map[string]string{"run/.containerenv": "engine=\"podman-5.4.2\"\nrootless=0\n", "proc/self/uid_map": userns}, podman, boolPtr(false)},
		{"podman wins over .dockerenv", proto.PlatformDocker,
			map[string]string{"run/.containerenv": "", ".dockerenv": "", "proc/self/uid_map": identity}, podman, boolPtr(false)},
		{"podman, the linux build reports nothing", proto.PlatformLinux, map[string]string{"run/.containerenv": "", "proc/self/uid_map": userns}, "", nil},
		{"podman, the android build reports nothing", proto.PlatformAndroid, map[string]string{"run/.containerenv": "rootless=1\n", "proc/self/uid_map": userns}, "", nil},
		{"podman, nothing readable", proto.PlatformDocker, map[string]string{"run/.containerenv": ""}, podman, nil},
		{"podman, an empty uid_map", proto.PlatformDocker, map[string]string{"run/.containerenv": "", "proc/self/uid_map": ""}, podman, nil},
		{"podman, .containerenv a directory", proto.PlatformDocker, map[string]string{"run/.containerenv/": "", "proc/self/uid_map": userns}, podman, boolPtr(true)},
		{"podman, rootless=yes is no answer", proto.PlatformDocker,
			map[string]string{"run/.containerenv": "rootless=yes\n", "proc/self/uid_map": identity}, podman, boolPtr(false)},
		{"podman, a long .containerenv", proto.PlatformDocker,
			map[string]string{"run/.containerenv": strings.Repeat("x", 8192) + "\nrootless=1\n", "proc/self/uid_map": identity}, podman, boolPtr(false)},
	} {
		root := t.TempDir()
		for rel, body := range c.files {
			if strings.HasSuffix(rel, "/") {
				if err := os.MkdirAll(filepath.Join(root, rel), 0o755); err != nil {
					t.Fatal(err)
				}
				continue
			}
			p := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		engine, rootless := Container(root, c.p)
		if engine != c.engine || showBool(rootless) != showBool(c.rootless) {
			t.Errorf("%s: Container = %q, %s; want %q, %s", c.name, engine, showBool(rootless), c.engine, showBool(c.rootless))
		}
	}
}
