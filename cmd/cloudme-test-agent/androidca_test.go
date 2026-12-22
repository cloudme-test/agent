//go:build cmt_android

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// v1.5: the agent is a GOOS=linux build, and Go reads Android's CA store only
// in GOOS=android builds, so on a phone the system pool would be empty and TLS
// to the center would fail. On the android platform the agent points
// SSL_CERT_DIR at the store: the Conscrypt APEX one (Android 14+, updated by
// Mainline) when it holds certificates, else /system/etc/security/cacerts;
// never both (a root the APEX store dropped must not come back from the old
// one). An owner's SSL_CERT_FILE or SSL_CERT_DIR is left alone.
func TestAndroidCADir(t *testing.T) {
	root := t.TempDir()
	apex := filepath.Join(root, "apex", "cacerts")
	system := filepath.Join(root, "system", "cacerts")
	dirs := []string{apex, system}
	fill := func(d string) {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "5ad8a5d6.0"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	env := func(kv ...string) func(string) string {
		return func(k string) string {
			for i := 0; i+1 < len(kv); i += 2 {
				if kv[i] == k {
					return kv[i+1]
				}
			}
			return ""
		}
	}
	if got := androidCADir(env(), dirs); got != "" {
		t.Fatalf("no store: %q", got)
	}
	if err := os.MkdirAll(apex, 0o755); err != nil { // an empty APEX directory does not count
		t.Fatal(err)
	}
	fill(system)
	if got := androidCADir(env(), dirs); got != system {
		t.Fatalf("system store only: %q", got)
	}
	fill(apex)
	if got := androidCADir(env(), dirs); got != apex {
		t.Fatalf("both stores: %q, want the APEX one alone", got)
	}
	if got := androidCADir(env("SSL_CERT_FILE", "/x.pem"), dirs); got != "" {
		t.Fatalf("SSL_CERT_FILE set: %q", got)
	}
	if got := androidCADir(env("SSL_CERT_DIR", "/x"), dirs); got != "" {
		t.Fatalf("SSL_CERT_DIR set: %q", got)
	}
	if androidCADirs[0] != "/apex/com.android.conscrypt/cacerts" || androidCADirs[1] != "/system/etc/security/cacerts" {
		t.Fatalf("store paths: %q", androidCADirs)
	}
}
