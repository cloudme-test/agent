package keys_test

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"go.cloud.me/test-agent/keys"
	"go.cloud.me/test-agent/keys/internal/chainvec"
	"go.cloud.me/test-agent/runtime/sysinfo"
)

// The shared vectors of the release key chain: the Go walk and the OpenWrt
// in-memory package's fetch.sh must give the same answers.
const vectorsFile = "testdata/chain-vectors.json"

func loadVectors(t *testing.T) chainvec.File {
	t.Helper()
	b, err := os.ReadFile(vectorsFile)
	if err != nil {
		t.Fatal(err)
	}
	var f chainvec.File
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		t.Fatalf("%s: %v", vectorsFile, err)
	}
	return f
}

// The committed vectors are what the generator builds: nobody edits them by
// hand, and the generator's keys and signatures are reproducible.
func TestChainVectorsUpToDate(t *testing.T) {
	want, err := chainvec.Build()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(vectorsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is not what chainvec builds; regenerate it from agent/: go run ./keys/internal/chainvec/genchainvec > keys/%s",
			vectorsFile, vectorsFile)
	}
}

func TestChainVectors(t *testing.T) {
	f := loadVectors(t)
	if len(f.Vectors) < 40 {
		t.Fatalf("only %d vectors", len(f.Vectors))
	}
	if f.MinPlausible != sysinfo.MinPlausible.Unix() {
		t.Fatalf("min_plausible %d, sysinfo.MinPlausible is %d", f.MinPlausible, sysinfo.MinPlausible.Unix())
	}
	// The small-order keys the vectors list (written out on their own in
	// chainvec) are the ones Walk refuses.
	if len(f.SmallOrderKeys) != 14 {
		t.Fatalf("%d small-order keys", len(f.SmallOrderKeys))
	}
	for _, s := range f.SmallOrderKeys {
		k, err := keys.ParseReleaseKey(s)
		if err != nil || !keys.SmallOrderKey(k) {
			t.Errorf("small_order_keys %s: %v, not refused", s, err)
		}
	}
	pubs := map[string]ed25519.PublicKey{}
	byText := map[string]string{}
	for n, k := range f.Keys {
		p, err := keys.ParseReleaseKey(k.Pub)
		if err != nil {
			t.Fatalf("key %s: %v", n, err)
		}
		seed, err := hex.DecodeString(k.Seed)
		if err != nil || len(seed) != ed25519.SeedSize || !ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey).Equal(p) {
			t.Fatalf("key %s: the seed does not give the public key", n)
		}
		if keys.Fingerprint(p) != k.Fingerprint || keys.EncodeKey(p) != k.Pub {
			t.Fatalf("key %s: fingerprint or text form differs", n)
		}
		pubs[n], byText[k.Pub] = p, n
	}
	names := func(ks []ed25519.PublicKey) []string {
		out := []string{}
		for _, k := range ks {
			n, ok := byText[keys.EncodeKey(k)]
			if !ok {
				n = "?" + keys.EncodeKey(k)
			}
			out = append(out, n)
		}
		return out
	}
	untrustedAt := time.Unix(f.MinPlausible-1, 0)
	for _, v := range f.Vectors {
		t.Run(v.Name, func(t *testing.T) {
			root := keys.Root{Key: pubs[v.Root], Next: v.RootNext}
			if root.Key == nil {
				t.Fatalf("unknown root %q", v.Root)
			}
			if (v.RootNextKey == "") != (v.RootNext == "") || v.RootNextKey != "" && keys.Fingerprint(pubs[v.RootNextKey]) != v.RootNext {
				t.Fatalf("root_next %q does not name %q", v.RootNext, v.RootNextKey)
			}
			raw := []byte(v.Document)
			if v.DocumentText != nil {
				raw = []byte(*v.DocumentText)
			}
			c, err := keys.ParseChain(raw)
			var tr keys.Trust
			switch {
			case v.Expect.ValidDocument && err != nil:
				t.Fatalf("document refused: %v", err)
			case !v.Expect.ValidDocument && err == nil:
				t.Fatal("document accepted, want it refused")
			case v.Expect.ValidDocument:
				tr = keys.Walk(root, c)
			default:
				tr = keys.Walk(root)
			}
			e := v.Expect
			eq := func(what string, got, want []string) {
				t.Helper()
				if !slices.Equal(got, want) {
					t.Errorf("%s = %q, want %q", what, got, want)
				}
			}
			eq("path", names(tr.Path()), e.Path)
			eq("head", names([]ed25519.PublicKey{tr.Head()}), []string{e.Head})
			eq("revoked", names(tr.Revoked()), e.Revoked)
			if tr.HeadRevoked() != e.HeadRevoked || tr.Conflict() != e.Conflict {
				t.Errorf("head_revoked %v conflict %v, want %v %v", tr.HeadRevoked(), tr.Conflict(), e.HeadRevoked, e.Conflict)
			}
			eq("accepted with an untrusted clock", names(tr.Accepted(untrustedAt, false)), e.AcceptedUntrustedClock)
			for _, a := range e.AcceptedAt {
				eq("accepted at "+time.Unix(a.Now, 0).UTC().Format(time.RFC3339), names(tr.Accepted(time.Unix(a.Now, 0), true)), a.Keys)
			}

			// What a node stores of the walk gives the same keys on its own (the
			// conflict is not stored: the losing branch is not kept) ...
			again := keys.Walk(root, tr.Proofs())
			eq("path from the proofs", names(again.Path()), e.Path)
			eq("revoked from the proofs", names(again.Revoked()), e.Revoked)
			if again.HeadRevoked() != e.HeadRevoked || again.Conflict() {
				t.Errorf("from the proofs: head_revoked %v conflict %v", again.HeadRevoked(), again.Conflict())
			}
			// ... and with the document behind it, the same as the document alone.
			both := keys.Walk(root, tr.Proofs(), c)
			eq("path from the proofs and the document", names(both.Path()), e.Path)
			if both.Conflict() != e.Conflict {
				t.Errorf("proofs and document: conflict %v, want %v", both.Conflict(), e.Conflict)
			}
		})
	}
}

