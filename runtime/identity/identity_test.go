package identity

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadOrCreatePersists(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cfg")
	a, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if a.NodeID != "" || len(a.Key) != ed25519.PrivateKeySize {
		t.Fatalf("new identity = %+v", a)
	}
	st, _ := os.Stat(filepath.Join(dir, FileName))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 0600", st.Mode().Perm())
	}
	b, err := LoadOrCreate(dir)
	if err != nil || !b.Key.Equal(a.Key) {
		t.Fatal("second load returned a different key")
	}
	c, err := b.WithNodeID(dir, "nAbc123")
	if err != nil || c.NodeID != "nAbc123" {
		t.Fatalf("WithNodeID: %+v %v", c, err)
	}
	d, _ := LoadOrCreate(dir)
	if d.NodeID != "nAbc123" || !d.Key.Equal(a.Key) {
		t.Fatalf("reloaded = %+v", d)
	}
	if _, err := d.WithNodeID(dir, "bad id!"); err == nil {
		t.Fatal("invalid node ID accepted")
	}
	if a.PublicKeyBase64() == "" {
		t.Fatal("empty public key")
	}
}

func TestCorruptFileIsAnError(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, FileName), []byte(`{"format":1,"private_key":"bm90LWEta2V5"}`), 0o600)
	if _, err := LoadOrCreate(dir); err == nil {
		t.Fatal("corrupt identity silently accepted")
	}
}

func TestLooseModeIsTightened(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadOrCreate(dir); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, FileName)
	_ = os.Chmod(p, 0o644)
	if _, err := LoadOrCreate(dir); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v not tightened", st.Mode().Perm())
	}
}

func TestValidNodeID(t *testing.T) {
	for _, s := range []string{"ab", "nAbc123", "0Z", "a1B2c3D4e5F6g7H8i9J0k1L2m3N4o5P6q7R8s9T0"} {
		if !ValidNodeID(s) {
			t.Errorf("%q rejected", s)
		}
	}
	for _, s := range []string{"", "a", "../etc", "bad id!", "n_1", "n-1", "a.b", "ünï",
		"a1B2c3D4e5F6g7H8i9J0k1L2m3N4o5P6q7R8s9T0x"} {
		if ValidNodeID(s) {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestInvalidStoredNodeIDIsCorrupt(t *testing.T) {
	dir := t.TempDir()
	a, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	// A valid seed with a node ID that could be a path: treated as corruption.
	bad, _ := json.Marshal(map[string]any{
		"format": 1, "private_key": base64.StdEncoding.EncodeToString(a.Key.Seed()), "node_id": "../etc",
	})
	if err := os.WriteFile(filepath.Join(dir, FileName), bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(dir); err == nil {
		t.Fatal("stored node ID ../etc accepted")
	}
}
