package platform

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"go.cloud.me/test-agent/proto"
)

// maxContainerFile bounds what Container reads of one file: /run/.containerenv
// and /proc/self/uid_map hold a few short lines.
const maxContainerFile = 4096

// Container tells which container engine runs the agent, from the filesystem
// under root ("/" in production), for hello.container_engine and
// hello.container_rootless. Only the container image
// (platform docker, which the image sets with CMT_PLATFORM) reports anything:
// any other platform gets "" and nil without looking at a file, in a container
// or not, so that the node software collects no container facts from a node
// that did not install the container image. In the image, Podman puts
// /run/.containerenv into every container and Docker /.dockerenv; one with
// neither is reported as Docker's (the platform says it is a container).
//
// rootless says whether a Podman container runs without root: the rootless=
// line of /run/.containerenv when the file has one (Podman writes it for
// privileged containers only), else whether the agent runs in a user namespace
// (/proc/self/uid_map other than the identity map of the initial namespace: a
// rootless container always runs in one). nil when neither can be read. A
// Docker container is reported with rootless false: rootless Docker is not
// told apart, and what it cannot do shows in the capabilities anyway.
//
// It only reads small files, and nothing it fails to read keeps the agent from
// starting.
func Container(root string, p proto.Platform) (engine string, rootless *bool) {
	if p != proto.PlatformDocker {
		return "", nil
	}
	if _, err := os.Stat(filepath.Join(root, "run/.containerenv")); err == nil {
		if v, ok := containerenvRootless(filepath.Join(root, "run/.containerenv")); ok {
			return proto.ContainerPodman, &v
		}
		if v, ok := userNamespaced(filepath.Join(root, "proc/self/uid_map")); ok {
			return proto.ContainerPodman, &v
		}
		return proto.ContainerPodman, nil
	}
	no := false
	return proto.ContainerDocker, &no
}

// readSmall returns at most maxContainerFile bytes of path.
func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxContainerFile))
}

// containerenvRootless reads the rootless=0 or rootless=1 line of a
// /run/.containerenv; ok is false when the file has neither or cannot be read.
func containerenvRootless(path string) (rootless, ok bool) {
	b, err := readSmall(path)
	if err != nil {
		return false, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		switch strings.TrimSpace(line) {
		case "rootless=1":
			return true, true
		case "rootless=0":
			return false, true
		}
	}
	return false, false
}

// userNamespaced reports whether a uid_map is other than the identity map of
// the initial user namespace (one line "0 0 4294967295"); ok is false when it
// cannot be read or maps nothing.
func userNamespaced(path string) (namespaced, ok bool) {
	b, err := readSmall(path)
	if err != nil {
		return false, false
	}
	var lines [][]string
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			lines = append(lines, f)
		}
	}
	if len(lines) == 0 {
		return false, false
	}
	identity := len(lines) == 1 && len(lines[0]) == 3 && lines[0][0] == "0" && lines[0][1] == "0" && lines[0][2] == "4294967295"
	return !identity, true
}
