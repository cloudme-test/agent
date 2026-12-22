package keys

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The release key transition chain: how trust in one release key is handed on to
// the next one, and how it is taken back.
//
// The agent trusts one built-in release key (ReleasePublicKey) and, from v1.5 on,
// the fingerprint of the key that comes after it (NextReleaseKeyFingerprint).
// A chain document (release-chain.json in this directory, published at
// /dl/keys/release-chain.json) carries links and revocations:
//
//	{"schema":1,
//	 "links":[{"seq":2,"from":"<key>","to":"<key>","next":"<fingerprint or empty>",
//	           "old_until":1801526400,"sig_old":"<sig>","sig_new":"<sig>"}],
//	 "revoked":[{"key":"<key>","by":"<key>","sig":"<sig>"}]}
//
// A key is the standard base64 of its 32 bytes in canonical form (44 characters,
// "=" at the end, the unused bits zero), a signature the standard base64 of its
// 64 bytes (88 characters), a fingerprint the lowercase hex SHA-256 of the 32 key
// bytes (Fingerprint), as hello.release_keys carries it. seq and old_until are
// JSON integers written without sign, fraction, exponent or leading zero (not
// strings); old_until is a Unix time in seconds.
//
// A link hands the trust of From on to To. Both keys sign the same text: sig_old
// by From (the old key allows it), sig_new by To (the new key exists and is held):
//
//	"cmt-key-link-v1\n" seq "\n" from "\n" to "\n" next "\n" old_until
//
// with no newline at the end (LinkMessage); in sh, byte for byte:
//
//	printf 'cmt-key-link-v1\n%s\n%s\n%s\n%s\n%s' "$seq" "$from" "$to" "$next" "$old_until"
//
// A revocation says that key must never be trusted again. It is signed by that
// key itself or by a key after it on the chain:
//
//	"cmt-key-revoke-v1\n" key                    (RevokeMessage)
//	printf 'cmt-key-revoke-v1\n%s' "$key"
//
// The domains differ from "cmt-upgrade-v1" (proto.UpgradeMessage) and from the
// release tooling's possession proof, so no signature of one kind can stand in
// for another. Walk says which keys a chain makes trusted.

// Chain format constants.
const (
	// LinkDomain and RevokeDomain start the signed texts of links and
	// revocations.
	LinkDomain   = "cmt-key-link-v1"
	RevokeDomain = "cmt-key-revoke-v1"
	// ChainSchema is the only schema ParseChain reads.
	ChainSchema = 1
	// MaxChainBytes bounds a chain document, fetched or stored.
	MaxChainBytes = 64 << 10
	// MaxChainLinks and MaxChainRevoked bound the entries of one document; a
	// document with more is refused as a whole.
	MaxChainLinks   = 64
	MaxChainRevoked = 64
	// MaxWalk is the most links Walk follows from the root.
	MaxWalk = 16
	// MaxSeq and MaxOldUntil bound the numbers of a link (six and ten decimal
	// digits: easy to check in sh).
	MaxSeq      = 999999
	MaxOldUntil = 9999999999
)

// Chain is a chain document (see the package comment for its JSON form).
type Chain struct {
	Schema  int          `json:"schema"`
	Links   []Link       `json:"links"`
	Revoked []Revocation `json:"revoked"`
}

// Link hands the trust of From on to To (see LinkMessage).
type Link struct {
	// Seq orders the links: the built-in key counts as 1, the first link is 2,
	// and along a walk every link has a greater Seq than the one before.
	Seq  int64  `json:"seq"`
	From string `json:"from"`
	To   string `json:"to"`
	// Next is the fingerprint of the only key To may hand on to, "" for any
	// key (no commitment).
	Next string `json:"next"`
	// OldUntil is the Unix time (seconds) until which From, and every key
	// before it, is still accepted next to To (see Trust.Accepted).
	OldUntil int64  `json:"old_until"`
	SigOld   string `json:"sig_old"`
	SigNew   string `json:"sig_new"`
}

