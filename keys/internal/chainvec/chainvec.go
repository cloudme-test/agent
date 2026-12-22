// Package chainvec builds the shared test vectors of the release key chain,
// agent/keys/testdata/chain-vectors.json. The Go agent (keys.Walk, keys_test)
// and the OpenWrt in-memory package's fetch.sh (usign) must both give the
// expected answers.
//
// The keys are one-time test keys derived from fixed seeds, so the output is
// the same on every run (Ed25519 signatures are deterministic); no release
// build trusts them. The expected answers are written down here case by case,
// not computed by keys.Walk, so that the vectors test the walk instead of
// repeating it.
//
// Regenerate (from agent/): go run ./keys/internal/chainvec/genchainvec > keys/testdata/chain-vectors.json
package chainvec

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"go.cloud.me/test-agent/keys"
)

// T is the base time of the vectors (Unix seconds, 2027-01-15 08:00 UTC),
// after sysinfo.MinPlausible.
const T = 1800000000

// MinPlausible is sysinfo.MinPlausible (2026-12-01 00:00 UTC) as a Unix time:
// before it the agent does not trust its clock.
const MinPlausible = 1796083200

// File is the layout of chain-vectors.json.
type File struct {
	Comment []string `json:"comment"`
	// LinkPrintf and RevokePrintf give the signed texts as sh printf calls.
	LinkPrintf   string `json:"link_message_printf"`
	RevokePrintf string `json:"revoke_message_printf"`
	// Messages are signed texts spelled out byte for byte.
	Messages     []Message `json:"messages"`
	MinPlausible int64     `json:"min_plausible"`
	// SmallOrderKeys are the keys a link must never lead to (points of small
	// order: signatures for them verify without a private key), with and
	// without the sign bit.
	SmallOrderKeys []string       `json:"small_order_keys"`
	Keys           map[string]Key `json:"keys"`
	Vectors        []Vector       `json:"vectors"`
}

// smallOrderHex are the encodings of the small-order points with the sign bit
// clear (libsodium's list), written out here independently of keys.
var smallOrderHex = []string{
	"0000000000000000000000000000000000000000000000000000000000000000",
	"0100000000000000000000000000000000000000000000000000000000000000",
	"26e8958fc2b227b045c3f489f2ef98f0d5dfac05d3c63339b13802886d53fc05",
	"c7176a703d4dd84fba3c0b760d10670f2a2053fa2c39ccc64ec7fd7792ac037a",
	"ecffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f",
	"edffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f",
	"eeffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f",
}

// Key is a one-time test key: Seed is the hex Ed25519 seed (32 bytes), Pub its
// public key in chain form, Fingerprint keys.Fingerprint of it.
type Key struct {
	Seed        string `json:"seed"`
	Pub         string `json:"pub"`
	Fingerprint string `json:"fingerprint"`
}

// Message is one signed text: Text exactly (JSON-escaped), Hex its bytes.
type Message struct {
	Kind string `json:"kind"`
	Of   string `json:"of"`
	Text string `json:"text"`
	Hex  string `json:"hex"`
}

// Vector is one case. The node's built-in key is Root (a name in File.Keys),
// committing to RootNext (a fingerprint, "" for none; RootNextKey names it).
// The chain document is Document (a JSON value, written to a file as is) or,
// when it is not valid JSON, DocumentText (the exact bytes).
type Vector struct {
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	Root         string          `json:"root"`
	RootNextKey  string          `json:"root_next_key"`
	RootNext     string          `json:"root_next"`
	Document     json.RawMessage `json:"document,omitempty"`
	DocumentText *string         `json:"document_text,omitempty"`
	Expect       Expect          `json:"expect"`
}

// Expect is what a walk from the root over the document must give. Keys are
// names of File.Keys.
//   - ValidDocument: false when the document as a whole is refused (then the
//     walk has no links: Path is the root alone).
//   - Path: root first, after a revoked key without a committed onward link
//     has cut it short (keys.Trust.Path); Head is its last key.
//   - HeadRevoked: the head is revoked, no key is accepted.
//   - Revoked: the revoked keys, root side first (keys.Trust.Revoked).
//   - Conflict: the document forks (keys.Trust.Conflict).
//   - AcceptedUntrustedClock: the keys accepted when old_until is not applied
//     (the agent's clock is before MinPlausible; fetch.sh never applies it),
//     head first, then older keys newest first.
//   - AcceptedAt: the keys the agent accepts at each Unix time Now (a trusted
//     clock), in the same order.
type Expect struct {
	ValidDocument          bool         `json:"valid_document"`
	Path                   []string     `json:"path"`
	Head                   string       `json:"head"`
	HeadRevoked            bool         `json:"head_revoked"`
	Revoked                []string     `json:"revoked"`
	Conflict               bool         `json:"conflict"`
	AcceptedUntrustedClock []string     `json:"accepted_untrusted_clock"`
	AcceptedAt             []AcceptedAt `json:"accepted_at"`
}

