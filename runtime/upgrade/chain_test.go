//go:build unix

package upgrade

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/keys"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/proto"
)

// An upgrade verifies with any key the release key chain makes trusted. When
// none verifies, the upgrader fetches /dl/keys/release-chain.json from the
// center (the download's guarded client, at most 64 KiB, at most once an hour),
// walks it from the built-in key and tries again; the proofs it followed are
// kept in <state>/release-chain.json and walked again from the built-in key on
// every start.
//
// Options.KeyNext, Options.StateDir and Upgrader.ReleaseKeys are new in v1.5:
// the tests reach them by name (setChainOptions, releaseKeysOf), so that this
// file compiles on the code before them too.

const (
	chainPath = "/dl/keys/release-chain.json"
	chainFile = "release-chain.json"
)

// setChainOptions sets the built-in key's commitment (Options.KeyNext, a
// fingerprint) and the state directory (Options.StateDir).
func setChainOptions(t *testing.T, o *Options, next, stateDir string) {
	t.Helper()
	v := reflect.ValueOf(o).Elem()
	for _, f := range []struct{ name, val string }{{"KeyNext", next}, {"StateDir", stateDir}} {
		fv := v.FieldByName(f.name)
		if !fv.IsValid() || fv.Kind() != reflect.String || !fv.CanSet() {
			t.Fatalf("upgrade.Options has no string field %s", f.name)
		}
		fv.SetString(f.val)
	}
}

// releaseKeysOf returns Upgrader.ReleaseKeys(): the fingerprints for
// hello.release_keys.
func releaseKeysOf(t *testing.T, u *Upgrader) []string {
	t.Helper()
	rk, ok := any(u).(interface{ ReleaseKeys() []string })
	if !ok {
		t.Fatal("Upgrader has no ReleaseKeys method")
	}
	return rk.ReleaseKeys()
}

func pubOf(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }
func fpOf(k ed25519.PrivateKey) string             { return keys.Fingerprint(pubOf(k)) }

// chainFix is the upgrader fixture with more keys: the fixture's own release
// key (priv, k1) is the built-in one; k2 and k3 come after it; x is a key no
// chain should lead to.
type chainFix struct {
	*fixture
	k2, k3, x ed25519.PrivateKey
	state     string
}

