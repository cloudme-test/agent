package keys

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// Unit tests of the release key chain beyond the shared vectors
// (chain_vectors_test.go): the signed texts, precedence between a stored and
// a fetched chain, and the document bounds.

func chainKey(t *testing.T, name string) ed25519.PrivateKey {
	t.Helper()
	seed := sha256.Sum256([]byte("keys chain_test " + name))
	return ed25519.NewKeyFromSeed(seed[:])
}

func pubOf(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }

func mustLink(t *testing.T, seq int64, from, to ed25519.PrivateKey, next string, until int64) Link {
	t.Helper()
	l, err := NewLink(seq, from, to, next, until)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func keyTexts(ks []ed25519.PublicKey) []string {
	out := []string{}
	for _, k := range ks {
		out = append(out, EncodeKey(k))
	}
	return out
}

// The signed texts are fixed byte for byte: fetch.sh builds them with printf.
func TestChainMessages(t *testing.T) {
	l := Link{Seq: 2, From: "AAAA", To: "BBBB", Next: "", OldUntil: 1801526400}
	if got := string(LinkMessage(l)); got != "cmt-key-link-v1\n2\nAAAA\nBBBB\n\n1801526400" {
		t.Fatalf("LinkMessage = %q", got)
	}
	l.Next = strings.Repeat("ab", 32)
	if got := string(LinkMessage(l)); got != "cmt-key-link-v1\n2\nAAAA\nBBBB\n"+l.Next+"\n1801526400" {
		t.Fatalf("LinkMessage = %q", got)
	}
	if got := string(RevokeMessage("CCCC")); got != "cmt-key-revoke-v1\nCCCC" {
		t.Fatalf("RevokeMessage = %q", got)
	}
	// Neither starts like an upgrade signature's text or the release tooling's
	// possession proof (server/internal/release proofContext), so no signature
	// of one kind verifies as another.
	for _, other := range []string{"cmt-upgrade-v1\n", "cloudme-test release key possession proof v1\x00"} {
		if bytes.HasPrefix(LinkMessage(l), []byte(other)) || bytes.HasPrefix(RevokeMessage("x"), []byte(other)) ||
			strings.HasPrefix(other, LinkDomain+"\n") || strings.HasPrefix(other, RevokeDomain+"\n") {
			t.Fatalf("domain clash with %q", other)
		}
	}
}

func TestNewLinkChecksItsInput(t *testing.T) {
	a, b := chainKey(t, "a"), chainKey(t, "b")
	l := mustLink(t, 2, a, b, Fingerprint(pubOf(chainKey(t, "c"))), 1801526400)
	if l.From != EncodeKey(pubOf(a)) || l.To != EncodeKey(pubOf(b)) {
		t.Fatalf("link = %+v", l)
	}
	sig, _ := base64.StdEncoding.DecodeString(l.SigOld)
	if !ed25519.Verify(pubOf(a), LinkMessage(l), sig) {
		t.Fatal("sig_old does not verify with the old key")
	}
	sig, _ = base64.StdEncoding.DecodeString(l.SigNew)
	if !ed25519.Verify(pubOf(b), LinkMessage(l), sig) {
		t.Fatal("sig_new does not verify with the new key")
	}
	bad := map[string]func() error{
		"seq 1":          func() error { _, err := NewLink(1, a, b, "", 0); return err },
		"seq too big":    func() error { _, err := NewLink(MaxSeq+1, a, b, "", 0); return err },
		"negative until": func() error { _, err := NewLink(2, a, b, "", -1); return err },
		"until too big":  func() error { _, err := NewLink(2, a, b, "", MaxOldUntil+1); return err },
		"next not hex":   func() error { _, err := NewLink(2, a, b, strings.Repeat("A", 64), 0); return err },
		"same key":       func() error { _, err := NewLink(2, a, a, "", 0); return err },
		"no old key":     func() error { _, err := NewLink(2, nil, b, "", 0); return err },
	}
	for name, f := range bad {
		if f() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := NewRevocation(nil, a); err == nil {
		t.Error("NewRevocation without a key accepted")
	}
}

// Without a root key nothing is trusted; a root commitment that is not a
// fingerprint commits to no key (fail closed).
func TestWalkRoots(t *testing.T) {
	a, b := chainKey(t, "a"), chainKey(t, "b")
	c := Chain{Links: []Link{mustLink(t, 2, a, b, "", 1801526400)}}
	if tr := Walk(Root{}, c); len(tr.Path()) != 0 || tr.Head() != nil || tr.Accepted(time.Now(), true) != nil {
		t.Fatalf("zero root trusts %q", keyTexts(tr.Path()))
	}
	if tr := Walk(Root{Key: pubOf(a), Next: "invalid"}, c); len(tr.Path()) != 1 {
		t.Fatalf("an invalid root commitment followed a link: %q", keyTexts(tr.Path()))
	}
	if tr := Walk(Root{Key: pubOf(a), Next: strings.ToUpper(Fingerprint(pubOf(b)))}, c); len(tr.Path()) != 1 {
		t.Fatal("an upper-case root commitment matched")
	}
	if tr := Walk(Root{Key: pubOf(a), Next: Fingerprint(pubOf(b))}, c); !tr.Head().Equal(pubOf(b)) {
		t.Fatal("the committed link was not followed")
	}
}

// A node keeps the chain it stored and turns down a fork that a fetched
// document brings (Conflict), while links that extend the stored chain are
// taken.
func TestWalkStoredChainWins(t *testing.T) {
	k1, k2, k3, x := chainKey(t, "k1"), chainKey(t, "k2"), chainKey(t, "k3"), chainKey(t, "x")
	root := Root{Key: pubOf(k1)} // no commitment: a fork with another key is possible
	stored := Walk(root, Chain{Links: []Link{mustLink(t, 2, k1, k2, "", 1801526400)}}).Proofs()
	fetched := Chain{Links: []Link{mustLink(t, 2, k1, x, "", 1801526400), mustLink(t, 3, k2, k3, "", 1801526400)}}

	tr := Walk(root, stored, fetched)
	if want := keyTexts([]ed25519.PublicKey{pubOf(k1), pubOf(k2), pubOf(k3)}); !slices.Equal(keyTexts(tr.Path()), want) || !tr.Conflict() {
		t.Fatalf("stored first: path %q conflict %v, want %q and a conflict", keyTexts(tr.Path()), tr.Conflict(), want)
	}
	if len(tr.Proofs().Links) != 2 || tr.Proofs().Links[0] != stored.Links[0] {
		t.Fatalf("proofs = %+v", tr.Proofs().Links)
	}
	// The other way round the fetched branch would win: precedence is by
	// position, not by content.
	if tr := Walk(root, fetched, stored); !tr.Head().Equal(pubOf(x)) || !tr.Conflict() {
		t.Fatalf("fetched first: head %s conflict %v", EncodeKey(tr.Head()), tr.Conflict())
	}
	// A fresh node that sees both branches in one document follows neither.
	both := Chain{Links: append(append([]Link{}, stored.Links...), fetched.Links...)}
	if tr := Walk(root, both); len(tr.Path()) != 1 || !tr.Conflict() {
		t.Fatalf("one document with a fork: path %q conflict %v", keyTexts(tr.Path()), tr.Conflict())
	}
}

// What is stored only grows: an older (shorter) document fetched later takes
// nothing away, revocations included; a revocation counts once per key.
func TestWalkProofsOnlyGrow(t *testing.T) {
	k1, k2, k3 := chainKey(t, "k1"), chainKey(t, "k2"), chainKey(t, "k3")
	root := Root{Key: pubOf(k1), Next: Fingerprint(pubOf(k2))}
	l2 := mustLink(t, 2, k1, k2, Fingerprint(pubOf(k3)), 1801526400)
	l3 := mustLink(t, 3, k2, k3, "", 1801526400)
	r1, _ := NewRevocation(pubOf(k1), k1)
	r1b, _ := NewRevocation(pubOf(k1), k3)
	stored := Walk(root, Chain{Links: []Link{l2, l3}, Revoked: []Revocation{r1}}).Proofs()
	tr := Walk(root, stored, Chain{Links: []Link{l2}, Revoked: []Revocation{r1b}})
	p := tr.Proofs()
	if len(p.Links) != 2 || len(p.Revoked) != 1 || p.Revoked[0] != r1 {
		t.Fatalf("proofs = %+v", p)
	}
	if !tr.Head().Equal(pubOf(k3)) || tr.Conflict() {
		t.Fatalf("head %s conflict %v", EncodeKey(tr.Head()), tr.Conflict())
	}
	if got := keyTexts(tr.Accepted(time.Unix(1801526399, 0), true)); !slices.Equal(got, keyTexts([]ed25519.PublicKey{pubOf(k3), pubOf(k2)})) {
		t.Fatalf("accepted = %q (k1 is revoked)", got)
	}
	b, err := MarshalChain(p)
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseChain(b)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(back.Links, p.Links) || !slices.Equal(back.Revoked, p.Revoked) {
		t.Fatalf("round trip changed the proofs:\n%s", b)
	}
}

// Walk follows at most MaxWalk links, also over several documents.
func TestWalkIsBounded(t *testing.T) {
	ks := make([]ed25519.PrivateKey, MaxWalk+3)
	for i := range ks {
		ks[i] = chainKey(t, "chain"+strings.Repeat("+", i))
	}
	var c1, c2 Chain
	for i := 0; i+1 < len(ks); i++ {
		l := mustLink(t, int64(i+2), ks[i], ks[i+1], "", 1801526400)
		if i%2 == 0 {
			c1.Links = append(c1.Links, l)
		} else {
			c2.Links = append(c2.Links, l)
		}
	}
	tr := Walk(Root{Key: pubOf(ks[0])}, c1, c2)
	if len(tr.Path()) != MaxWalk+1 || !tr.Head().Equal(pubOf(ks[MaxWalk])) {
		t.Fatalf("path of %d keys, want %d", len(tr.Path()), MaxWalk+1)
	}
}

func TestParseChainBounds(t *testing.T) {
	ok := `{"schema":1,"links":[],"revoked":[]}`
	if c, err := ParseChain([]byte(ok)); err != nil || c.Schema != 1 || c.Links == nil || c.Revoked == nil {
		t.Fatalf("%v %+v", err, c)
	}
	if c, err := ParseChain([]byte(`{"schema":1}`)); err != nil || len(c.Links) != 0 {
		t.Fatalf("absent arrays: %v", err)
	}
	pad := `{"schema":1,"links":[],"revoked":[],"pad":"` + strings.Repeat("x", MaxChainBytes) + `"}`
	if _, err := ParseChain([]byte(pad)); err == nil {
		t.Fatal("a document over MaxChainBytes was read")
	}
	for _, bad := range []string{``, `null`, `[]`, `{"schema":1.0}`, `{"schema":1,"revoked":{}}`, `{"schema":1} {}`} {
		if _, err := ParseChain([]byte(bad)); err == nil {
			t.Errorf("%q read", bad)
		}
	}
	revs := strings.Repeat(`{"key":"","by":"","sig":""},`, MaxChainRevoked)
	if _, err := ParseChain([]byte(`{"schema":1,"revoked":[` + strings.TrimSuffix(revs, ",") + `]}`)); err != nil {
		t.Fatalf("%d revocations refused: %v", MaxChainRevoked, err)
	}
	if _, err := ParseChain([]byte(`{"schema":1,"revoked":[` + revs + `{}]}`)); err == nil {
		t.Fatalf("%d revocations read", MaxChainRevoked+1)
	}
	// Entries of the wrong shape are dropped, the rest stays.
	c, err := ParseChain([]byte(`{"schema":1,"links":[1,"x",null,{"seq":"2"},{"seq":2,"from":3},{"seq":2,"old_until":0}],"revoked":[1,{"key":2}]}`))
	if err != nil || len(c.Links) != 1 || c.Links[0].Seq != 2 || len(c.Revoked) != 0 {
		t.Fatalf("%v %+v", err, c)
	}
}

// The chain document committed next to the release key (published at
// /dl/keys/release-chain.json) is readable, and every entry in it is signed as
// it claims: a broken committed chain must fail CI, not a rotation.
func TestCommittedChain(t *testing.T) {
	b, err := os.ReadFile("release-chain.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseChain(b)
	if err != nil {
		t.Fatalf("release-chain.json: %v", err)
	}
	raw := strings.Count(string(b), `"seq"`)
	if raw != len(c.Links) {
		t.Fatalf("release-chain.json: %d of %d links are malformed", raw-len(c.Links), raw)
	}
	for i, l := range c.Links {
		from, ok1 := decodeKey(l.From)
		to, ok2 := decodeKey(l.To)
		sigOld, ok3 := decodeSig(l.SigOld)
		sigNew, ok4 := decodeSig(l.SigNew)
		if !ok1 || !ok2 || !ok3 || !ok4 || !validNext(l.Next) || l.Seq < 2 ||
			!ed25519.Verify(from, LinkMessage(l), sigOld) || !ed25519.Verify(to, LinkMessage(l), sigNew) {
			t.Errorf("release-chain.json: link %d (seq %d) is not validly signed", i, l.Seq)
		}
	}
	for i, r := range c.Revoked {
		by, ok1 := decodeKey(r.By)
		_, ok2 := decodeKey(r.Key)
		sig, ok3 := decodeSig(r.Sig)
		if !ok1 || !ok2 || !ok3 || !ed25519.Verify(by, RevokeMessage(r.Key), sig) {
			t.Errorf("release-chain.json: revocation %d is not validly signed", i)
		}
	}
}

// A link to a point of small order is refused: a signature for such a key
// verifies without any private key (R the identity, S zero), so whoever holds
// the old key (without a commitment) could hand the trust on to a key that
// lets everybody sign upgrades.
func TestWalkRefusesSmallOrderKeys(t *testing.T) {
	k1 := chainKey(t, "k1")
	identity := make(ed25519.PublicKey, ed25519.PublicKeySize)
	identity[0] = 1
	l := Link{Seq: 2, From: EncodeKey(pubOf(k1)), To: EncodeKey(identity), OldUntil: 1801526400}
	l.SigOld = base64.StdEncoding.EncodeToString(ed25519.Sign(k1, LinkMessage(l)))
	forged := append(append([]byte{}, identity...), make([]byte, 32)...)
	if !ed25519.Verify(identity, LinkMessage(l), forged) {
		t.Fatal("the forged signature does not verify: the threat this test is about is gone")
	}
	l.SigNew = base64.StdEncoding.EncodeToString(forged)
	if tr := Walk(Root{Key: pubOf(k1)}, Chain{Links: []Link{l}}); len(tr.Path()) != 1 {
		t.Fatalf("followed a link to the identity point: %q", keyTexts(tr.Path()))
	}
	for i, w := range smallOrder {
		for _, sign := range []byte{0, 0x80} {
			k := ed25519.PublicKey(append([]byte{}, w[:]...))
			k[31] |= sign
			if !SmallOrderKey(k) {
				t.Errorf("entry %d (sign %#x) not recognised", i, sign)
			}
		}
	}
	if SmallOrderKey(pubOf(k1)) || SmallOrderKey(nil) {
		t.Error("an ordinary key or none counted as small order")
	}
}

// Review S2: encoding/json matches member names whatever their case and lets
// a repeated member win silently; jsonfilter (fetch.sh) does neither. A
// document with a member twice in any object, or with a member of the
// document, of a link or of a revocation in another case than its own, is
// refused as a whole, so that the agent and fetch.sh never read one document
// differently.
func TestParseChainRefusesAmbiguousMembers(t *testing.T) {
	l := mustLink(t, 2, chainKey(t, "a"), chainKey(t, "b"), "", 1801526400)
	lj, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	link := string(lj)
	withMember := func(extra string) string { return strings.TrimSuffix(link, "}") + extra + "}" }
	if c, err := ParseChain([]byte(`{"schema":1,"links":[` + link + `],"revoked":[]}`)); err != nil || len(c.Links) != 1 {
		t.Fatalf("the plain document: %v %+v", err, c)
	}
	for name, doc := range map[string]string{
		"links twice":                            `{"schema":1,"links":[` + link + `],"links":[],"revoked":[]}`,
		"schema twice":                           `{"schema":1,"schema":1,"links":[]}`,
		"member of a link twice":                 `{"schema":1,"links":[` + withMember(`,"seq":3`) + `]}`,
		"member of a revocation twice":           `{"schema":1,"revoked":[{"key":"a","by":"b","sig":"c","key":"d"}]}`,
		"member twice in an unknown object":      `{"schema":1,"links":[],"x":{"a":1,"a":2}}`,
		"links in another case":                  `{"schema":1,"Links":[` + link + `]}`,
		"schema in another case":                 `{"SCHEMA":1,"links":[]}`,
		"member of a link in another case":       `{"schema":1,"links":[` + withMember(`,"Next":""`) + `]}`,
		"member of a revocation in another case": `{"schema":1,"revoked":[{"key":"a","By":"b","sig":"c"}]}`,
		"escaped name twice":                     `{"schema":1,"links":[],"\u006cinks":[]}`,
	} {
		if _, err := ParseChain([]byte(doc)); err == nil {
			t.Errorf("%s: read, want the document refused", name)
		}
	}
	// A member that matches no known member is merely unknown, whatever its case
	// (here also inside an unknown object).
	if _, err := ParseChain([]byte(`{"schema":1,"links":[],"Comment":"x","note":{"Seq":1,"seq":2}}`)); err != nil {
		t.Fatalf("unknown members: %v", err)
	}
}

// Review S1: KeepChain keeps what the walk from this root cannot reach, as
// long as it is signed as it claims, drops what is not, and puts the walk's
// proofs after the kept entries; the cap drops the oldest kept entries, never
// a proof.
func TestKeepChain(t *testing.T) {
	k1, k2, k3, x := chainKey(t, "k1"), chainKey(t, "k2"), chainKey(t, "k3"), chainKey(t, "x")
	l12 := mustLink(t, 2, k1, k2, Fingerprint(pubOf(k3)), 1801526400)
	l23 := mustLink(t, 3, k2, k3, "", 1801526400)
	r1, err := NewRevocation(pubOf(k1), k1)
	if err != nil {
		t.Fatal(err)
	}
	root2 := Root{Key: pubOf(k2), Next: Fingerprint(pubOf(k3))}
	t2 := Walk(root2, Chain{Links: []Link{l12, l23}, Revoked: []Revocation{r1}})
	if len(t2.Proofs().Links) != 1 || len(t2.Proofs().Revoked) != 0 {
		t.Fatalf("the k2 walk's proofs: %+v", t2.Proofs())
	}
	got := KeepChain(Chain{Links: []Link{l12}, Revoked: []Revocation{r1}}, t2)
	if !slices.Equal(got.Links, []Link{l12, l23}) || !slices.Equal(got.Revoked, []Revocation{r1}) {
		t.Fatalf("kept %+v", got)
	}
	t1 := Walk(Root{Key: pubOf(k1), Next: Fingerprint(pubOf(k2))}, got)
	if want := keyTexts([]ed25519.PublicKey{pubOf(k1), pubOf(k2), pubOf(k3)}); !slices.Equal(keyTexts(t1.Path()), want) ||
		!slices.Equal(keyTexts(t1.Revoked()), keyTexts([]ed25519.PublicKey{pubOf(k1)})) {
		t.Fatalf("the k1 walk over the kept document: path %q revoked %q", keyTexts(t1.Path()), keyTexts(t1.Revoked()))
	}

	bad := l12
	bad.SigNew = l12.SigOld
	badRev := r1
	badRev.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(x, RevokeMessage(r1.Key)))
	broken := l23 // the proof's signed text with a broken signature
	broken.SigOld = l23.SigNew
	got = KeepChain(Chain{Links: []Link{bad, broken, l23}, Revoked: []Revocation{badRev}}, t2)
	if !slices.Equal(got.Links, []Link{l23}) || len(got.Revoked) != 0 {
		t.Fatalf("kept %+v: entries not signed as they claim must go, the proof must stand in", got)
	}

	var many []Link
	for i := 0; i < MaxChainLinks; i++ {
		a, b := chainKey(t, "many-a"+strings.Repeat("+", i)), chainKey(t, "many-b"+strings.Repeat("+", i))
		many = append(many, mustLink(t, 2, a, b, "", 1801526400))
	}
	got = KeepChain(Chain{Links: many}, t2)
	if len(got.Links) != MaxChainLinks || got.Links[0] != many[1] || got.Links[MaxChainLinks-1] != l23 {
		t.Fatalf("%d links kept, first %v, last %v: the oldest kept entry goes, the proof stays", len(got.Links), got.Links[0].Seq, got.Links[len(got.Links)-1].To)
	}
	if b, err := MarshalChain(got); err != nil {
		t.Fatal(err)
	} else if _, err := ParseChain(b); err != nil {
		t.Fatalf("a kept document must read back: %v", err)
	}
}