// AcceptedAt lists the keys accepted at Now.
type AcceptedAt struct {
	Now  int64    `json:"now"`
	Keys []string `json:"keys"`
}

type tk struct {
	name string
	seed []byte
	priv ed25519.PrivateKey
	pub  ed25519.PublicKey
}

func (k *tk) text() string { return keys.EncodeKey(k.pub) }
func (k *tk) fp() string   { return keys.Fingerprint(k.pub) }

type builder struct {
	keys map[string]*tk
	f    File
}

func (b *builder) key(name string) *tk {
	if k, ok := b.keys[name]; ok {
		return k
	}
	seed := sha256.Sum256([]byte("cmt-key-chain test vector key " + name))
	priv := ed25519.NewKeyFromSeed(seed[:])
	k := &tk{name: name, seed: seed[:], priv: priv, pub: priv.Public().(ed25519.PublicKey)}
	b.keys[name] = k
	b.f.Keys[name] = Key{Seed: hex.EncodeToString(k.seed), Pub: k.text(), Fingerprint: k.fp()}
	return k
}

// link is keys.NewLink; the generator stops on any error.
func link(seq int64, from, to *tk, next string, oldUntil int64) keys.Link {
	l, err := keys.NewLink(seq, from.priv, to.priv, next, oldUntil)
	if err != nil {
		panic(err)
	}
	return l
}

// signed signs l (with any field values, also ones keys.NewLink refuses) by
// from and to; From and To are set from the keys unless already set.
func signed(l keys.Link, from, to *tk) keys.Link {
	if l.From == "" {
		l.From = from.text()
	}
	if l.To == "" {
		l.To = to.text()
	}
	msg := keys.LinkMessage(l)
	l.SigOld = base64.StdEncoding.EncodeToString(ed25519.Sign(from.priv, msg))
	l.SigNew = base64.StdEncoding.EncodeToString(ed25519.Sign(to.priv, msg))
	return l
}

func revoke(key, by *tk) keys.Revocation {
	r, err := keys.NewRevocation(key.pub, by.priv)
	if err != nil {
		panic(err)
	}
	return r
}

// doc is the compact chain document of links and revs.
func doc(links []keys.Link, revs ...keys.Revocation) json.RawMessage {
	if links == nil {
		links = []keys.Link{}
	}
	if revs == nil {
		revs = []keys.Revocation{}
	}
	b, err := json.Marshal(keys.Chain{Schema: 1, Links: links, Revoked: revs})
	if err != nil {
		panic(err)
	}
	return b
}

// linkJSON writes l as a JSON object with the given raw text for seq and
// old_until (to write numbers in forms json.Marshal never produces) and extra
// raw members appended.
func linkJSON(l keys.Link, seq, oldUntil string, extra string) string {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	return `{"seq":` + seq + `,"from":` + q(l.From) + `,"to":` + q(l.To) + `,"next":` + q(l.Next) +
		`,"old_until":` + oldUntil + `,"sig_old":` + q(l.SigOld) + `,"sig_new":` + q(l.SigNew) + extra + `}`
}

func names(ks ...*tk) []string {
	out := []string{}
	for _, k := range ks {
		out = append(out, k.name)
	}
	return out
}

func at(now int64, ks ...*tk) AcceptedAt { return AcceptedAt{Now: now, Keys: names(ks...)} }

// expect fills the common parts: a valid document, path, untrusted-clock and
// timed acceptance; revoked, conflict and head_revoked are set by the caller.
func expect(path []*tk, untrusted []*tk, timed ...AcceptedAt) Expect {
	if timed == nil {
		timed = []AcceptedAt{}
	}
	return Expect{ValidDocument: true, Path: names(path...), Head: path[len(path)-1].name, Revoked: []string{},
		AcceptedUntrustedClock: names(untrusted...), AcceptedAt: timed}
}