func newChainFix(t *testing.T) *chainFix {
	t.Helper()
	gen := func() ed25519.PrivateKey {
		_, k, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	f := newFixture(t)
	c := &chainFix{fixture: f, k2: gen(), k3: gen(), x: gen(), state: filepath.Join(filepath.Dir(f.bin), "state")}
	if err := os.Mkdir(c.state, 0o700); err != nil {
		t.Fatal(err)
	}
	return c
}

// opts are the fixture's options for a v1.5 build: k1 commits to k2, and the
// chain is kept in the state directory.
func (c *chainFix) opts(t *testing.T) Options {
	t.Helper()
	o := c.options(c.self, proto.ChannelStable)
	setChainOptions(t, &o, fpOf(c.k2), c.state)
	return o
}

func (c *chainFix) link(t *testing.T, seq int64, from, to ed25519.PrivateKey, next string, until time.Time) keys.Link {
	t.Helper()
	l, err := keys.NewLink(seq, from, to, next, until.Unix())
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func revocation(t *testing.T, key, by ed25519.PrivateKey) keys.Revocation {
	t.Helper()
	r, err := keys.NewRevocation(pubOf(key), by)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func chainDoc(t *testing.T, links []keys.Link, revs ...keys.Revocation) []byte {
	t.Helper()
	b, err := keys.MarshalChain(keys.Chain{Links: links, Revoked: revs})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// publish serves the chain document at /dl/keys/release-chain.json.
func (c *chainFix) publish(t *testing.T, links []keys.Link, revs ...keys.Revocation) {
	c.dl.put(chainPath, chainDoc(t, links, revs...))
}

// store writes the chain the node keeps (as an earlier run would have).
func (c *chainFix) store(t *testing.T, links []keys.Link, revs ...keys.Revocation) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(c.state, chainFile), chainDoc(t, links, revs...), 0o600); err != nil {
		t.Fatal(err)
	}
}

// stored returns the kept chain file, nil when there is none.
func (c *chainFix) stored(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(c.state, chainFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// signedBy publishes a binary of version ver and returns its stable upgrade
// signed by priv.
func (c *chainFix) signedBy(t *testing.T, priv ed25519.PrivateKey, ver string) proto.Upgrade {
	t.Helper()
	up := c.offer(t, ver, []byte(ver), "agent-"+ver)
	sig, err := proto.SignUpgrade(priv, up, proto.PlatformLinux, proto.ArchAMD64)
	if err != nil {
		t.Fatal(err)
	}
	up.Signature = sig
	return up
}

func installs(t *testing.T, u *Upgrader, up proto.Upgrade) {
	t.Helper()
	if restart, err := u.Apply(context.Background(), up); err != nil || !restart {
		t.Fatalf("Apply %s = %v, %v; want it installed", up.Version, restart, err)
	}
}

func refusedAs(t *testing.T, u *Upgrader, up proto.Upgrade, reason string) {
	t.Helper()
	if restart, err := u.Apply(context.Background(), up); restart || err == nil {
		t.Fatalf("Apply %s = %v, %v; want it refused", up.Version, restart, err)
	}
	if r := u.Report(); r == nil || r.Outcome != proto.UpgradeFailed || r.Reason != reason || r.ToVersion != up.Version {
		t.Fatalf("report = %+v, want failed/%s for %s", r, reason, up.Version)
	}
}

func wantKeys(t *testing.T, what string, got []string, ks ...ed25519.PrivateKey) {
	t.Helper()
	want := []string{}
	for _, k := range ks {
		want = append(want, fpOf(k))
	}
	if !slices.Equal(append([]string{}, got...), want) {
		t.Fatalf("%s: release keys %q, want %q", what, got, want)
	}
}

// After the switch to k2 an online node built with k1 gets an upgrade signed
// by k2: no key it trusts verifies it, so it fetches the chain, follows k1 to
// k2 and installs. (Here without a commitment and in memory, as Options before
// v1.5 can say it.)
func TestChainFollowedWhenTheSignatureFails(t *testing.T) {
	c := newChainFix(t)
	c.publish(t, []keys.Link{c.link(t, 2, c.priv, c.k2, fpOf(c.k3), c.now.Add(30*24*time.Hour))})
	installs(t, New(c.options(c.self, proto.ChannelStable)), c.signedBy(t, c.k2, "v2.0.0"))
	if n := c.dl.count(chainPath); n != 1 {
		t.Fatalf("chain fetched %d times, want 1", n)
	}
}

// The proofs are kept in the state directory (0600) and walked again from the
// built-in key on the next start; a changed file earns no trust, and a build
// with another built-in key gets none from the old chain.
func TestChainKeptInTheStateDirectory(t *testing.T) {
	c := newChainFix(t)
	o := c.opts(t)
	l := c.link(t, 2, c.priv, c.k2, fpOf(c.k3), c.now.Add(30*24*time.Hour))
	c.publish(t, []keys.Link{l})
	u := New(o)
	wantKeys(t, "before", releaseKeysOf(t, u), c.priv)
	installs(t, u, c.signedBy(t, c.k2, "v2.0.0"))
	wantKeys(t, "after the walk", releaseKeysOf(t, u), c.k2, c.priv)

	fi, err := os.Lstat(filepath.Join(c.state, chainFile))
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
		t.Fatalf("stored chain: %v %v, want a regular 0600 file", fi, err)
	}
	kept, err := keys.ParseChain(c.stored(t))
	if err != nil || len(kept.Links) != 1 || kept.Links[0] != l || len(kept.Revoked) != 0 {
		t.Fatalf("stored chain %+v, %v", kept, err)
	}

	wantKeys(t, "after a restart", releaseKeysOf(t, New(o)), c.k2, c.priv)
	if n := c.dl.count(chainPath); n != 1 {
		t.Fatalf("chain fetched %d times, want 1: a start reads the stored copy", n)
	}
	bad := l
	bad.OldUntil++
	c.store(t, []keys.Link{bad})
	wantKeys(t, "with an altered stored link", releaseKeysOf(t, New(o)), c.priv)

	c.store(t, []keys.Link{l})
	other := o
	other.Key = pubOf(c.k3)
	wantKeys(t, "with another built-in key", releaseKeysOf(t, New(other)), c.k3)
}

// k1 commits to k2. A link from k1 to another key (what the holder of a lost k1
// could make) is not followed, and nothing is stored; a build without the
// commitment would have followed it.
func TestChainForgedLinkIsRefused(t *testing.T) {
	c := newChainFix(t)
	c.publish(t, []keys.Link{c.link(t, 2, c.priv, c.x, "", c.now.Add(time.Hour))})
	u := New(c.opts(t))
	refusedAs(t, u, c.signedBy(t, c.x, "v2.0.0"), "bad_signature")
	wantKeys(t, "after the forged link", releaseKeysOf(t, u), c.priv)
	if b := c.stored(t); b != nil {
		t.Fatalf("a chain was stored:\n%s", b)
	}

	o := c.opts(t)
	setChainOptions(t, &o, "", c.state)
	installs(t, New(o), c.signedBy(t, c.x, "v2.0.1"))
}

// The chain is fetched at most once an hour, however many offers fail; the
// refusals write nothing.
func TestChainFetchIsRateLimited(t *testing.T) {
	c := newChainFix(t)
	u := New(c.opts(t))
	for i := 0; i < 5; i++ {
		refusedAs(t, u, c.signedBy(t, c.k2, "v2.0."+string(rune('0'+i))), "bad_signature")
	}
	if n := c.dl.count(chainPath); n != 1 {
		t.Fatalf("chain fetched %d times for 5 offers, want 1", n)
	}
	c.now = c.now.Add(59 * time.Minute)
	refusedAs(t, u, c.signedBy(t, c.k2, "v2.0.5"), "bad_signature")
	if n := c.dl.count(chainPath); n != 1 {
		t.Fatalf("chain fetched %d times within the hour, want 1", n)
	}
	if _, err := os.Stat(filepath.Join(c.bin, StateFile)); err == nil {
		t.Fatal("state.json was written for offers refused before any download")
	}
	c.publish(t, []keys.Link{c.link(t, 2, c.priv, c.k2, "", c.now.Add(time.Hour))})
	c.now = c.now.Add(2 * time.Minute)
	installs(t, u, c.signedBy(t, c.k2, "v2.1.0"))
	if n := c.dl.count(chainPath); n != 2 {
		t.Fatalf("chain fetched %d times, want 2 (once more after the hour)", n)
	}
}

// The chain document may be 64 KiB, not a byte more.
func TestChainFetchIsBounded(t *testing.T) {
	c := newChainFix(t)
	base := chainDoc(t, []keys.Link{c.link(t, 2, c.priv, c.k2, "", c.now.Add(time.Hour))})
	padded := func(total int) []byte {
		// {"pad":"xx…", followed by the rest of the document.
		n := total - len(base) - 9
		b := []byte(`{"pad":"` + strings.Repeat("x", n) + `",` + string(base[1:]))
		if len(b) != total {
			t.Fatalf("padded to %d bytes, want %d", len(b), total)
		}
		return b
	}
	u := New(c.opts(t))
	c.dl.put(chainPath, padded(keys.MaxChainBytes+1))
	refusedAs(t, u, c.signedBy(t, c.k2, "v2.0.0"), "bad_signature")
	wantKeys(t, "after an oversized chain", releaseKeysOf(t, u), c.priv)
	if c.stored(t) != nil {
		t.Fatal("an oversized chain was stored")
	}
	c.dl.put(chainPath, padded(keys.MaxChainBytes))
	c.now = c.now.Add(time.Hour)
	installs(t, u, c.signedBy(t, c.k2, "v2.0.1"))
}

// Before any key transition nothing changes from v1.4: an upgrade the built-in
// key verifies is installed without asking for the chain, and an offer that
// does not verify is refused as bad_signature when the center has no chain
// (an older center: 404), with nothing written.
func TestChainUnchangedWithoutAChain(t *testing.T) {
	t.Run("built-in key verifies", func(t *testing.T) {
		c := newChainFix(t)
		installs(t, New(c.opts(t)), c.offer(t, "v2.0.0", []byte("v2.0.0"), "a"))
		if n := c.dl.count(chainPath); n != 0 {
			t.Fatalf("chain fetched %d times, want none", n)
		}
		if c.stored(t) != nil {
			t.Fatal("a chain was stored")
		}
	})
	t.Run("no chain on the center", func(t *testing.T) {
		c := newChainFix(t)
		u := New(c.opts(t))
		refusedAs(t, u, c.signedBy(t, c.x, "v2.0.0"), "bad_signature")
		if n := c.dl.count(chainPath); n != 1 {
			t.Fatalf("chain fetched %d times, want 1", n)
		}
		if c.stored(t) != nil {
			t.Fatal("a chain was stored")
		}
		if _, err := os.Stat(filepath.Join(c.bin, StateFile)); err == nil {
			t.Fatal("state.json was written")
		}
		wantKeys(t, "without a chain", releaseKeysOf(t, u), c.priv)
	})
}

// The chain is fetched like the download: through the guard, and only from
// the center's /dl/ (redirects elsewhere are not followed).
func TestChainFetchIsGuarded(t *testing.T) {
	t.Run("guard refuses the address", func(t *testing.T) {
		c := newChainFix(t)
		c.publish(t, []keys.Link{c.link(t, 2, c.priv, c.k2, "", c.now.Add(time.Hour))})
		o := c.opts(t)
		o.Checker = netguardtest.Guard(t, netguard.LocalNets{}) // refuses loopback
		refusedAs(t, New(o), c.signedBy(t, c.k2, "v2.0.0"), "bad_signature")
		if n := c.dl.count(chainPath); n != 0 {
			t.Fatalf("the refused address was contacted %d times", n)
		}
	})
	t.Run("redirect out of /dl/", func(t *testing.T) {
		c := newChainFix(t)
		c.dl.put("/x/chain.json", chainDoc(t, []keys.Link{c.link(t, 2, c.priv, c.k2, "", c.now.Add(time.Hour))}))
		c.dl.redirect(chainPath, "/x/chain.json")
		refusedAs(t, New(c.opts(t)), c.signedBy(t, c.k2, "v2.0.0"), "bad_signature")
		if n := c.dl.count("/x/chain.json"); n != 0 {
			t.Fatalf("the redirect out of /dl/ was followed %d times", n)
		}
	})
}

// The state file is written atomically into a safe state directory only, never
// through a link or over something that is not a regular file; it is read only
// as a regular file of root or the agent that no other user can write.
// Otherwise the chain is kept in memory and the upgrade still goes ahead.
func TestChainStateFileSafety(t *testing.T) {
	setup := func(t *testing.T) (*chainFix, Options, keys.Link) {
		c := newChainFix(t)
		l := c.link(t, 2, c.priv, c.k2, fpOf(c.k3), c.now.Add(30*24*time.Hour))
		c.publish(t, []keys.Link{l})
		return c, c.opts(t), l
	}
	t.Run("state directory writable by the group", func(t *testing.T) {
		c, o, _ := setup(t)
		chmod(t, c.state, 0o770)
		u := New(o)
		installs(t, u, c.signedBy(t, c.k2, "v2.0.0"))
		wantKeys(t, "in memory", releaseKeysOf(t, u), c.k2, c.priv)
		if _, err := os.Lstat(filepath.Join(c.state, chainFile)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("written into an unsafe directory: %v", err)
		}
	})
	t.Run("symlink in place of the file", func(t *testing.T) {
		c, o, l := setup(t)
		decoy := filepath.Join(filepath.Dir(c.state), "decoy.json")
		content := chainDoc(t, []keys.Link{l})
		if err := os.WriteFile(decoy, content, 0o600); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(c.state, chainFile)
		if err := os.Symlink(decoy, p); err != nil {
			t.Fatal(err)
		}
		u := New(o)
		wantKeys(t, "a link is not read", releaseKeysOf(t, u), c.priv)
		installs(t, u, c.signedBy(t, c.k2, "v2.0.0"))
		if fi, err := os.Lstat(p); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
			t.Fatalf("the link was replaced: %v %v", fi, err)
		}
		if b, _ := os.ReadFile(decoy); !bytes.Equal(b, content) {
			t.Fatal("written through the link")
		}
	})
	t.Run("directory in place of the file", func(t *testing.T) {
		c, o, _ := setup(t)
		p := filepath.Join(c.state, chainFile)
		if err := os.Mkdir(p, 0o700); err != nil {
			t.Fatal(err)
		}
		installs(t, New(o), c.signedBy(t, c.k2, "v2.0.0"))
		if fi, err := os.Lstat(p); err != nil || !fi.IsDir() {
			t.Fatalf("the directory was replaced: %v %v", fi, err)
		}
	})
	t.Run("fifo in place of the file", func(t *testing.T) {
		c, o, _ := setup(t)
		p := filepath.Join(c.state, chainFile)
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Fatalf("mkfifo: %v (the tests need a TMPDIR that can hold a fifo, as /tmp of a Linux container)", err)
		}
		var u *Upgrader
		within(t, 5*time.Second, "New with a fifo for the chain", func() { u = New(o) })
		wantKeys(t, "a fifo is not read", releaseKeysOf(t, u), c.priv)
		within(t, 10*time.Second, "Apply", func() { installs(t, u, c.signedBy(t, c.k2, "v2.0.0")) })
		if fi, err := os.Lstat(p); err != nil || fi.Mode()&fs.ModeNamedPipe == 0 {
			t.Fatalf("the fifo was replaced: %v %v", fi, err)
		}
	})
	t.Run("file writable by the group", func(t *testing.T) {
		c, o, l := setup(t)
		p := filepath.Join(c.state, chainFile)
		if err := os.WriteFile(p, chainDoc(t, []keys.Link{l}), 0o600); err != nil {
			t.Fatal(err)
		}
		chmod(t, p, 0o660)
		u := New(o)
		wantKeys(t, "a file others may have written is not read", releaseKeysOf(t, u), c.priv)
		installs(t, u, c.signedBy(t, c.k2, "v2.0.0"))
		// It is a regular file in a safe directory: replaced, as the agent's own.
		if fi, err := os.Lstat(p); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("not replaced by a 0600 file: %v %v", fi, err)
		}
		wantKeys(t, "after a restart", releaseKeysOf(t, New(o)), c.k2, c.priv)
	})
	t.Run("state directory missing", func(t *testing.T) {
		c, o, _ := setup(t)
		missing := filepath.Join(c.state, "missing")
		setChainOptions(t, &o, fpOf(c.k2), missing)
		installs(t, New(o), c.signedBy(t, c.k2, "v2.0.0"))
		if _, err := os.Lstat(missing); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("the state directory was created: %v", err)
		}
	})
}