// Revocation withdraws Key for good; By (Key itself or a key after it on the
// chain) signs RevokeMessage(Key).
type Revocation struct {
	Key string `json:"key"`
	By  string `json:"by"`
	Sig string `json:"sig"`
}

// EncodeKey returns the text form of pub in chain documents: standard base64.
func EncodeKey(pub ed25519.PublicKey) string { return base64.StdEncoding.EncodeToString(pub) }

// Fingerprint returns the lowercase hex SHA-256 of the raw bytes of pub, as
// Link.Next and hello.release_keys carry it.
func Fingerprint(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])
}

// LinkMessage is the exact text both keys of l sign (its signatures are not
// part of it).
func LinkMessage(l Link) []byte {
	return []byte(LinkDomain + "\n" + strconv.FormatInt(l.Seq, 10) + "\n" + l.From + "\n" + l.To + "\n" +
		l.Next + "\n" + strconv.FormatInt(l.OldUntil, 10))
}

// RevokeMessage is the exact text a revocation of key (its text form) signs.
func RevokeMessage(key string) []byte { return []byte(RevokeDomain + "\n" + key) }

// NewLink returns link seq from the key of oldPriv to the key of newPriv,
// signed by both. next is "" or the fingerprint of the key after newPriv's;
// oldUntil is a Unix time in seconds. It is for the release tooling (cmt-release
// link) and tests; the agent only verifies.
func NewLink(seq int64, oldPriv, newPriv ed25519.PrivateKey, next string, oldUntil int64) (Link, error) {
	if len(oldPriv) != ed25519.PrivateKeySize || len(newPriv) != ed25519.PrivateKeySize {
		return Link{}, errors.New("keys: link: invalid private key")
	}
	if seq < 2 || seq > MaxSeq {
		return Link{}, fmt.Errorf("keys: link: seq %d not in 2..%d", seq, MaxSeq)
	}
	if oldUntil < 0 || oldUntil > MaxOldUntil {
		return Link{}, fmt.Errorf("keys: link: old_until %d not in 0..%d", oldUntil, int64(MaxOldUntil))
	}
	if !validNext(next) {
		return Link{}, errors.New("keys: link: next must be empty or 64 lowercase hex characters")
	}
	from := oldPriv.Public().(ed25519.PublicKey)
	to := newPriv.Public().(ed25519.PublicKey)
	if from.Equal(to) {
		return Link{}, errors.New("keys: link: the old and the new key are the same")
	}
	l := Link{Seq: seq, From: EncodeKey(from), To: EncodeKey(to), Next: next, OldUntil: oldUntil}
	msg := LinkMessage(l)
	l.SigOld = base64.StdEncoding.EncodeToString(ed25519.Sign(oldPriv, msg))
	l.SigNew = base64.StdEncoding.EncodeToString(ed25519.Sign(newPriv, msg))
	return l, nil
}

// NewRevocation returns the revocation of key signed by the private key by
// (key's own, or one after it on the chain).
func NewRevocation(key ed25519.PublicKey, by ed25519.PrivateKey) (Revocation, error) {
	if len(key) != ed25519.PublicKeySize || len(by) != ed25519.PrivateKeySize {
		return Revocation{}, errors.New("keys: revocation: invalid key")
	}
	k := EncodeKey(key)
	return Revocation{Key: k, By: EncodeKey(by.Public().(ed25519.PublicKey)),
		Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(by, RevokeMessage(k)))}, nil
}

