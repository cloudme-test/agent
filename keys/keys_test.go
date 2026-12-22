package keys

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseReleaseKey(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ParseReleaseKey(base64.StdEncoding.EncodeToString(pub) + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if !k.Equal(pub) {
		t.Fatal("parsed key differs")
	}
	for _, bad := range []string{"", "!!!", base64.StdEncoding.EncodeToString(make([]byte, 31))} {
		if _, err := ParseReleaseKey(bad); err == nil {
			t.Errorf("ParseReleaseKey(%q) accepted", bad)
		}
	}
}

// The committed release-ed25519.pub is either empty (no release key yet: every
// upgrade is refused) or a valid key; a malformed file must fail CI.
func TestEmbeddedReleaseKey(t *testing.T) {
	if strings.TrimSpace(string(releaseKey)) == "" {
		if testKey == nil && ReleasePublicKey() != nil {
			t.Fatal("empty key file must give a nil key")
		}
		return
	}
	if _, err := ParseReleaseKey(string(releaseKey)); err != nil {
		t.Fatalf("agent/keys/release-ed25519.pub is invalid: %v", err)
	}
	if ReleasePublicKey() == nil {
		t.Fatal("ReleasePublicKey() is nil although the file holds a key")
	}
}

// A linker -X must not be able to replace the embedded release key, nor the
// committed next key the build commits to. The linker only refuses -X on
// variables that are not of type string, so neither may be a string; if one
// were, any build could be made to trust another key.
func TestReleaseKeyCannotBeSetWithLinkerX(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		// Under `go test` the go tool is always there (CI runs in the golang
		// image); a missing tool must not turn this safety check into a skip.
		t.Fatalf("go tool not on PATH, cannot check that the release key is immune to -X: %v", err)
	}
	dir, err := os.Getwd() // the package directory, so the module resolves
	if err != nil {
		t.Fatal(err)
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"releaseKey", "nextReleaseKey"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, goTool, "test", "-c",
				"-o", filepath.Join(t.TempDir(), "k.test"),
				"-ldflags", "-X go.cloud.me/test-agent/keys."+name+"="+base64.StdEncoding.EncodeToString(pub),
				"go.cloud.me/test-agent/keys")
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("linking with -X keys.%s=<key> succeeded: the embedded key can be replaced by a linker flag", name)
			}
			// cmd/link says "<pkg>.<name>: cannot set with -X: not a var of type string (...)".
			if !strings.Contains(string(out), "cannot set with -X") || !strings.Contains(string(out), "keys."+name+":") {
				t.Fatalf("build failed, but not because the linker refused -X on %s: %v\n%s", name, err, out)
			}
			t.Logf("linker refused as expected: %s", strings.TrimSpace(string(out)))
		})
	}
}