// A chain from the center that forks from the stored one is turned down (the
// stored one is kept) and reported as release_key_conflict; a fresh node seeing
// a fork follows neither branch.
func TestChainConflictIsReported(t *testing.T) {
	t.Run("stored chain kept", func(t *testing.T) {
		c := newChainFix(t)
		o := c.opts(t)
		setChainOptions(t, &o, "", c.state) // no commitment: k1 can be handed on to any key
		real := c.link(t, 2, c.priv, c.k2, "", c.now.Add(30*24*time.Hour))
		c.store(t, []keys.Link{real})
		before := c.stored(t)
		c.publish(t, []keys.Link{c.link(t, 2, c.priv, c.x, "", c.now.Add(30*24*time.Hour))})
		u := New(o)
		refusedAs(t, u, c.signedBy(t, c.x, "v2.0.0"), proto.UpgradeReasonReleaseKeyConflict)
		wantKeys(t, "after the fork", releaseKeysOf(t, u), c.k2, c.priv)
		if !bytes.Equal(c.stored(t), before) {
			t.Fatalf("the stored chain changed:\n%s", c.stored(t))
		}
		installs(t, u, c.signedBy(t, c.k2, "v2.0.1"))
	})
	t.Run("fresh node", func(t *testing.T) {
		c := newChainFix(t)
		o := c.opts(t)
		setChainOptions(t, &o, "", c.state)
		c.publish(t, []keys.Link{c.link(t, 2, c.priv, c.k2, "", c.now.Add(time.Hour)), c.link(t, 2, c.priv, c.x, "", c.now.Add(time.Hour))})
		u := New(o)
		refusedAs(t, u, c.signedBy(t, c.k2, "v2.0.0"), proto.UpgradeReasonReleaseKeyConflict)
		wantKeys(t, "after the fork", releaseKeysOf(t, u), c.priv)
		if b := c.stored(t); b != nil {
			t.Fatalf("a chain was stored:\n%s", b)
		}
	})
}

