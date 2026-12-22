//go:build cmt_android

package androidnet

import "testing"

// `getprop` prints "[key]: [value]" lines; a value may be empty or hold "]".
func TestParseProps(t *testing.T) {
	in := "[ro.build.version.release]: [14]\n[ro.hardware]: [qcom]\n[empty]: []\n[odd]: [a]b]\nnot a prop\n[ro.product.model]: [Pixel 8]\n"
	p := ParseProps([]byte(in))
	want := map[string]string{"ro.build.version.release": "14", "ro.hardware": "qcom", "empty": "", "odd": "a]b",
		"ro.product.model": "Pixel 8"}
	if len(p) != len(want) {
		t.Fatalf("got %v", p)
	}
	for k, v := range want {
		if p[k] != v {
			t.Errorf("%s = %q, want %q", k, p[k], v)
		}
	}
}

// The emulator signal (v1.5, hello's emulator): what the emulators and the
// common Android-in-a-container builds set about themselves. A phone sets
// none of it. It is a signal, not a proof: a rooted owner can change any of it.
func TestEmulator(t *testing.T) {
	phone := map[string]string{"ro.hardware": "qcom", "ro.product.model": "SM-S9180", "ro.build.characteristics": "phone",
		"ro.product.manufacturer": "samsung", "ro.kernel.qemu": "", "ro.boot.qemu": "0"}
	if Emulator(phone) {
		t.Fatal("a phone is an emulator")
	}
	for k, v := range map[string]string{
		"ro.kernel.qemu":           "1",
		"ro.boot.qemu":             "1",
		"ro.hardware":              "ranchu",
		"ro.boot.hardware":         "goldfish",
		"ro.build.characteristics": "emulator",
		"ro.product.model":         "sdk_gphone64_x86_64",
		"ro.product.manufacturer":  "Genymotion",
		"ro.boot.redroid_net_ndns": "1",
	} {
		p := map[string]string{}
		for a, b := range phone {
			p[a] = b
		}
		p[k] = v
		if !Emulator(p) {
			t.Errorf("%s=%s is not an emulator", k, v)
		}
	}
	for _, hw := range []string{"cutf_cvm", "vbox86", "redroid"} {
		if !Emulator(map[string]string{"ro.hardware": hw}) {
			t.Errorf("ro.hardware=%s is not an emulator", hw)
		}
	}
	if !Emulator(map[string]string{"ro.product.model": "Android SDK built for x86"}) {
		t.Error("the old SDK model is not an emulator")
	}
	if !Emulator(map[string]string{"ro.build.characteristics": "tablet,emulator"}) {
		t.Error("a characteristics list with emulator")
	}
}