// ParseChain decodes a chain document. It fails, and the document counts for
// nothing, when b is longer than MaxChainBytes, is not a JSON object, its schema
// is not the integer 1, links or revoked is not an array (absent or null is an
// empty one) or holds more than MaxChainLinks or MaxChainRevoked entries. An
// entry that is not an object of the expected JSON types (seq and old_until
// JSON integers in the canonical form above, the others strings) is dropped:
// it could never be followed. Unknown members are ignored, but a member twice
// in any object, or a member of the document, a link or a revocation spelt in
// another case than its own (checkMembers), refuses the whole document.
// Everything else (keys, signatures, order) is Walk's to check.
func ParseChain(b []byte) (Chain, error) {
	if len(b) > MaxChainBytes {
		return Chain{}, fmt.Errorf("keys: chain: %d bytes, at most %d", len(b), MaxChainBytes)
	}
	var doc struct {
		Schema  json.RawMessage   `json:"schema"`
		Links   []json.RawMessage `json:"links"`
		Revoked []json.RawMessage `json:"revoked"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return Chain{}, fmt.Errorf("keys: chain: %w", err)
	}
	if err := checkMembers(b); err != nil {
		return Chain{}, fmt.Errorf("keys: chain: %w", err)
	}
	if string(doc.Schema) != strconv.Itoa(ChainSchema) {
		return Chain{}, fmt.Errorf("keys: chain: schema %s, want %d", doc.Schema, ChainSchema)
	}
	if len(doc.Links) > MaxChainLinks || len(doc.Revoked) > MaxChainRevoked {
		return Chain{}, fmt.Errorf("keys: chain: %d links and %d revocations, at most %d and %d",
			len(doc.Links), len(doc.Revoked), MaxChainLinks, MaxChainRevoked)
	}
	c := Chain{Schema: ChainSchema, Links: []Link{}, Revoked: []Revocation{}}
	for _, raw := range doc.Links {
		var rl struct {
			Seq      json.RawMessage `json:"seq"`
			From     string          `json:"from"`
			To       string          `json:"to"`
			Next     string          `json:"next"`
			OldUntil json.RawMessage `json:"old_until"`
			SigOld   string          `json:"sig_old"`
			SigNew   string          `json:"sig_new"`
		}
		if json.Unmarshal(raw, &rl) != nil {
			continue
		}
		seq, ok1 := canonicalInt(rl.Seq, MaxSeq)
		until, ok2 := canonicalInt(rl.OldUntil, MaxOldUntil)
		if !ok1 || !ok2 {
			continue
		}
		c.Links = append(c.Links, Link{Seq: seq, From: rl.From, To: rl.To, Next: rl.Next, OldUntil: until,
			SigOld: rl.SigOld, SigNew: rl.SigNew})
	}
	for _, raw := range doc.Revoked {
		var r Revocation
		if json.Unmarshal(raw, &r) != nil {
			continue
		}
		c.Revoked = append(c.Revoked, r)
	}
	return c, nil
}

// The objects of a chain document whose member names ParseChain knows.
const (
	objOther = iota
	objDocument
	objLink
	objRevocation
	arrLinks   // the document's links: its elements are links
	arrRevoked // the document's revoked: its elements are revocations
)

var knownMembers = map[int][]string{
	objDocument:   {"schema", "links", "revoked"},
	objLink:       {"seq", "from", "to", "next", "old_until", "sig_old", "sig_new"},
	objRevocation: {"key", "by", "sig"},
}

// checkMembers refuses a (syntactically valid) document in which an object
// has a member twice, or the document, a link or a revocation has a member
// whose name differs from a known one only in case (review S2):
// encoding/json would take the last of the twins and match names whatever
// their case, while jsonfilter (fetch.sh) matches exactly, so the two could
// read different chains out of one document. Names compare after JSON
// unescaping, as both decoders see them.
func checkMembers(b []byte) error {
	type frame struct {
		object  bool
		kind    int
		seen    map[string]bool
		key     string // object: the member whose value comes next
		haveKey bool
	}
	var stack []*frame
	// kindOfNext is the kind of a container that starts as the next value.
	kindOfNext := func() int {
		if len(stack) == 0 {
			return objDocument
		}
		f := stack[len(stack)-1]
		switch {
		case f.object && f.kind == objDocument && f.key == "links":
			return arrLinks
		case f.object && f.kind == objDocument && f.key == "revoked":
			return arrRevoked
		case !f.object && f.kind == arrLinks:
			return objLink
		case !f.object && f.kind == arrRevoked:
			return objRevocation
		}
		return objOther
	}
	valueDone := func() {
		if len(stack) > 0 {
			stack[len(stack)-1].haveKey = false
		}
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if n := len(stack); n > 0 && stack[n-1].object && !stack[n-1].haveKey {
			f := stack[n-1]
			if d, ok := tok.(json.Delim); ok && d == '}' {
				stack = stack[:n-1]
				valueDone()
				continue
			}
			name, _ := tok.(string)
			if f.seen[name] {
				return fmt.Errorf("member %q twice in one object", name)
			}
			f.seen[name] = true
			for _, k := range knownMembers[f.kind] {
				if name != k && strings.EqualFold(name, k) {
					return fmt.Errorf("member %q, not %q", name, k)
				}
			}
			f.key, f.haveKey = name, true
			continue
		}
		switch tok {
		case json.Delim('{'):
			stack = append(stack, &frame{object: true, kind: kindOfNext(), seen: map[string]bool{}})
		case json.Delim('['):
			stack = append(stack, &frame{kind: kindOfNext()})
		case json.Delim(']'):
			stack = stack[:len(stack)-1]
			valueDone()
		default:
			valueDone()
		}
	}
}

// MarshalChain encodes c as a chain document (schema 1, indented, one newline
// at the end) that ParseChain reads back unchanged.
func MarshalChain(c Chain) ([]byte, error) {
	c.Schema = ChainSchema
	if c.Links == nil {
		c.Links = []Link{}
	}
	if c.Revoked == nil {
		c.Revoked = []Revocation{}
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// canonicalInt parses a raw JSON value that must be an integer literal in
// 0..max without sign, fraction, exponent or leading zero.
func canonicalInt(raw json.RawMessage, max int64) (int64, bool) {
	s := string(raw)
	if s == "" || len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n > max {
		return 0, false
	}
	return n, true
}

// decodeKey decodes the text form of a public key; only the canonical one is
// taken, so that comparing texts is comparing keys.
func decodeKey(s string) (ed25519.PublicKey, bool) {
	b, ok := decodeCanonical(s, ed25519.PublicKeySize)
	return ed25519.PublicKey(b), ok
}

func decodeSig(s string) ([]byte, bool) { return decodeCanonical(s, ed25519.SignatureSize) }

// smallOrder lists the encodings of the Ed25519 points of small order (as
// libsodium's ge25519_has_small_order does; the sign bit, the top bit of the
// last byte, is ignored): 0 and 1 as y, the two points of order 8, p-1, and
// the non-canonical p and p+1. A signature for such a public key verifies
// without any private key (R the identity and S zero verify any message), so
// a link to one would let anybody sign upgrades.
var smallOrder = [...][32]byte{
	{0x00},
	{0x01},
	{0x26, 0xe8, 0x95, 0x8f, 0xc2, 0xb2, 0x27, 0xb0, 0x45, 0xc3, 0xf4, 0x89, 0xf2, 0xef, 0x98, 0xf0,
		0xd5, 0xdf, 0xac, 0x05, 0xd3, 0xc6, 0x33, 0x39, 0xb1, 0x38, 0x02, 0x88, 0x6d, 0x53, 0xfc, 0x05},
	{0xc7, 0x17, 0x6a, 0x70, 0x3d, 0x4d, 0xd8, 0x4f, 0xba, 0x3c, 0x0b, 0x76, 0x0d, 0x10, 0x67, 0x0f,
		0x2a, 0x20, 0x53, 0xfa, 0x2c, 0x39, 0xcc, 0xc6, 0x4e, 0xc7, 0xfd, 0x77, 0x92, 0xac, 0x03, 0x7a},
	highY(0xec),
	highY(0xed),
	highY(0xee),
}

// highY is the encoding b0 ff … ff 7f (y near the field prime p).
func highY(b0 byte) [32]byte {
	var k [32]byte
	for i := range k {
		k[i] = 0xff
	}
	k[0], k[31] = b0, 0x7f
	return k
}

// SmallOrderKey reports whether k is the encoding of a point of small order
// (see smallOrder), whatever its sign bit: never a key to link to.
func SmallOrderKey(k ed25519.PublicKey) bool {
	if len(k) != ed25519.PublicKeySize {
		return false
	}
	for _, w := range smallOrder {
		if [31]byte(k[:31]) == [31]byte(w[:31]) && k[31]&0x7f == w[31] {
			return true
		}
	}
	return false
}

func decodeCanonical(s string, n int) ([]byte, bool) {
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil || len(b) != n || base64.StdEncoding.EncodeToString(b) != s {
		return nil, false
	}
	return b, true
}

func validNext(s string) bool { return s == "" || lowerHex64(s) }

func lowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !(s[i] >= '0' && s[i] <= '9' || s[i] >= 'a' && s[i] <= 'f') {
			return false
		}
	}
	return true
}

// Root is where a walk starts: the built-in release key, and the fingerprint
// of the key it commits to ("" for none). A Next that is neither "" nor a
// fingerprint commits to no key at all: nothing can be linked from Key.
type Root struct {
	Key  ed25519.PublicKey
	Next string
}

// Trust is the outcome of Walk: the keys along the chain from the root and
// what to make of them. The zero Trust (no root key) accepts nothing.
type Trust struct {
	path     []trustedKey
	revoked  []ed25519.PublicKey
	conflict bool
	proofs   Chain
}

type trustedKey struct {
	pub     ed25519.PublicKey
	revoked bool
	until   int64 // the key's deadline as an older key (not the head)
}

// Walk follows the links of chains from root and says which keys they make
// trusted. It never trusts anything on the word of the documents alone: every
// key on the way is reached from root by signatures.
//
// Links. From the head (at first root.Key, with Seq 1 and the commitment
// root.Next), a link is a candidate when
//   - From is the head (text equality; keys are canonical),
//   - Seq is greater than the Seq of the link that led to the head,
//   - To is a canonical key not on the path yet (no loops, no link to itself)
//     and not of small order (SmallOrderKey), Next is "" or a fingerprint,
//     0 <= OldUntil <= MaxOldUntil,
//   - the commitment in force, when there is one, is Fingerprint(To): root.Next
//     for the first link, then the Next of the link followed last ("" lifts
//     the commitment for the following step), and
//   - SigOld verifies with From and SigNew with To over LinkMessage.
//
// Links whose From is not the head are passed over, wherever they stand in the
// documents: the order of the entries does not matter, and a build with a
// later built-in key passes over the links before it. With no candidate the
// walk ends. Candidates that differ in their signed text (not in their
// signatures) are a conflict (a fork: one key handed on twice). chains are in
// order of precedence: the first document with a candidate decides; when its
// candidates agree the walk follows them and a differing candidate of a later
// document only sets Conflict (the node keeps the chain it stored and turns
// down the new one); when its candidates disagree the walk ends there, with
// Conflict. At most MaxWalk links are followed.
//
// Revocations. A revocation counts when Key is on the path, By is Key or a key
// after it on the path, and Sig verifies with By over RevokeMessage(Key). A
// revoked key is never accepted again. It hands its trust on only along a
// link that was committed to (the commitment was made before the key could
// have been lost): when a revoked key's onward link had no commitment, the
// path ends at that key, and since it is then the head, nothing is accepted
// (the node stops upgrading rather than follow a link that the holder of a lost
// key may have made).
//
// Revocations are judged on the path before it is cut short like that: they
// can only take trust away. The result's Proofs keep the links of that path
// and the counting revocations, which is what a node stores.
func Walk(root Root, chains ...Chain) Trust {
	t := Trust{proofs: Chain{Schema: ChainSchema, Links: []Link{}, Revoked: []Revocation{}}}
	if len(root.Key) != ed25519.PublicKeySize {
		return t
	}
	type entry struct {
		l    Link
		prio int
	}
	var all []entry
	for p, c := range chains {
		ls := c.Links
		if len(ls) > MaxChainLinks {
			ls = ls[:MaxChainLinks]
		}
		for _, l := range ls {
			all = append(all, entry{l, p})
		}
	}
	keys := []ed25519.PublicKey{root.Key}
	texts := []string{EncodeKey(root.Key)}
	at := map[string]int{texts[0]: 0}
	var links []Link
	var committed []bool
	commit, last := root.Next, int64(1)
	for len(links) < MaxWalk {
		head := len(keys) - 1
		type cand struct {
			e   entry
			to  ed25519.PublicKey
			msg string
		}
		var cs []cand
		for _, e := range all {
			if to, msg, ok := followable(e.l, texts[head], commit, last, at); ok {
				cs = append(cs, cand{e, to, msg})
			}
		}
		if len(cs) == 0 {
			break
		}
		best := cs[0].e.prio
		for _, c := range cs {
			best = min(best, c.e.prio)
		}
		var pick *cand
		split := false
		for i := range cs {
			if cs[i].e.prio != best {
				continue
			}
			if pick == nil {
				pick = &cs[i]
			} else if cs[i].msg != pick.msg {
				split = true
			}
		}
		for _, c := range cs {
			if c.msg != pick.msg {
				t.conflict = true
			}
		}
		if split {
			break
		}
		links = append(links, pick.e.l)
		committed = append(committed, commit != "")
		keys = append(keys, pick.to)
		texts = append(texts, pick.e.l.To)
		at[pick.e.l.To] = len(keys) - 1
		commit, last = pick.e.l.Next, pick.e.l.Seq
	}

	revokedAt := make([]bool, len(keys))
	for _, c := range chains {
		rs := c.Revoked
		if len(rs) > MaxChainRevoked {
			rs = rs[:MaxChainRevoked]
		}
		for _, r := range rs {
			i, ok := at[r.Key]
			if !ok || revokedAt[i] {
				continue
			}
			j, ok := at[r.By]
			if !ok || j < i {
				continue
			}
			sig, ok := decodeSig(r.Sig)
			if !ok || !ed25519.Verify(keys[j], RevokeMessage(r.Key), sig) {
				continue
			}
			revokedAt[i] = true
			t.proofs.Revoked = append(t.proofs.Revoked, r)
		}
	}
	for i, k := range keys {
		if revokedAt[i] {
			t.revoked = append(t.revoked, k)
		}
	}
	t.proofs.Links = append(t.proofs.Links, links...)

	end := len(keys) - 1
	for i := range links {
		if revokedAt[i] && !committed[i] {
			end = i
			break
		}
	}
	until := make([]int64, end+1)
	low := int64(math.MaxInt64)
	for i := end - 1; i >= 0; i-- {
		low = min(low, links[i].OldUntil)
		until[i] = low
	}
	for i := 0; i <= end; i++ {
		t.path = append(t.path, trustedKey{pub: keys[i], revoked: revokedAt[i], until: until[i]})
	}
	return t
}

// followable reports whether l is a candidate from the head (see Walk) and
// returns its new key and signed text.
func followable(l Link, headText string, commit string, last int64, at map[string]int) (ed25519.PublicKey, string, bool) {
	if l.From != headText || l.Seq <= last {
		return nil, "", false
	}
	if _, on := at[l.To]; on {
		return nil, "", false
	}
	// The commitment first: it costs no signature check.
	if to, ok := decodeKey(l.To); !ok || commit != "" && Fingerprint(to) != commit {
		return nil, "", false
	}
	return signedLink(l)
}

// signedLink reports whether l is well formed and signed as it claims, as any
// walk needs it (Walk adds where it may stand): 2 <= Seq <= MaxSeq,
// 0 <= OldUntil <= MaxOldUntil, Next "" or a fingerprint, From and To
// canonical and different, To not of small order, SigOld by From and SigNew
// by To over LinkMessage. It returns To and the signed text.
func signedLink(l Link) (ed25519.PublicKey, string, bool) {
	if l.Seq < 2 || l.Seq > MaxSeq || l.OldUntil < 0 || l.OldUntil > MaxOldUntil || !validNext(l.Next) || l.From == l.To {
		return nil, "", false
	}
	from, ok1 := decodeKey(l.From)
	to, ok2 := decodeKey(l.To)
	if !ok1 || !ok2 || SmallOrderKey(to) {
		return nil, "", false
	}
	sigOld, ok1 := decodeSig(l.SigOld)
	sigNew, ok2 := decodeSig(l.SigNew)
	if !ok1 || !ok2 {
		return nil, "", false
	}
	msg := LinkMessage(l)
	if !ed25519.Verify(from, msg, sigOld) || !ed25519.Verify(to, msg, sigNew) {
		return nil, "", false
	}
	return to, string(msg), true
}

// signedRevocation reports whether r is well formed and signed by By, as
// Walk needs it (Walk adds where Key and By must stand).
func signedRevocation(r Revocation) bool {
	_, ok1 := decodeKey(r.Key)
	by, ok2 := decodeKey(r.By)
	sig, ok3 := decodeSig(r.Sig)
	return ok1 && ok2 && ok3 && !SmallOrderKey(by) && ed25519.Verify(by, RevokeMessage(r.Key), sig)
}

// KeepChain returns the document a node stores after walk t: the entries of
// kept (what it stored before) that are signed as they claim (signedLink,
// signedRevocation), in their order, then t's proofs that are not among them.
// Entries a walk from this build's root cannot reach stay: a build with
// another built-in key (an upgrade, or a rollback to the build before) walks
// them again, and no revocation is lost. Links are told apart by their signed
// text, revocations by key and signer; a proof stands in for a kept entry of
// the same identity. With more than MaxChainLinks links or MaxChainRevoked
// revocations the oldest kept entries that are not proofs go. Each kept entry
// costs at most one check (two signatures for a link, one for a revocation);
// Walk's proofs are not checked again.
func KeepChain(kept Chain, t Trust) Chain {
	p := t.Proofs()
	proofLinks := make(map[string]Link, len(p.Links))
	for _, l := range p.Links {
		proofLinks[string(LinkMessage(l))] = l
	}
	var links []Link
	var linkIsProof []bool
	seen := map[string]bool{}
	addLink := func(l Link, id string, proof bool) {
		seen[id] = true
		links, linkIsProof = append(links, l), append(linkIsProof, proof)
	}
	ks := kept.Links
	if len(ks) > MaxChainLinks {
		ks = ks[:MaxChainLinks]
	}
	for _, l := range ks {
		id := string(LinkMessage(l))
		if seen[id] {
			continue
		}
		if pl, ok := proofLinks[id]; ok {
			addLink(pl, id, true)
		} else if _, _, ok := signedLink(l); ok {
			addLink(l, id, false)
		}
	}
	for _, l := range p.Links {
		if id := string(LinkMessage(l)); !seen[id] {
			addLink(l, id, true)
		}
	}
	links = dropOldest(links, linkIsProof, MaxChainLinks)

	revID := func(r Revocation) string { return r.Key + "\n" + r.By }
	proofRevs := make(map[string]Revocation, len(p.Revoked))
	for _, r := range p.Revoked {
		proofRevs[revID(r)] = r
	}
	var revs []Revocation
	var revIsProof []bool
	seenRev := map[string]bool{}
	addRev := func(r Revocation, id string, proof bool) {
		seenRev[id] = true
		revs, revIsProof = append(revs, r), append(revIsProof, proof)
	}
	kr := kept.Revoked
	if len(kr) > MaxChainRevoked {
		kr = kr[:MaxChainRevoked]
	}
	for _, r := range kr {
		id := revID(r)
		if seenRev[id] {
			continue
		}
		if pr, ok := proofRevs[id]; ok {
			addRev(pr, id, true)
		} else if signedRevocation(r) {
			addRev(r, id, false)
		}
	}
	for _, r := range p.Revoked {
		if id := revID(r); !seenRev[id] {
			addRev(r, id, true)
		}
	}
	revs = dropOldest(revs, revIsProof, MaxChainRevoked)
	if links == nil {
		links = []Link{}
	}
	if revs == nil {
		revs = []Revocation{}
	}
	return Chain{Schema: ChainSchema, Links: links, Revoked: revs}
}

// dropOldest removes, while es holds more than max entries, the first one
// that is not a proof (proof[i]); the proofs of one walk always fit.
func dropOldest[E any](es []E, proof []bool, max int) []E {
	for len(es) > max {
		i := slices.Index(proof, false)
		if i < 0 {
			break
		}
		es = slices.Delete(es, i, i+1)
		proof = slices.Delete(proof, i, i+1)
	}
	return es
}

// Path returns the keys from the root to the head, root first. It is empty
// without a root key.
func (t Trust) Path() []ed25519.PublicKey {
	out := make([]ed25519.PublicKey, len(t.path))
	for i, k := range t.path {
		out[i] = k.pub
	}
	return out
}

// Head returns the last key of the path, nil without a root key.
func (t Trust) Head() ed25519.PublicKey {
	if len(t.path) == 0 {
		return nil
	}
	return t.path[len(t.path)-1].pub
}

// HeadRevoked reports whether the head has been revoked: then no key is
// accepted until a link committed to before leads on.
func (t Trust) HeadRevoked() bool { return len(t.path) > 0 && t.path[len(t.path)-1].revoked }

// Revoked returns the revoked keys of the walk, root side first (also those
// beyond a cut-off path end, see Walk).
func (t Trust) Revoked() []ed25519.PublicKey { return append([]ed25519.PublicKey(nil), t.revoked...) }

// Conflict reports whether the documents fork (see Walk).
func (t Trust) Conflict() bool { return t.conflict }

// Proofs returns what a node keeps of the walk: the links it followed and the
// revocations that counted, in a document of their own. Walking from the same
// root over Proofs alone gives the same path; a later Walk that puts the stored
// proofs first never loses them (they win every conflict), so what is stored
// only grows.
func (t Trust) Proofs() Chain {
	return Chain{Schema: ChainSchema, Links: append([]Link{}, t.proofs.Links...),
		Revoked: append([]Revocation{}, t.proofs.Revoked...)}
}

// Accepted returns the keys an upgrade signature may verify with at now, the
// head first and then the older keys, newest first:
//   - nothing when the head is revoked;
//   - never a revoked key;
//   - an older key only before its deadline: the old_until of the link it
//     handed on with, or of any later link on the path if that is earlier (a
//     key never outlives a newer one). Unless clockTrusted is false (the wall
//     clock is not plausible yet, sysinfo.MinPlausible): then the older keys
//     are accepted regardless, which is no worse than before the chain.
func (t Trust) Accepted(now time.Time, clockTrusted bool) []ed25519.PublicKey {
	if len(t.path) == 0 || t.HeadRevoked() {
		return nil
	}
	out := []ed25519.PublicKey{t.Head()}
	for i := len(t.path) - 2; i >= 0; i-- {
		k := t.path[i]
		if k.revoked || clockTrusted && now.Unix() >= k.until {
			continue
		}
		out = append(out, k.pub)
	}
	return out
}