// A revoked key is never accepted again; when the head is revoked no upgrade is
// (release_key_revoked), also after a restart. A node that has followed the
// chain asks for it again before it installs (at most once an hour), so a
// revocation published since is seen even when the signature verifies.
func TestChainRevocationIsReported(t *testing.T) {
	t.Run("head revoked", func(t *testing.T) {
		c := newChainFix(t)
		o := c.opts(t)
		c.publish(t, []keys.Link{c.link(t, 2, c.priv, c.k2, fpOf(c.k3), c.now.Add(30*24*time.Hour))}, revocation(t, c.k2, c.k2))
		u := New(o)
		refusedAs(t, u, c.signedBy(t, c.k2, "v2.0.0"), proto.UpgradeReasonReleaseKeyRevoked)
		wantKeys(t, "head revoked", releaseKeysOf(t, u))
		refusedAs(t, u, c.offer(t, "v2.0.1", []byte("v2.0.1"), "a"), proto.UpgradeReasonReleaseKeyRevoked) // k1, still before old_until
		kept, err := keys.ParseChain(c.stored(t))
		if err != nil || len(kept.Links) != 1 || len(kept.Revoked) != 1 {
			t.Fatalf("stored %+v, %v", kept, err)
		}
		wantKeys(t, "after a restart", releaseKeysOf(t, New(o)))
	})
	t.Run("old key revoked", func(t *testing.T) {
		c := newChainFix(t)
		l := c.link(t, 2, c.priv, c.k2, fpOf(c.k3), c.now.Add(30*24*time.Hour))
		c.store(t, []keys.Link{l}, revocation(t, c.priv, c.priv))
		c.publish(t, []keys.Link{l}, revocation(t, c.priv, c.priv))
		u := New(c.opts(t))
		wantKeys(t, "k1 revoked", releaseKeysOf(t, u), c.k2)
		refusedAs(t, u, c.offer(t, "v2.0.0", []byte("v2.0.0"), "a"), proto.UpgradeReasonReleaseKeyRevoked)
		installs(t, u, c.signedBy(t, c.k2, "v2.0.1"))
	})
	t.Run("revocation learned before installing", func(t *testing.T) {
		c := newChainFix(t)
		l := c.link(t, 2, c.priv, c.k2, fpOf(c.k3), c.now.Add(30*24*time.Hour))
		c.store(t, []keys.Link{l})                              // followed earlier
		c.publish(t, []keys.Link{l}, revocation(t, c.k2, c.k2)) // k2 revoked since
		u := New(c.opts(t))
		wantKeys(t, "before", releaseKeysOf(t, u), c.k2, c.priv)
		refusedAs(t, u, c.signedBy(t, c.k2, "v2.0.0"), proto.UpgradeReasonReleaseKeyRevoked)
		if n := c.dl.count(chainPath); n != 1 {
			t.Fatalf("chain fetched %d times, want 1", n)
		}
	})
}

