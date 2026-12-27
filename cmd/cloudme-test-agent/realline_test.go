package main

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/runtime/settings"
	"go.cloud.me/test-agent/runtime/upgrade"
)

// The program itself has the setting's name in it, which is how a newer one and the
// installer tell that it knows the option. A program without it is older, whatever
// it is, and one that cannot be read is no yes.
func TestKnowsLine(t *testing.T) {
	needBuild(t)
	if err := knowsLine(binV1); err != nil {
		t.Errorf("this program: %v", err)
	}
	old := filepath.Join(t.TempDir(), "old")
	if err := os.WriteFile(old, bytes.Repeat([]byte("CMT_REAL_LIN"), 300_000), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := knowsLine(old); err != egress.ErrOldProgram {
		t.Errorf("an old one: %v", err)
	}
	if err := knowsLine(old + "er"); err == nil || err == egress.ErrOldProgram {
		t.Errorf("none: %v", err)
	}
}

// The name is found wherever it is, also over the border of two pieces.
func TestContains(t *testing.T) {
	text := []byte("CMT_REAL_LINE")
	const piece = 1 << 20
	for _, at := range []int{0, 1, piece - 13, piece - 12, piece - 1, piece, piece + 1, 2*piece - 12, 2*piece - 25, 3*piece + 5} {
		b := bytes.Repeat([]byte{'x'}, 3*piece+100)
		copy(b[at:], text)
		if ok, err := contains(bytes.NewReader(b), text); !ok || err != nil {
			t.Errorf("at %d: %v, %v", at, ok, err)
		}
		if ok, err := contains(iotest.OneByteReader(bytes.NewReader(b[:at+12])), text); ok || err != nil {
			t.Errorf("cut short at %d: %v, %v", at, ok, err)
		}
	}
	if ok, err := contains(strings.NewReader(""), text); ok || err != nil {
		t.Errorf("nothing: %v, %v", ok, err)
	}
	broken := errors.New("broken")
	if _, err := contains(io.MultiReader(strings.NewReader("x"), iotest.ErrReader(broken)), text); err != broken {
		t.Errorf("a disk that fails: %v", err)
	}
}

var discard = slog.New(slog.DiscardHandler)

// useLine: off without the setting; with an older installed program no line is ever
// used; on another system than macOS the setting is an error.
func TestUseLine(t *testing.T) {
	needBuild(t)
	t.Cleanup(func() { _ = egress.Use("", nil) })
	installed := installedOnMac
	t.Cleanup(func() { installedOnMac = installed })
	self := upgrade.Binary{Version: "v9.0.0", Path: "/somewhere/else"}
	if may, err := useLine("", self, discard); may != nil || err != nil || egress.On() {
		t.Fatalf("without the setting: %v, on %v", err, egress.On())
	}
	old := filepath.Join(t.TempDir(), "old")
	if err := os.WriteFile(old, []byte("an older program"), 0o755); err != nil {
		t.Fatal(err)
	}
	installedOnMac = old
	may, err := useLine("1", self, discard)
	if !onMac {
		if err == nil {
			t.Error("the setting is accepted on a system without the option")
		}
		return
	}
	if err != nil || may == nil || !egress.On() {
		t.Fatalf("%v, on %v", err, egress.On())
	}
	if err := egress.Ready(); !errors.Is(err, egress.ErrOldProgram) {
		t.Errorf("with an older installed program: %v", err)
	}
	if err := may(old); err != egress.ErrOldProgram {
		t.Errorf("going back to it: %v", err)
	}
	for what, path := range map[string]string{"a program that knows it": binV1, "none installed": old + "er", "the running one": old} {
		installedOnMac = path
		s := self
		if what == "the running one" {
			s.Path = path
		}
		if _, err := useLine("1", s, discard); err != nil {
			t.Fatal(err)
		}
		if err := egress.Ready(); errors.Is(err, egress.ErrOldProgram) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if settings.RealLineKey != "CMT_REAL_LINE" {
		t.Error("the installer looks for CMT_REAL_LINE in the program")
	}
}
