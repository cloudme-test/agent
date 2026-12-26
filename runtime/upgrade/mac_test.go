//go:build darwin

package upgrade

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// On macOS /var is a symlink to /private/var, and the temporary directory lies
// below it. The tests name their files as the upgrader does, by the resolved
// path; TestSafeDirOnAMac and TestSymlinkedBinDir have the symlink itself.
func TestMain(m *testing.M) {
	if tmp, err := filepath.EvalSymlinks(os.TempDir()); err == nil {
		os.Setenv("TMPDIR", tmp)
	}
	os.Exit(m.Run())
}

// The system's own directories above the agent's pass the rule as macOS ships
// them, by either name; what every user can write to does not.
func TestSafeDirOnAMac(t *testing.T) {
	for dir, want := range map[string]string{
		"/private/var/db": "/private/var/db",
		"/var/db":         "/private/var/db",
		"/Library":        "/Library",
	} {
		if got, err := safeDir(dir, ""); err != nil || got != want {
			t.Errorf("safeDir(%s) = %q, %v; want %q", dir, got, err, want)
		}
	}
	for _, dir := range []string{"/tmp", "/Users/Shared"} {
		if got, err := safeDir(dir, ""); err == nil || !strings.Contains(err.Error(), "writable by group or others") {
			t.Errorf("safeDir(%s) = %q, %v; want a refusal", dir, got, err)
		}
	}
}

// A state that names the program through /var is the one that runs from
// /private/var: the launcher starts it, and the running program knows itself.
func TestTheProgramIsKnownThroughVar(t *testing.T) {
	real := t.TempDir()
	short, ok := strings.CutPrefix(real, "/private")
	if !ok || !strings.HasPrefix(short, "/var/") {
		t.Skipf("the temporary directory %s is not below /private/var", real)
	}
	name := BinaryPrefix + "v2.0.0"
	if err := os.WriteFile(filepath.Join(real, name), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := safeDir(short, "")
	if err != nil || dir != real {
		t.Fatalf("safeDir(%s) = %q, %v", short, dir, err)
	}
	if p, err := safeExec(dir, filepath.Join(short, name)); err != nil || p != filepath.Join(real, name) {
		t.Errorf("safeExec = %q, %v", p, err)
	}
	u := New(Options{BinDir: short, Self: Binary{Version: "v2.0.0", Path: filepath.Join(real, name)}})
	if err := SaveState(real, State{Format: 1, Current: &Binary{Version: "v2.0.0", Path: filepath.Join(short, name)},
		Pending: &Pending{Version: "v2.0.0"}}); err != nil {
		t.Fatal(err)
	}
	if !u.PendingForSelf() {
		t.Error("the running upgrade does not know itself")
	}
}