// Past old_until the old key is out, but while the clock is not trusted (before
// sysinfo.MinPlausible) it is still accepted.
func TestChainOldKeyWithAnUntrustedClock(t *testing.T) {
	c := newChainFix(t)
	c.store(t, []keys.Link{c.link(t, 2, c.priv, c.k2, fpOf(c.k3), c.now.Add(-time.Hour))})
	o := c.opts(t)
	u := New(o)
	wantKeys(t, "trusted clock", releaseKeysOf(t, u), c.k2)
	refusedAs(t, u, c.offer(t, "v2.0.0", []byte("v2.0.0"), "a"), "bad_signature")

	c.now = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	u = New(o)
	wantKeys(t, "untrusted clock", releaseKeysOf(t, u), c.k2, c.priv)
	installs(t, u, c.offer(t, "v2.0.1", []byte("v2.0.1"), "b"))
}

// hello.release_keys carries at most proto.MaxReleaseKeys fingerprints: the
// head, then the newest older keys.
func TestReleaseKeysAreBounded(t *testing.T) {
	c := newChainFix(t)
	ks := []ed25519.PrivateKey{c.priv, c.k2, c.k3}
	for len(ks) < 6 {
		_, k, _ := ed25519.GenerateKey(rand.Reader)
		ks = append(ks, k)
	}
	var links []keys.Link
	for i := 0; i+1 < len(ks); i++ {
		next := ""
		if i+2 < len(ks) {
			next = fpOf(ks[i+2])
		}
		links = append(links, c.link(t, int64(i+2), ks[i], ks[i+1], next, c.now.Add(30*24*time.Hour)))
	}
	c.store(t, links)
	wantKeys(t, "six keys accepted", releaseKeysOf(t, New(c.opts(t))), ks[5], ks[4], ks[3], ks[2])
}

