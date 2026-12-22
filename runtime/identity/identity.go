// Package identity stores the node's Ed25519 key and node ID.
package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"go.cloud.me/test-agent/runtime/fsutil"
)

// FileName is the identity file inside the config directory.
const FileName = "identity.json"

// Identity is the node's key pair and, once registered, its node ID.
type Identity struct {
	NodeID string
	Key    ed25519.PrivateKey
}

type file struct {
	Format     int    `json:"format"`
	PrivateKey string `json:"private_key"` // base64 of the 32-byte seed
	NodeID     string `json:"node_id,omitempty"`
}

// PublicKeyBase64 returns the public key as sent in RegisterRequest.
func (id Identity) PublicKeyBase64() string {
	return base64.StdEncoding.EncodeToString(id.Key.Public().(ed25519.PublicKey))
}

// ValidNodeID reports whether s looks like a node ID issued by the center.
func ValidNodeID(s string) bool {
	if len(s) < 2 || len(s) > 40 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z') {
			return false
		}
	}
	return true
}

// LoadOrCreate loads dir/identity.json or creates it with a new key. A corrupt
// file is an error: silently making a new key would orphan the node.
func LoadOrCreate(dir string) (Identity, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Identity{}, err
	}
	p := filepath.Join(dir, FileName)
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return Identity{}, err
		}
		id := Identity{Key: priv}
		return id, save(dir, id)
	}
	if err != nil {
		return Identity{}, err
	}
	corrupt := fmt.Errorf("identity: %s is corrupt; restore it from a backup or reinstall with a new token", p)
	var f file
	if err := json.Unmarshal(b, &f); err != nil || f.Format != 1 {
		return Identity{}, corrupt
	}
	seed, err := base64.StdEncoding.DecodeString(f.PrivateKey)
	if err != nil || len(seed) != ed25519.SeedSize || f.NodeID != "" && !ValidNodeID(f.NodeID) {
		return Identity{}, corrupt
	}
	if st, err := os.Stat(p); err == nil && st.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(p, 0o600)
	}
	return Identity{NodeID: f.NodeID, Key: ed25519.NewKeyFromSeed(seed)}, nil
}

// WithNodeID stores the node ID assigned by the center.
func (id Identity) WithNodeID(dir, nodeID string) (Identity, error) {
	if !ValidNodeID(nodeID) {
		return id, fmt.Errorf("identity: invalid node ID %q", nodeID)
	}
	id.NodeID = nodeID
	return id, save(dir, id)
}

func save(dir string, id Identity) error {
	b, err := json.MarshalIndent(file{Format: 1, PrivateKey: base64.StdEncoding.EncodeToString(id.Key.Seed()),
		NodeID: id.NodeID}, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(dir, FileName), append(b, '\n'), 0o600)
}