func (b *builder) vec(name, desc string, root, next *tk, d json.RawMessage, e Expect) {
	v := Vector{Name: name, Description: desc, Root: root.name, Document: d, Expect: e}
	if next != nil {
		v.RootNextKey, v.RootNext = next.name, next.fp()
	}
	b.f.Vectors = append(b.f.Vectors, v)
}

func (b *builder) vecText(name, desc string, root, next *tk, text string, e Expect) {
	v := Vector{Name: name, Description: desc, Root: root.name, DocumentText: &text, Expect: e}
	if next != nil {
		v.RootNextKey, v.RootNext = next.name, next.fp()
	}
	b.f.Vectors = append(b.f.Vectors, v)
}

// Build returns the content of chain-vectors.json.
func Build() ([]byte, error) {
	b := &builder{keys: map[string]*tk{}, f: File{
		Comment: []string{
			"Shared test vectors of the release key chain. Generated by agent/keys/internal/chainvec; do not edit.",
			"Every key here is a one-time test key (its seed is listed); no release build trusts any of them.",
			"A vector: the node's built-in key is root, committing to root_next (a fingerprint, empty for none); walk the chain document (document, or document_text when it is not JSON) from it.",
			"expect.path is the walk from the root; expect.accepted_untrusted_clock is what fetch.sh (which never applies old_until) and an agent with an untrusted clock accept; expect.accepted_at is what an agent with a trusted clock accepts at each time.",
			"Keys and signatures are standard base64 (keys 32 bytes, signatures 64, canonical form only); fingerprints are lowercase hex SHA-256 of the 32 raw key bytes.",
			"seq and old_until must be JSON integers without sign, fraction, exponent or leading zero (fetch.sh: check the type with jsonfilter -t and the text with a pattern).",
			"A document in which any object has a member twice, or in which the document, a link or a revocation has a member spelt in another case than its own (Links, Seq, By ...), is refused as a whole.",
			"A link whose to is in small_order_keys is never followed.",
		},
		LinkPrintf:   `printf 'cmt-key-link-v1\n%s\n%s\n%s\n%s\n%s' "$seq" "$from" "$to" "$next" "$old_until"`,
		RevokePrintf: `printf 'cmt-key-revoke-v1\n%s' "$key"`,
		MinPlausible: MinPlausible,
		Keys:         map[string]Key{},
	}}
	for _, h := range smallOrderHex {
		w, err := hex.DecodeString(h)
		if err != nil || len(w) != 32 {
			return nil, fmt.Errorf("chainvec: small-order key %s: %v", h, err)
		}
		signed := append([]byte{}, w...)
		signed[31] |= 0x80
		b.f.SmallOrderKeys = append(b.f.SmallOrderKeys, base64.StdEncoding.EncodeToString(w), base64.StdEncoding.EncodeToString(signed))
	}
	k := make([]*tk, 19)
	for i := 1; i <= 18; i++ {
		k[i] = b.key(fmt.Sprintf("k%d", i))
	}
	k1, k2, k3, k4 := k[1], k[2], k[3], k[4]
	x1 := b.key("x1")

	l2 := link(2, k1, k2, k3.fp(), T+1000)
	r2 := revoke(k2, k2)
	b.f.Messages = []Message{
		{Kind: "link", Of: "vector one_link, links[0]", Text: string(keys.LinkMessage(l2)), Hex: hex.EncodeToString(keys.LinkMessage(l2))},
		{Kind: "revoke", Of: "vector revoke_head_self, revoked[0]", Text: string(keys.RevokeMessage(r2.Key)), Hex: hex.EncodeToString(keys.RevokeMessage(r2.Key))},
	}

	// Plain walks.
	b.vec("no_links", "A document without links: only the built-in key.", k1, k2, doc(nil),
		expect([]*tk{k1}, []*tk{k1}, at(T, k1)))
	b.vec("one_link", "k1 hands on to k2 (the committed key); k1 stays accepted until old_until.", k1, k2, doc([]keys.Link{l2}),
		expect([]*tk{k1, k2}, []*tk{k2, k1}, at(T+999, k2, k1), at(T+1000, k2)))
	l3 := link(3, k2, k3, k4.fp(), T+2000)
	l4 := link(4, k3, k4, "", T+3000)
	three := expect([]*tk{k1, k2, k3, k4}, []*tk{k4, k3, k2, k1},
		at(T+999, k4, k3, k2, k1), at(T+1000, k4, k3, k2), at(T+2000, k4, k3), at(T+3000, k4))
	b.vec("three_links", "k1 to k2 to k3 to k4, each link committed to by the one before.", k1, k2, doc([]keys.Link{l2, l3, l4}), three)
	b.vec("links_in_reverse_order", "The order of the entries does not matter.", k1, k2, doc([]keys.Link{l4, l3, l2}), three)
	b.vec("root_is_a_later_key", "A build whose built-in key is k2 passes over the link before it.", k2, k3, doc([]keys.Link{l2, l3, l4}),
		expect([]*tk{k2, k3, k4}, []*tk{k4, k3, k2}, at(T+1999, k4, k3, k2), at(T+2000, k4, k3)))

	// Commitments: a committed next key is the only one a link may lead to.
	forged := link(2, k1, x1, "", T+1000)
	b.vec("forged_link_without_commitment", "A link from k1 to a key the built-in commitment does not name (what the holder of a lost k1 could make) is refused.",
		k1, k2, doc([]keys.Link{forged}), expect([]*tk{k1}, []*tk{k1}, at(T, k1)))
	b.vec("forged_link_listed_first", "The refused forged link is no fork: the real link is followed.", k1, k2, doc([]keys.Link{forged, l2}),
		expect([]*tk{k1, k2}, []*tk{k2, k1}, at(T, k2, k1)))
	b.vec("forged_second_link", "k2's link must go to the key k1's link committed to (k3).", k1, k2,
		doc([]keys.Link{l2, link(3, k2, x1, "", T+2000)}), expect([]*tk{k1, k2}, []*tk{k2, k1}, at(T, k2, k1)))
	b.vec("no_root_commitment", "Without a built-in commitment any key linked by both signatures is followed.", k1, nil,
		doc([]keys.Link{forged}), expect([]*tk{k1, x1}, []*tk{x1, k1}, at(T+999, x1, k1), at(T+1000, x1)))
	b.vec("empty_next_lifts_commitment", "A link with an empty next commits to nothing: the following link may go to any key.", k1, k2,
		doc([]keys.Link{link(2, k1, k2, "", T+1000), link(3, k2, x1, "", T+2000)}),
		expect([]*tk{k1, k2, x1}, []*tk{x1, k2, k1}, at(T, x1, k2, k1)))
	b.vec("next_not_lowercase", "next in upper case is not a fingerprint: the link is refused.", k1, k2,
		doc([]keys.Link{signed(keys.Link{Seq: 2, Next: strings.ToUpper(k3.fp()), OldUntil: T + 1000}, k1, k2)}),
		expect([]*tk{k1}, []*tk{k1}, at(T, k1)))

	identity := make([]byte, 32)
	identity[0] = 1
	weak := keys.Link{Seq: 2, From: k1.text(), To: base64.StdEncoding.EncodeToString(identity), OldUntil: T + 1000}
	weak.SigOld = base64.StdEncoding.EncodeToString(ed25519.Sign(k1.priv, keys.LinkMessage(weak)))
	// R the identity point, S zero: valid for any message under that key.
	weak.SigNew = base64.StdEncoding.EncodeToString(append(append([]byte{}, identity...), make([]byte, 32)...))
	b.vec("to_small_order_key", "A link to a point of small order (here the identity, whose sig_new needs no private key) is refused, also without a commitment.",
		k1, nil, doc([]keys.Link{weak}), expect([]*tk{k1}, []*tk{k1}, at(T, k1)))

	// Signatures.
	msg := keys.LinkMessage(l2)
	bad := l2
	bad.SigOld = base64.StdEncoding.EncodeToString(ed25519.Sign(x1.priv, msg))
	b.vec("bad_sig_old", "sig_old not made by from.", k1, k2, doc([]keys.Link{bad}), expect([]*tk{k1}, []*tk{k1}, at(T, k1)))
	bad = l2
	bad.SigNew = base64.StdEncoding.EncodeToString(ed25519.Sign(x1.priv, msg))
	b.vec("bad_sig_new", "sig_new not made by to (the new key's possession is not proven).", k1, k2, doc([]keys.Link{bad}),
		expect([]*tk{k1}, []*tk{k1}, at(T, k1)))
	bad = l2
	bad.SigOld, bad.SigNew = l2.SigNew, l2.SigOld
	b.vec("signatures_swapped", "sig_old and sig_new swapped.", k1, k2, doc([]keys.Link{bad}), expect([]*tk{k1}, []*tk{k1}, at(T, k1)))
	bad = l2
	bad.OldUntil = T + 999999
	b.vec("old_until_altered", "old_until changed after signing.", k1, k2, doc([]keys.Link{bad}), expect([]*tk{k1}, []*tk{k1}, at(T, k1)))
	bad = l2
	bad.Next = x1.fp()
	b.vec("next_altered", "next changed after signing.", k1, k2, doc([]keys.Link{bad}), expect([]*tk{k1}, []*tk{k1}, at(T, k1)))

	// seq.
	b.vec("seq_must_exceed_root", "seq 1 is the built-in key's own: a link needs 2 or more.", k1, k2,
		doc([]keys.Link{signed(keys.Link{Seq: 1, Next: k3.fp(), OldUntil: T + 1000}, k1, k2)}), expect([]*tk{k1}, []*tk{k1}, at(T, k1)))
	b.vec("seq_not_increasing", "The second link repeats seq 3: the walk stops before it.", k1, k2,
		doc([]keys.Link{link(3, k1, k2, k3.fp(), T+1000), link(3, k2, k3, "", T+2000)}),
		expect([]*tk{k1, k2}, []*tk{k2, k1}, at(T, k2, k1)))
	b.vec("seq_gaps_allowed", "seq must grow, not by one.", k1, k2,
		doc([]keys.Link{link(2, k1, k2, k3.fp(), T+1000), link(7, k2, k3, "", T+2000)}),
		expect([]*tk{k1, k2, k3}, []*tk{k3, k2, k1}, at(T, k3, k2, k1)))
	b.vec("loop_back_to_root", "A link back to a key already on the path is refused.", k1, nil,
		doc([]keys.Link{link(2, k1, k2, "", T+1000), link(3, k2, k1, "", T+2000)}),
		expect([]*tk{k1, k2}, []*tk{k2, k1}, at(T, k2, k1)))
	b.vec("link_to_itself", "A link from a key to itself is refused.", k1, nil,
		doc([]keys.Link{signed(keys.Link{Seq: 2, OldUntil: T + 1000}, k1, k1)}), expect([]*tk{k1}, []*tk{k1}, at(T, k1)))

	// Forks.
	e := expect([]*tk{k1}, []*tk{k1}, at(T, k1))
	e.Conflict = true
	b.vec("fork_two_keys", "Without a commitment k1 is handed on to k2 and to x1: a conflict, the walk stays at k1.", k1, nil,
		doc([]keys.Link{link(2, k1, k2, "", T+1000), link(2, k1, x1, "", T+1000)}), e)
	b.vec("fork_same_key", "Two different links from k1 to the committed k2 (another old_until): also a conflict.", k1, k2,
		doc([]keys.Link{l2, link(2, k1, k2, k3.fp(), T+5000)}), e)
	b.vec("duplicate_link", "The same link twice is no conflict.", k1, k2, doc([]keys.Link{l2, l2}),
		expect([]*tk{k1, k2}, []*tk{k2, k1}, at(T, k2, k1)))
	e = expect([]*tk{k1, k2}, []*tk{k2, k1}, at(T, k2, k1))
	e.Conflict = true
	b.vec("fork_at_second_step", "k2 (its link committed to nothing next) is handed on twice: the walk stops at k2.", k1, k2,
		doc([]keys.Link{link(2, k1, k2, "", T+1000), link(3, k2, k3, "", T+2000), link(3, k2, x1, "", T+2000)}), e)

	// Revocations.
	e = expect([]*tk{k1, k2}, []*tk{}, at(T))
	e.HeadRevoked, e.Revoked = true, names(k2)
	b.vec("revoke_head_self", "The head revokes itself: no key is accepted any more.", k1, k2, doc([]keys.Link{l2}, r2), e)
	e = expect([]*tk{k1, k2}, []*tk{k2}, at(T, k2))
	e.Revoked = names(k1)
	b.vec("revoke_old_self", "k1 revokes itself (the pre-signed self-revocation): k1 is out at once, the committed link to k2 still counts.",
		k1, k2, doc([]keys.Link{l2}, revoke(k1, k1)), e)
	b.vec("revoke_old_by_newer", "k2 revokes k1.", k1, k2, doc([]keys.Link{l2}, revoke(k1, k2)), e)
	b.vec("revoke_by_older_ignored", "k1 cannot revoke k2, the key after it.", k1, k2, doc([]keys.Link{l2}, revoke(k2, k1)),
		expect([]*tk{k1, k2}, []*tk{k2, k1}, at(T, k2, k1)))
	badRev := r2
	badRev.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(x1.priv, keys.RevokeMessage(r2.Key)))
	b.vec("revoke_bad_signature_ignored", "A revocation of k2 by k2 whose signature is not k2's.", k1, k2, doc([]keys.Link{l2}, badRev),
		expect([]*tk{k1, k2}, []*tk{k2, k1}, at(T, k2, k1)))
	b.vec("revoke_off_path_ignored", "Revocations of a key off the path, or by one, count for nothing.", k1, k2,
		doc([]keys.Link{l2}, revoke(x1, x1), revoke(k1, x1)), expect([]*tk{k1, k2}, []*tk{k2, k1}, at(T, k2, k1)))
	e = expect([]*tk{k1}, []*tk{}, at(T))
	e.HeadRevoked, e.Revoked = true, names(k1)
	b.vec("revoke_root_uncommitted_link", "Without a commitment a revoked k1 hands nothing on (its link may be the thief's): the path ends at k1, nothing is accepted.",
		k1, nil, doc([]keys.Link{link(2, k1, k2, "", T+1000)}, revoke(k1, k1)), e)
	e = expect([]*tk{k1, k2, k3}, []*tk{k3, k1}, at(T, k3, k1), at(T+1000, k3))
	e.Revoked = names(k2)
	b.vec("revoke_middle_committed", "k2 is revoked; k1's link committed to k3, so k2's link to k3 still counts.", k1, k2,
		doc([]keys.Link{l2, link(3, k2, k3, "", T+2000)}, revoke(k2, k2)), e)
	e = expect([]*tk{k1, k2}, []*tk{}, at(T))
	e.HeadRevoked, e.Revoked = true, names(k2)
	b.vec("revoke_middle_uncommitted", "k3 revokes k2, whose link to k3 nothing committed to: the path ends at the revoked k2.", k1, k2,
		doc([]keys.Link{link(2, k1, k2, "", T+1000), link(3, k2, k3, "", T+2000)}, revoke(k2, k3)), e)

	// old_until.
	b.vec("old_until_earliest_wins", "An older key never outlives a newer one: k1's deadline is the earlier old_until of k2's link.", k1, k2,
		doc([]keys.Link{link(2, k1, k2, k3.fp(), T+5000), link(3, k2, k3, "", T+1000)}),
		expect([]*tk{k1, k2, k3}, []*tk{k3, k2, k1}, at(T+999, k3, k2, k1), at(T+1000, k3), at(T+5000, k3)))
	b.vec("old_until_zero", "old_until 0: the old key is out as soon as the clock is trusted.", k1, k2,
		doc([]keys.Link{link(2, k1, k2, k3.fp(), 0)}), expect([]*tk{k1, k2}, []*tk{k2, k1}, at(T, k2)))

	// Length.
	var long []keys.Link
	for i := 1; i <= 17; i++ {
		next := ""
		if i+2 <= 18 {
			next = k[i+2].fp()
		}
		long = append(long, link(int64(i+1), k[i], k[i+1], next, T+int64(1000*i)))
	}
	path := k[1:18]
	untrusted := make([]*tk, 0, 17)
	for i := 17; i >= 1; i-- {
		untrusted = append(untrusted, k[i])
	}
	b.vec("longest_walk", "17 links: the walk follows 16 (k1 to k17) and stops.", k1, k2, doc(long),
		expect(path, untrusted, at(T, untrusted...)))

	// Documents refused as a whole, and entries dropped.
	invalid := Expect{Path: names(k1), Head: k1.name, Revoked: []string{}, AcceptedUntrustedClock: names(k1),
		AcceptedAt: []AcceptedAt{at(T, k1)}}
	l2json := linkJSON(l2, "2", fmt.Sprint(l2.OldUntil), "")
	b.vec("schema_2", "An unknown schema: the document is refused.", k1, k2,
		json.RawMessage(`{"schema":2,"links":[`+l2json+`],"revoked":[]}`), invalid)
	b.vec("schema_as_string", `schema "1" (a string) is not schema 1.`, k1, k2,
		json.RawMessage(`{"schema":"1","links":[`+l2json+`],"revoked":[]}`), invalid)
	b.vec("links_not_an_array", "links must be an array.", k1, k2, json.RawMessage(`{"schema":1,"links":{},"revoked":[]}`), invalid)
	many := make([]keys.Link, keys.MaxChainLinks+1)
	for i := range many {
		many[i] = l2
	}
	b.vec("too_many_links", "65 links (more than 64): the document is refused.", k1, k2, doc(many), invalid)
	b.vecText("not_json", "Not JSON.", k1, k2, "release chain\n", invalid)
	b.vecText("trailing_data", "Anything after the JSON object.", k1, k2, `{"schema":1,"links":[`+l2json+`],"revoked":[]} x`, invalid)
	dropped := expect([]*tk{k1}, []*tk{k1}, at(T, k1))
	b.vec("seq_as_string", `seq "2" (a string): the link is dropped.`, k1, k2,
		json.RawMessage(`{"schema":1,"links":[`+linkJSON(l2, `"2"`, fmt.Sprint(l2.OldUntil), "")+`],"revoked":[]}`), dropped)
	b.vec("seq_with_fraction", "seq 2.0: the link is dropped.", k1, k2,
		json.RawMessage(`{"schema":1,"links":[`+linkJSON(l2, "2.0", fmt.Sprint(l2.OldUntil), "")+`],"revoked":[]}`), dropped)
	b.vec("old_until_with_exponent", "old_until 1.800001e9 (the signed value, written another way): the link is dropped.", k1, k2,
		json.RawMessage(`{"schema":1,"links":[`+linkJSON(l2, "2", "1.800001e9", "")+`],"revoked":[]}`), dropped)
	neg := signed(keys.Link{Seq: 2, Next: k3.fp(), OldUntil: -1}, k1, k2)
	b.vec("old_until_negative", "old_until -1 (signed so): the link is dropped.", k1, k2,
		json.RawMessage(`{"schema":1,"links":[`+linkJSON(neg, "2", "-1", "")+`],"revoked":[]}`), dropped)
	b.vec("key_not_canonical", "to is k2 written with non-zero padding bits (signed so): only the canonical form is a key.", k1, k2,
		doc([]keys.Link{signed(keys.Link{Seq: 2, To: nonCanonical(k2.text()), Next: k3.fp(), OldUntil: T + 1000}, k1, k2)}), dropped)
	b.vec("unknown_members_ignored", "Unknown members are ignored.", k1, k2,
		json.RawMessage(`{"schema":1,"comment":"x","links":[`+linkJSON(l2, "2", fmt.Sprint(l2.OldUntil), `,"note":{"a":[1]}`)+`],"revoked":[]}`),
		expect([]*tk{k1, k2}, []*tk{k2, k1}, at(T, k2, k1)))

	// encoding/json takes the last of two members of one name and matches names
	// whatever their case; jsonfilter matches exactly: both kinds of document are
	// refused as a whole, so the agent and fetch.sh never read them differently.
	b.vec("member_twice", "links twice in the document (the first with the link, the second empty): the document is refused.", k1, k2,
		json.RawMessage(`{"schema":1,"links":[`+l2json+`],"links":[],"revoked":[]}`), invalid)
	b.vec("member_twice_in_a_link", "seq twice in a link: the document is refused.", k1, k2,
		json.RawMessage(`{"schema":1,"links":[`+linkJSON(l2, "2", fmt.Sprint(l2.OldUntil), `,"seq":3`)+`],"revoked":[]}`), invalid)
	b.vec("member_in_another_case", `"Links" for "links": the document is refused (also "Seq" in a link, "By" in a revocation and so on).`, k1, k2,
		json.RawMessage(`{"schema":1,"Links":[`+l2json+`],"revoked":[]}`), invalid)

	out, err := json.MarshalIndent(b.f, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// nonCanonical returns s (canonical base64 of 32 bytes, one "=") with the
// unused low bits of its last character set: the same bytes to a lenient
// decoder, not a canonical key.
func nonCanonical(s string) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	i := len(s) - 2
	v := strings.IndexByte(alphabet, s[i])
	return s[:i] + string(alphabet[v|1]) + s[i+1:]
}