// The tests below cover what a build with another built-in key keeps, the daily
// fetch, its quota and the guard's refusal in the error.

// logLines collects the upgrader's log for the tests to read.
type logLines struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logLines) count(s string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Count(l.b.String(), s)
}

// periodicOf returns Upgrader.RefreshChainPeriodic, the daily fetch.
func periodicOf(t *testing.T, u *Upgrader) func(context.Context) {
	t.Helper()
	p, ok := any(u).(interface{ RefreshChainPeriodic(context.Context) })
	if !ok {
		t.Fatal("Upgrader has no RefreshChainPeriodic method (the daily fetch)")
	}
	return p.RefreshChainPeriodic
}

// A build with another built-in key must not lose what a build before it kept.
// Here the k1 build kept k1 -> k2 and k1's revocation; a k2 build (an upgrade)
// follows k2 -> k3 and writes the state file; the k1 build (a rollback) still
// finds k1 -> k2 and the revocation there.
func TestChainKeptAcrossBuiltInKeys(t *testing.T) {
	c := newChainFix(t)
	l12 := c.link(t, 2, c.priv, c.k2, fpOf(c.k3), c.now.Add(30*24*time.Hour))
	l23 := c.link(t, 3, c.k2, c.k3, "", c.now.Add(60*24*time.Hour))
	r1 := revocation(t, c.priv, c.priv)
	c.store(t, []keys.Link{l12}, r1)
	c.publish(t, []keys.Link{l12, l23}, r1)

	o2 := c.opts(t)
	o2.Key = pubOf(c.k2)
	setChainOptions(t, &o2, fpOf(c.k3), c.state)
	u2 := New(o2)
	wantKeys(t, "the k2 build", releaseKeysOf(t, u2), c.k2)
	installs(t, u2, c.signedBy(t, c.k3, "v2.0.0"))
	wantKeys(t, "the k2 build after the walk", releaseKeysOf(t, u2), c.k3, c.k2)

	kept, err := keys.ParseChain(c.stored(t))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(kept.Links, l12) || !slices.Contains(kept.Links, l23) || !slices.Contains(kept.Revoked, r1) {
		t.Fatalf("the stored chain lost entries:\n%s", c.stored(t))
	}
	wantKeys(t, "the k1 build again", releaseKeysOf(t, New(c.opts(t))), c.k3, c.k2)
}

