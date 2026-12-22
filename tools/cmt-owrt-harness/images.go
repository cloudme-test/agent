package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"go.cloud.me/test-agent/proto"
)

var releasesURL = "https://downloads.openwrt.org/releases/"

// archiveURL serves the releases that are no longer on releasesURL (21.02 and later
// series as they age out); fetchImage falls back to it, and the feed recorder fetches
// the guest's feeds from it when the image came from there.
var archiveURL = "https://archive.openwrt.org/releases/"

// Target is one OpenWrt QEMU target.
type Target struct {
	Dir   string         // under the release directory
	Image *regexp.Regexp // file name in the directory listing
	Arch  proto.Arch
	QEMU  string
	Disk  bool // the image is a disk (copied per run), not a kernel
	// HealthSec is the upgrade health window the guest runs with; 0 means 30 s. A
	// slow emulated CPU needs more for the upgraded agent to say hello in time.
	HealthSec int
	Args      func(img string) []string
}

// qemuBase is what every guest gets: software emulation only (no KVM), 256 MiB,
// the serial console on stdin/stdout, and no automatic restart.
func qemuBase() []string {
	return []string{"-accel", "tcg", "-m", "256", "-nographic", "-no-reboot"}
}

func kernelArgs(machine ...string) func(string) []string {
	return func(img string) []string {
		return append(append(append([]string{}, machine...), qemuBase()...), "-kernel", img)
	}
}

var targets = map[string]Target{
	"malta-be": {Dir: "targets/malta/be", Image: regexp.MustCompile(`openwrt-[^"]*-malta-be-vmlinux-initramfs\.elf`),
		Arch: proto.ArchMIPS, QEMU: "qemu-system-mips",
		Args: func(img string) []string { return append(kernelArgs("-M", "malta")(img), "-nic", "user,model=pcnet") }},
	"malta-le": {Dir: "targets/malta/le", Image: regexp.MustCompile(`openwrt-[^"]*-malta-le-vmlinux-initramfs\.elf`),
		Arch: proto.ArchMIPSLE, QEMU: "qemu-system-mipsel",
		Args: func(img string) []string { return append(kernelArgs("-M", "malta")(img), "-nic", "user,model=pcnet") }},
	"armsr-armv7": {Dir: "targets/armsr/armv7", Image: regexp.MustCompile(`openwrt-[^"]*-armsr-armv7-generic-initramfs-kernel\.bin`),
		Arch: proto.ArchARMv7, QEMU: "qemu-system-arm",
		Args: func(img string) []string {
			return append(kernelArgs("-M", "virt", "-cpu", "cortex-a15")(img), "-nic", "user,model=virtio-net-pci")
		}},
	"armsr-armv8": {Dir: "targets/armsr/armv8", Image: regexp.MustCompile(`openwrt-[^"]*-armsr-armv8-generic-initramfs-kernel\.bin`),
		Arch: proto.ArchARM64, QEMU: "qemu-system-aarch64",
		Args: func(img string) []string {
			return append(kernelArgs("-M", "virt", "-cpu", "cortex-a53")(img), "-nic", "user,model=virtio-net-pci")
		}},
	// The 32-bit ARM target of 21.02 and 22.03 (armsr-armv7 from 23.05 on).
	"armvirt-32": {Dir: "targets/armvirt/32", Image: regexp.MustCompile(`openwrt-[^"]*-armvirt-32-zImage-initramfs`),
		Arch: proto.ArchARMv7, QEMU: "qemu-system-arm",
		Args: func(img string) []string {
			return append(kernelArgs("-M", "virt", "-cpu", "cortex-a15")(img), "-nic", "user,model=virtio-net-pci")
		}},
	// The 64-bit ARM target of 21.02 and 22.03 (armsr-armv8 from 23.05 on).
	"armvirt-64": {Dir: "targets/armvirt/64", Image: regexp.MustCompile(`openwrt-[^"]*-armvirt-64-Image-initramfs`),
		Arch: proto.ArchARM64, QEMU: "qemu-system-aarch64",
		Args: func(img string) []string {
			return append(kernelArgs("-M", "virt", "-cpu", "cortex-a53")(img), "-nic", "user,model=virtio-net-pci")
		}},
	"x86-64": {Dir: "targets/x86/64", Image: regexp.MustCompile(`openwrt-[^"]*-x86-64-generic-ext4-combined\.img\.gz`),
		Arch: proto.ArchAMD64, QEMU: "qemu-system-x86_64", Disk: true,
		Args: func(img string) []string {
			return append(qemuBase(), "-drive", "file="+img+",format=raw,if=virtio", "-nic", "user,model=virtio-net-pci")
		}},
}

