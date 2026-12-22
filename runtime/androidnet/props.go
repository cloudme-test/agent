//go:build cmt_android

package androidnet

import (
	"bufio"
	"bytes"
	"context"
	"os/exec"
	"strings"
	"time"
)

// Getprop is the program ReadProps runs, by absolute path.
const Getprop = "/system/bin/getprop"

// ReadProps returns Android's system properties (`getprop`, 5 second limit).
func ReadProps(ctx context.Context) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, Getprop)
	cmd.Env = []string{"PATH=/system/bin"}
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return ParseProps(out), nil
}

// ParseProps reads getprop's "[key]: [value]" lines; others are skipped.
func ParseProps(b []byte) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		k, v, ok := strings.Cut(l, "]: [")
		if !ok || !strings.HasPrefix(k, "[") || !strings.HasSuffix(v, "]") {
			continue
		}
		out[k[1:]] = v[:len(v)-1]
	}
	return out
}

// emulatorHardware are ro.hardware / ro.boot.hardware values of emulators and
// Android-in-a-container builds: the SDK emulator (ranchu, goldfish),
// Cuttlefish, Genymotion (vbox86) and Redroid.
var emulatorHardware = map[string]bool{"ranchu": true, "goldfish": true, "cutf_cvm": true, "vbox86": true, "redroid": true}

// Emulator reports whether the properties describe an emulator (hello's
// emulator, v1.5): QEMU's flags, an emulator's hardware name, the
// "emulator" build characteristic, the SDK images' model names, Genymotion,
// or Redroid's boot properties. A signal, not a proof.
func Emulator(p map[string]string) bool {
	switch {
	case p["ro.kernel.qemu"] == "1", p["ro.boot.qemu"] == "1",
		emulatorHardware[p["ro.hardware"]], emulatorHardware[p["ro.boot.hardware"]],
		strings.HasPrefix(p["ro.product.model"], "sdk_gphone"), strings.HasPrefix(p["ro.product.model"], "Android SDK built for"),
		strings.EqualFold(p["ro.product.manufacturer"], "Genymotion"):
		return true
	}
	for _, c := range strings.Split(p["ro.build.characteristics"], ",") {
		if strings.TrimSpace(c) == "emulator" {
			return true
		}
	}
	for k := range p {
		if strings.HasPrefix(k, "ro.boot.redroid") {
			return true
		}
	}
	return false
}
