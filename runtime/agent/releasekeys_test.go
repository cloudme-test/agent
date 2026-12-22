package agent_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/keys"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/upgrade"
)

// hello.release_keys lists the fingerprints of the release keys the node
// accepts (the head of the key chain first), and an upgrade signed by the next
// key is installed after the agent has fetched the chain from the center's /dl/
// and kept it in its state directory.

func fingerprint(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])
}

func TestHelloCarriesTheAcceptedReleaseKeys(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.start()
	s := h.session()
	if want := []string{fingerprint(h.cfg.ReleaseKey)}; !slices.Equal(s.Hello.ReleaseKeys, want) {
		t.Fatalf("hello release_keys = %q, want %q (the built-in key)", s.Hello.ReleaseKeys, want)
	}
}

func TestHelloWithoutAReleaseKeyCarriesNone(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	h.cfg.ReleaseKey = nil
	h.start()
	if s := h.session(); s.Hello.ReleaseKeys != nil {
		t.Fatalf("hello release_keys = %q, want none", s.Hello.ReleaseKeys)
	}
}

func TestUpgradeSignedByTheNextKeyFollowsTheChain(t *testing.T) {
	h := newHarness(t, fakegw.Options{})
	k1 := h.cfg.ReleaseKey
	_, k2, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	link, err := keys.NewLink(2, h.priv, k2, "", time.Now().Add(30*24*time.Hour).Unix())
	if err != nil {
		t.Fatal(err)
	}
	doc, err := keys.MarshalChain(keys.Chain{Links: []keys.Link{link}})
	if err != nil {
		t.Fatal(err)
	}
	h.c.PutFile("keys/release-chain.json", doc)
	h.priv = k2 // the center signs with k2 from now on
	up := h.offer("v2.0.0")
	h.c.SetPushUpgrade(&up)
	h.start()
	_ = h.session()
	if err := h.wait(10 * time.Second); !errors.Is(err, agent.ErrRestart) {
		t.Fatalf("Run = %v, want ErrRestart (the upgrade signed by k2 installed)", err)
	}
	if st, _ := upgrade.LoadState(h.cfg.Profile.BinDir); st.Current == nil || st.Current.Version != "v2.0.0" {
		t.Fatalf("state = %+v", st)
	}
	if n := h.c.Downloads("keys/release-chain.json"); n != 1 {
		t.Fatalf("chain fetched %d times, want 1", n)
	}
	b, err := os.ReadFile(filepath.Join(h.cfg.Profile.StateDir, "release-chain.json"))
	if err != nil {
		t.Fatalf("the chain is not kept in the state directory: %v", err)
	}
	if c, err := keys.ParseChain(b); err != nil || len(c.Links) != 1 || c.Links[0] != link {
		t.Fatalf("kept chain %+v, %v", c, err)
	}

	// The next run trusts both keys from the kept chain, without asking the
	// center again, and says so in its hello.
	h.c.SetPushUpgrade(nil)
	h.start()
	s := h.session()
	if want := []string{fingerprint(k2.Public().(ed25519.PublicKey)), fingerprint(k1)}; !slices.Equal(s.Hello.ReleaseKeys, want) {
		t.Fatalf("hello release_keys = %q, want %q", s.Hello.ReleaseKeys, want)
	}
	if n := h.c.Downloads("keys/release-chain.json"); n != 1 {
		t.Fatalf("chain fetched %d times, want 1", n)
	}
}

// setChainRefreshEvery sets Config.ChainRefreshEvery (v1.5) by name, so that
// this file compiles before the field exists.
func setChainRefreshEvery(t *testing.T, c *agent.Config, d time.Duration) {
	t.Helper()
	f := reflect.ValueOf(c).Elem().FieldByName("ChainRefreshEvery")
	if !f.IsValid() || f.Type() != reflect.TypeOf(time.Duration(0)) {
		t.Fatal("agent.Config has no ChainRefreshEvery (the period of the daily fetch of the release key chain)")
	}
	f.SetInt(int64(d))
}

// The agent fetches the release key chain about once a day (here every 150 ms)
// without any upgrade offer. A revocation it learns shows in the next hello; a
// failed fetch changes nothing the node does: no report, no last_error, the
// session stays.
func TestReleaseKeyChainFetchedDaily(t *testing.T) {
	t.Run("revocation learned", func(t *testing.T) {
		h := newHarness(t, fakegw.Options{})
		setChainRefreshEvery(t, &h.cfg, 150*time.Millisecond)
		r, err := keys.NewRevocation(h.cfg.ReleaseKey, h.priv)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := keys.MarshalChain(keys.Chain{Revoked: []keys.Revocation{r}})
		if err != nil {
			t.Fatal(err)
		}
		h.c.PutFile("keys/release-chain.json", doc)
		h.start()
		s1 := h.session()
		eventually(t, "two daily fetches", func() bool { return h.c.Downloads("keys/release-chain.json") >= 2 })
		s1.Close()
		s2 := h.session()
		if s2.Hello.ReleaseKeys != nil || s2.Hello.LastUpgrade != nil {
			t.Fatalf("hello release_keys %q last_upgrade %+v; want no key (the built-in one is revoked) and no report",
				s2.Hello.ReleaseKeys, s2.Hello.LastUpgrade)
		}
	})
	t.Run("failures change nothing", func(t *testing.T) {
		h := newHarness(t, fakegw.Options{PublicHost: "localhost"})
		setChainRefreshEvery(t, &h.cfg, 150*time.Millisecond)
		h.cfg.UpgradeResolver = fixedResolver{netip.MustParseAddr("198.18.0.1")} // the guard refuses the center (fake-ip)
		h.start()
		s := h.session()
		eventually(t, "two failed daily fetches", func() bool { return h.logCount("periodic release key chain fetch failed") >= 2 })
		if st := h.status(); st.LastError != "" || st.LastUpgrade != nil || !st.Connected {
			t.Fatalf("status %+v: a failed daily fetch must change nothing", st)
		}
		if err := s.SendTask(newTask("c1", proto.KindPing, `{"host":"example.com"}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.WaitFor(ctx10(t), proto.TypeAck, "c1"); err != nil {
			t.Fatalf("the session no longer works: %v", err)
		}
	})
}