// The daily fetch and the fetch before an install (a node that holds proofs) do
// not use up the hourly quota of the fetch after a signature no accepted key
// verifies, the one the node needs.
func TestChainFetchQuotas(t *testing.T) {
	ctx := context.Background()
	t.Run("daily fetch", func(t *testing.T) {
		c := newChainFix(t)
		u := New(c.opts(t))
		periodicOf(t, u)(ctx)
		if n := c.dl.count(chainPath); n != 1 {
			t.Fatalf("daily fetch: %d requests, want 1", n)
		}
		c.publish(t, []keys.Link{c.link(t, 2, c.priv, c.k2, "", c.now.Add(time.Hour))})
		installs(t, u, c.signedBy(t, c.k2, "v2.0.0"))
		if n := c.dl.count(chainPath); n != 2 {
			t.Fatalf("%d requests, want 2: the offer signed by k2 must fetch the chain right after the daily fetch", n)
		}
	})
	t.Run("fetch before an install", func(t *testing.T) {
		c := newChainFix(t)
		c.store(t, []keys.Link{c.link(t, 2, c.priv, c.k2, fpOf(c.k3), c.now.Add(30*24*time.Hour))})
		u := New(c.opts(t))
		// Verifies (k1, still before old_until), so the node asks for the chain
		// first; then the channel turns it down, before any download.
		refusedAs(t, u, c.offerOn(t, proto.ChannelBeta, "v2.0.0", []byte("v2.0.0"), "b"), "channel_mismatch")
		if n := c.dl.count(chainPath); n != 1 {
			t.Fatalf("%d requests, want 1", n)
		}
		refusedAs(t, u, c.signedBy(t, c.x, "v2.0.1"), "bad_signature")
		if n := c.dl.count(chainPath); n != 2 {
			t.Fatalf("%d requests, want 2: the failed signature must fetch the chain", n)
		}
		refusedAs(t, u, c.signedBy(t, c.x, "v2.0.2"), "bad_signature")
		if n := c.dl.count(chainPath); n != 2 {
			t.Fatalf("%d requests, want 2: that quota is once an hour", n)
		}
		periodicOf(t, u)(ctx)
		if n := c.dl.count(chainPath); n != 3 {
			t.Fatalf("%d requests, want 3: the daily fetch has no hourly quota of its own", n)
		}
	})
}