// feedFormat returns "ipk" for 24.10 and older, "apk" for 25.12 and newer.
func feedFormat(series string) string {
	major, _ := strconv.Atoi(strings.Split(series, ".")[0])
	if major >= 25 {
		return "apk"
	}
	return "ipk"
}

// httpGet starts a GET that ends with ctx (a SIGINT or SIGTERM of the harness).
func httpGet(ctx context.Context, hc *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return hc.Do(req)
}

func get(ctx context.Context, hc *http.Client, url string) (string, error) {
	resp, err := httpGet(ctx, hc, url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return string(b), err
}

// latestRelease returns the newest final patch release of series (no -rc).
func latestRelease(ctx context.Context, hc *http.Client, series string) (string, error) {
	page, err := get(ctx, hc, releasesURL)
	if err != nil {
		return "", err
	}
	if !strings.Contains(page, `href="`+series+`.`) {
		if p, aerr := get(ctx, hc, archiveURL); aerr == nil {
			page = p
		}
	}
	re := regexp.MustCompile(`href="(` + regexp.QuoteMeta(series) + `\.(\d+))/"`)
	best, bestN := "", -1
	for _, m := range re.FindAllStringSubmatch(page, -1) {
		if n, _ := strconv.Atoi(m[2]); n > bestN {
			best, bestN = m[1], n
		}
	}
	if best == "" {
		return "", fmt.Errorf("no %s release at %s", series, releasesURL)
	}
	return best, nil
}

func imageName(ctx context.Context, hc *http.Client, base, release string, tg Target) (string, error) {
	page, err := get(ctx, hc, base+release+"/"+tg.Dir+"/")
	if err != nil {
		return "", err
	}
	re := regexp.MustCompile(`href="(` + tg.Image.String() + `)"`)
	m := re.FindStringSubmatch(page)
	if m == nil {
		return "", fmt.Errorf("no image matching %s in %s/%s", tg.Image, release, tg.Dir)
	}
	return m[1], nil
}

func fileSHA(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	_, _ = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil))
}

// download fetches url into a new file next to path (a name of its own, so that two
// runs sharing the cache never write the same file) and returns its name. The caller
// renames it into place or removes it.
func download(ctx context.Context, hc *http.Client, url, path string) (string, error) {
	resp, err := httpGet(ctx, hc, url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".dl-*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, resp.Body)
	if err == nil {
		err = f.Chmod(0o644) // CreateTemp makes 0600; the cache is shared by the runs of one user
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// fetchImage is the live lookup of resolveImage (a release and target that images.lock does
// not list): it downloads (or reuses) the image, verified against the release's sha256sums,
// and returns the cached file as downloaded (startVM unpacks a disk image into the run's own
// work directory) and the release directory it came from: releasesURL, or archiveURL when
// releasesURL does not serve the release's sha256sums. A cached file that no longer matches is
// damage: the run fails, it is not downloaded again.
func fetchImage(ctx context.Context, hc *http.Client, cache, release string, tg Target) (string, string, error) {
	im, err := fetchImageInfo(ctx, hc, cache, release, tg)
	return im.Path, im.Base, err
}

// fetchImageInfo is fetchImage with where the image came from (imageInfo; Target is the caller's).
func fetchImageInfo(ctx context.Context, hc *http.Client, cache, release string, tg Target) (imageInfo, error) {
	base, name, want, err := liveImage(ctx, hc, release, tg)
	if err != nil {
		return imageInfo{}, err
	}
	local := filepath.Join(cache, release, name)
	im := imageInfo{Path: local, Release: release, Base: base, SHA: want, Against: "OpenWrt's sha256sums", Cached: true}
	switch got := fileSHA(local); {
	case got == want:
		return im, nil
	case got != "":
		return imageInfo{}, fmt.Errorf("the cached image %s does not match OpenWrt's sha256sums (sha256 %s, want %s): it is damaged; "+
			"delete it to have it downloaded again", local, got, want)
	}
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		return imageInfo{}, err
	}
	tmp, err := download(ctx, hc, base+release+"/"+tg.Dir+"/"+name, local)
	if err != nil {
		return imageInfo{}, err
	}
	if fileSHA(tmp) != want {
		_ = os.Remove(tmp)
		return imageInfo{}, fmt.Errorf("%s: checksum mismatch", name)
	}
	if err := os.Rename(tmp, local); err != nil {
		_ = os.Remove(tmp)
		return imageInfo{}, err
	}
	im.Cached = false
	return im, nil
}