// The texts the vectors spell out are LinkMessage and RevokeMessage of their
// entries, and match the printf forms.
func TestChainVectorMessages(t *testing.T) {
	f := loadVectors(t)
	if len(f.Messages) != 2 {
		t.Fatalf("%d messages", len(f.Messages))
	}
	for _, m := range f.Messages {
		b, err := hex.DecodeString(m.Hex)
		if err != nil || string(b) != m.Text {
			t.Fatalf("%s: hex and text differ", m.Of)
		}
	}
	var one, rev chainvec.Vector
	for _, v := range f.Vectors {
		switch v.Name {
		case "one_link":
			one = v
		case "revoke_head_self":
			rev = v
		}
	}
	c1, err := keys.ParseChain(one.Document)
	if err != nil || len(c1.Links) != 1 {
		t.Fatalf("one_link: %v", err)
	}
	if got := string(keys.LinkMessage(c1.Links[0])); got != f.Messages[0].Text {
		t.Fatalf("link message %q, the vectors say %q", got, f.Messages[0].Text)
	}
	c2, err := keys.ParseChain(rev.Document)
	if err != nil || len(c2.Revoked) != 1 {
		t.Fatalf("revoke_head_self: %v", err)
	}
	if got := string(keys.RevokeMessage(c2.Revoked[0].Key)); got != f.Messages[1].Text {
		t.Fatalf("revoke message %q, the vectors say %q", got, f.Messages[1].Text)
	}
	if f.LinkPrintf != `printf 'cmt-key-link-v1\n%s\n%s\n%s\n%s\n%s' "$seq" "$from" "$to" "$next" "$old_until"` ||
		f.RevokePrintf != `printf 'cmt-key-revoke-v1\n%s' "$key"` {
		t.Fatalf("printf forms changed: %q %q", f.LinkPrintf, f.RevokePrintf)
	}
}