// The daily fetch learns a revocation without any offer; a failed one is
// counted and logged and changes nothing else.
func TestChainPeriodicFetch(t *testing.T) {
	ctx := context.Background()
	t.Run("learns a revocation", func(t *testing.T) {
		c := newChainFix(t)
		l := c.link(t, 2, c.priv, c.k2, fpOf(c.k3), c.now.Add(30*24*time.Hour))
		c.store(t, []keys.Link{l})
		c.publish(t, []keys.Link{l}, revocation(t, c.k2, c.k2))
		u := New(c.opts(t))
		wantKeys(t, "before", releaseKeysOf(t, u), c.k2, c.priv)
		periodicOf(t, u)(ctx)
		wantKeys(t, "after the daily fetch", releaseKeysOf(t, u))
		if r := u.Report(); r != nil {
			t.Fatalf("report %+v: the daily fetch reports nothing", r)
		}
		if kept, err := keys.ParseChain(c.stored(t)); err != nil || len(kept.Revoked) != 1 {
			t.Fatalf("stored %+v, %v", kept, err)
		}
	})
	t.Run("failures are counted and logged", func(t *testing.T) {
		c := newChainFix(t)
		var logs logLines
		o := c.opts(t)
		o.Log = slog.New(slog.NewTextHandler(&logs, nil))
		o.Checker = netguardtest.Guard(t, netguard.LocalNets{}) // refuses the center's loopback address
		u := New(o)
		p := periodicOf(t, u)
		p(ctx)
		p(ctx)
		if n := logs.count("periodic release key chain fetch failed"); n != 2 || logs.count("failures=2") != 1 {
			t.Fatalf("%d failures logged (want 2, the second with failures=2):\n%s", n, logs.b.String())
		}
		if r := u.Report(); r != nil {
			t.Fatalf("report %+v: a failed daily fetch reports nothing", r)
		}
		refusedAs(t, u, c.signedBy(t, c.x, "v2.0.0"), "bad_signature")
	})
}

// The daily fetch never waits: while another fetch is in flight it does
// nothing.
func TestChainPeriodicFetchDoesNotWait(t *testing.T) {
	c := newChainFix(t)
	c.dl.put(chainPath, chainDoc(t, nil))
	g := c.dl.gate(t, chainPath)
	u := New(c.opts(t))
	ch := applyAsync(u, context.Background(), c.signedBy(t, c.x, "v2.0.0"))
	waitFor(t, g.started, "the chain fetch of the offer")
	within(t, 2*time.Second, "the daily fetch", func() { periodicOf(t, u)(context.Background()) })
	if n := c.dl.count(chainPath); n != 1 {
		t.Fatalf("%d requests, want 1", n)
	}
	g.open()
	if r := result(t, ch); r.restart || r.err == nil {
		t.Fatalf("Apply = %v, %v; want the offer refused", r.restart, r.err)
	}
}

// When the guard refuses the chain fetch (a fake-ip resolver on a router), the
// refusal's error carries netguard's, so that status.json can say why (the
// agent's blockedDownloadMessage); the reason stays bad_signature.
func TestChainFetchBlockedIsInTheError(t *testing.T) {
	c := newChainFix(t)
	o := c.opts(t)
	o.Checker = netguardtest.Guard(t, netguard.LocalNets{})
	u := New(o)
	if _, err := u.Apply(context.Background(), c.signedBy(t, c.k2, "v2.0.0")); !netguard.IsBlocked(err) {
		t.Fatalf("err = %v, want it to carry the guard's refusal", err)
	}
	if r := u.Report(); r == nil || r.Reason != "bad_signature" {
		t.Fatalf("report = %+v, want bad_signature", r)
	}
}
