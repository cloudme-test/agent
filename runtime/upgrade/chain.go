package upgrade

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"go.cloud.me/test-agent/keys"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/fsutil"
	"go.cloud.me/test-agent/runtime/sysinfo"
)

// The release key chain in the upgrader.
//
// An upgrade verifies with any key the chain makes trusted (keys.Walk from
// Options.Key and Options.KeyNext; keys.Trust.Accepted), not with the built-in
// key alone. The center's chain document (chainURLPath) is fetched with the
// download's own client (through the guard, redirects only within the
// center's /dl/, at most keys.MaxChainBytes, chainFetchTimeout), one fetch at
// a time, on three occasions, each with a limit of its own:
//
//   - After a signature no accepted key verifies: the fetch the node needs to
//     follow a key transition. At most once every chainFetchEvery, a quota
//     nothing else uses. The upgrade is then tried again; a guard refusal of
//     the fetch goes into the refusal's error.
//   - Before accepting an upgrade that does verify, when the node keeps chain
//     proofs (it has followed a link or knows a revocation): so that a
//     revocation published since is honoured before the install. Skipped when
//     any fetch was attempted within chainFetchEvery.
//   - Daily (RefreshChainPeriodic, on the agent's schedule with random spread):
//     so that every node learns a transition or a revocation within about a
//     day, upgrade or not. It never waits (a fetch in flight makes it skip),
//     and a failure is only counted and logged.
//
// A fetched document is walked after the document the node keeps (that one
// wins a fork: release_key_conflict). What the node keeps is a chain document,
// never a list of trusted keys: keys.KeepChain of what it kept before and the
// walk's proofs, so entries for another built-in key (written by the build
// before an upgrade, or after a rollback) and revocations are never dropped. It
// is ChainFile in the state directory, written atomically (0600) while the
// directory is safe and the name is a regular file or free, otherwise kept in
// memory with a warning, and written only when the walk's proofs change. Every
// start walks the stored document again from the built-in key, so an altered
// file earns no trust.

// ChainFile is the file in Options.StateDir that keeps the chain document.
const ChainFile = "release-chain.json"

const (
	// chainURLPath is where the center publishes the chain document.
	chainURLPath = "/dl/keys/release-chain.json"
	// chainFetchEvery is the quota of the fetch after a failed signature, and
	// of the fetch before an install.
	chainFetchEvery = time.Hour
	// chainFetchTimeout bounds one fetch of the chain.
	chainFetchTimeout = 30 * time.Second
)

// chainState is the Upgrader's view of the release key chain. fetchMu makes
// fetches one at a time and is held across the request; mu guards the rest
// and is held only briefly, never together with Upgrader.mu. Lock order:
// (Upgrader.applyMu,) fetchMu, mu.
type chainState struct {
	fetchMu sync.Mutex
	mu      sync.Mutex
	trust   keys.Trust
	// kept is the chain document last read from ChainFile or written to it (or
	// that would have been written, when it cannot be): it is walked first,
	// and kept on (keys.KeepChain) when the proofs change.
	kept keys.Chain
	// proofs is keys.MarshalChain(trust.Proofs()), to see when they change.
	proofs []byte
	// known: the proofs hold a link or a revocation.
	known bool
	// failedAt is the last fetch after a failed signature, anyAt the last
	// fetch of any kind; zero before the first.
	failedAt, anyAt time.Time
	// conflict: the last chain fetched forked from the kept one.
	conflict bool
	// periodicFailures counts the daily fetches that failed in a row.
	periodicFailures int
}

// set makes t the chain state (mu held) and reports whether its proofs differ
// from the ones before.
func (c *chainState) set(t keys.Trust) bool {
	p := t.Proofs()
	b, err := keys.MarshalChain(p)
	if err != nil {
		b = nil // plain strings and integers: cannot fail
	}
	changed := !bytes.Equal(b, c.proofs)
	c.trust, c.proofs, c.known = t, b, len(p.Links)+len(p.Revoked) > 0
	return changed
}

// fetchedWithin reports whether now is less than chainFetchEvery after last (a
// clock that went back does not hold a fetch up).
func fetchedWithin(last, now time.Time) bool {
	return !last.IsZero() && !now.Before(last) && now.Sub(last) < chainFetchEvery
}

func (u *Upgrader) chainRoot() keys.Root { return keys.Root{Key: u.o.Key, Next: u.o.KeyNext} }

// clockTrusted reports whether now is a wall time the agent believes: before
// sysinfo.MinPlausible old_until is not applied.
func clockTrusted(now time.Time) bool { return !now.Before(sysinfo.MinPlausible) }

func verifyAny(ks []ed25519.PublicKey, up proto.Upgrade, p proto.Platform, a proto.Arch) bool {
	return slices.ContainsFunc(ks, func(k ed25519.PublicKey) bool { return proto.VerifyUpgrade(k, up, p, a) })
}

// loadChain walks the stored chain document from the built-in key (New).
func (u *Upgrader) loadChain() {
	var kept keys.Chain
	if b := u.readChainFile(); b != nil {
		if c, err := keys.ParseChain(b); err != nil {
			u.o.Log.Warn("ignoring the stored release key chain", "err", err)
		} else {
			kept = c
		}
	}
	u.chain.mu.Lock()
	defer u.chain.mu.Unlock()
	u.chain.kept = kept
	u.chain.set(keys.Walk(u.chainRoot(), kept))
}

// readChainFile returns the content of ChainFile, nil when there is none or
// it might not be the agent's own: the state directory is not safe, or the
// file is not a regular file of root or the agent that no one else can write
// (readOwnFile). The chain is then fetched again when it is needed.
func (u *Upgrader) readChainFile() []byte {
	if u.o.StateDir == "" || len(u.o.Key) == 0 {
		return nil
	}
	dir, err := safeDir(u.o.StateDir, androidDataDir(u.o.Platform))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			u.o.Log.Warn("not reading the release key chain: the state directory is not safe", "dir", u.o.StateDir, "err", err)
		}
		return nil
	}
	b, err := readOwnFile(filepath.Join(dir, ChainFile), keys.MaxChainBytes)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			u.o.Log.Warn("not reading the stored release key chain", "err", err)
		}
		return nil
	}
	return b
}

// saveChain writes b to ChainFile (chain.mu held), atomically and 0600, when
// the state directory is safe and the name is free or a regular file (the
// rename replaces it; it never writes through a link). Otherwise the chain
// stays in memory only.
func (u *Upgrader) saveChain(b []byte) {
	if u.o.StateDir == "" {
		return
	}
	dir, err := safeDir(u.o.StateDir, androidDataDir(u.o.Platform))
	if err != nil {
		u.o.Log.Warn("release key chain kept in memory only: the state directory is not safe", "dir", u.o.StateDir, "err", err)
		return
	}
	p := filepath.Join(dir, ChainFile)
	fi, err := os.Lstat(p)
	switch {
	case err == nil && !fi.Mode().IsRegular():
		u.o.Log.Warn("release key chain kept in memory only: not a regular file", "path", p, "mode", fi.Mode().String())
		return
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		u.o.Log.Warn("release key chain kept in memory only", "path", p, "err", err)
		return
	}
	if err := fsutil.WriteFileAtomic(p, b, 0o600); err != nil {
		u.o.Log.Warn("release key chain kept in memory only", "path", p, "err", err)
	}
}

// ReleaseKeys returns the fingerprints for hello.release_keys: the release
// keys an upgrade may be signed with now (keys.Trust.Accepted), the head of
// the chain first and then the older ones, newest first, each once and at
// most proto.MaxReleaseKeys. nil when there are none: no release key, or the
// head is revoked.
func (u *Upgrader) ReleaseKeys() []string {
	now := u.o.Now()
	u.chain.mu.Lock()
	ks := u.chain.trust.Accepted(now, clockTrusted(now))
	u.chain.mu.Unlock()
	var out []string
	for _, k := range ks {
		if len(out) == proto.MaxReleaseKeys {
			break
		}
		if fp := keys.Fingerprint(k); !slices.Contains(out, fp) {
			out = append(out, fp)
		}
	}
	return out
}

// accepts reports whether up verifies with a key accepted now, and whether
// the node knows a chain.
func (u *Upgrader) accepts(up proto.Upgrade) (ok, known bool) {
	now := u.o.Now()
	u.chain.mu.Lock()
	ks, known := u.chain.trust.Accepted(now, clockTrusted(now)), u.chain.known
	u.chain.mu.Unlock()
	return verifyAny(ks, up, u.o.Platform, u.o.Arch), known
}

// verifySignature checks the release signature of up (see the comment at the
// top). It returns ("", nil) when up is signed by an accepted key; ctx's error
// when ctx ended during a fetch; otherwise the report reason and an error,
// which carries the error of the chain fetch it made, if that failed (a guard
// refusal: the agent's blockedDownloadMessage explains it):
//   - release_key_revoked: the head of the chain is revoked (nothing is
//     accepted), or a revoked key signed up;
//   - release_key_conflict: the last chain fetched forked from the kept one;
//   - bad_signature: anything else (no chain, a link that does not verify or
//     was not committed to, an old key past its old_until, a bad signature).
func (u *Upgrader) verifySignature(ctx context.Context, up proto.Upgrade) (string, error) {
	ok, known := u.accepts(up)
	var fetchErr error
	if !ok || known {
		fetchErr = u.refreshChain(ctx, !ok)
		if err := ctx.Err(); err != nil {
			return "", err
		}
		ok, _ = u.accepts(up)
	}
	if ok {
		return "", nil
	}
	u.chain.mu.Lock()
	t, conflict := u.chain.trust, u.chain.conflict
	u.chain.mu.Unlock()
	reason := reasonBadSignature
	switch {
	case t.HeadRevoked() || verifyAny(t.Revoked(), up, u.o.Platform, u.o.Arch):
		reason = proto.UpgradeReasonReleaseKeyRevoked
	case conflict:
		reason = proto.UpgradeReasonReleaseKeyConflict
	}
	err := fmt.Errorf("upgrade: signature does not verify with an accepted release key (%s)", reason)
	if fetchErr != nil {
		err = fmt.Errorf("%w; the release key chain could not be fetched: %w", err, fetchErr)
	}
	return reason, err
}

// refreshChain fetches the chain for a signature check (see the comment at the
// top): failed after a signature no accepted key verified, within its own
// hourly quota; otherwise before an install, skipped when any fetch was
// attempted within the hour. It waits for a fetch in flight (at most
// chainFetchTimeout). It returns the fetch's error.
func (u *Upgrader) refreshChain(ctx context.Context, failed bool) error {
	u.chain.fetchMu.Lock()
	defer u.chain.fetchMu.Unlock()
	now := u.o.Now()
	u.chain.mu.Lock()
	last := u.chain.anyAt
	if failed {
		last = u.chain.failedAt
	}
	if fetchedWithin(last, now) {
		u.chain.mu.Unlock()
		return nil
	}
	u.chain.anyAt = now
	if failed {
		u.chain.failedAt = now
	}
	u.chain.mu.Unlock()
	found, err := u.fetchAndMerge(ctx)
	switch {
	case err != nil:
		u.o.Log.Warn("cannot fetch the release key chain", "err", err)
	case !found:
		u.o.Log.Info("the center has no release key chain")
	}
	return err
}

// RefreshChainPeriodic fetches the center's release key chain once; the agent
// calls it about once a day, at a random point. It never waits: with a fetch in
// flight it does nothing. A failure changes nothing (no report, no block,
// nothing else waits for it); it is counted and logged with the number of
// failures in a row. It does not touch the quotas of the other fetches. Without
// a release key there is nothing to fetch for.
func (u *Upgrader) RefreshChainPeriodic(ctx context.Context) {
	if len(u.o.Key) == 0 || !u.chain.fetchMu.TryLock() {
		return
	}
	defer u.chain.fetchMu.Unlock()
	u.chain.mu.Lock()
	u.chain.anyAt = u.o.Now()
	u.chain.mu.Unlock()
	found, err := u.fetchAndMerge(ctx)
	if ctx.Err() != nil {
		return
	}
	u.chain.mu.Lock()
	n := 0
	if err != nil {
		u.chain.periodicFailures++
		n = u.chain.periodicFailures
	} else {
		u.chain.periodicFailures = 0
	}
	u.chain.mu.Unlock()
	switch {
	case err != nil:
		u.o.Log.Warn("periodic release key chain fetch failed", "failures", n, "err", err)
	case !found:
		u.o.Log.Debug("periodic release key chain fetch: the center has none")
	default:
		u.o.Log.Debug("periodic release key chain fetch done")
	}
}

// fetchAndMerge fetches the center's chain (fetchMu held) and walks it after
// the kept document. When the walk's proofs change, the kept document becomes
// keys.KeepChain of the old one and the walk, and is saved. found is false
// for a center without a chain (HTTP 404).
func (u *Upgrader) fetchAndMerge(ctx context.Context) (found bool, err error) {
	fetched, err := u.fetchChain(ctx)
	if err != nil || fetched == nil {
		return false, err
	}
	u.chain.mu.Lock()
	defer u.chain.mu.Unlock()
	t := keys.Walk(u.chainRoot(), u.chain.kept, *fetched)
	u.chain.conflict = t.Conflict()
	if t.Conflict() {
		u.o.Log.Warn("the center's release key chain forks from the one this node keeps; keeping its own")
	}
	if u.chain.set(t) {
		u.chain.kept = keys.KeepChain(u.chain.kept, t)
		b, err := keys.MarshalChain(u.chain.kept)
		if err == nil {
			u.o.Log.Info("release key chain updated", "keys", len(t.Path()), "revoked", len(t.Revoked()), "head_revoked", t.HeadRevoked())
			u.saveChain(b)
		}
	}
	return true, nil
}

// fetchChain gets the center's chain document with the download's client
// (client: the guard, redirects within <origin>/dl/ only), nil without an
// error when the center has none (HTTP 404: a center from before v1.5).
func (u *Upgrader) fetchChain(ctx context.Context) (*keys.Chain, error) {
	origin, err := url.Parse(u.o.AllowedOrigin)
	if err != nil {
		return nil, fmt.Errorf("upgrade: release key chain: %w", err)
	}
	raw := (&url.URL{Scheme: origin.Scheme, Host: origin.Host, Path: chainURLPath}).String()
	if !u.allowedURL(raw) {
		return nil, fmt.Errorf("upgrade: release key chain: %s is not under %s/dl/", raw, u.o.AllowedOrigin)
	}
	ctx, cancel := context.WithTimeout(ctx, chainFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	client, release, err := u.client()
	if err != nil {
		return nil, err
	}
	defer release()
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, nil
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("upgrade: release key chain: HTTP %d", resp.StatusCode)
	case resp.ContentLength > keys.MaxChainBytes:
		return nil, fmt.Errorf("upgrade: release key chain: %d bytes announced, at most %d", resp.ContentLength, keys.MaxChainBytes)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, keys.MaxChainBytes+1))
	if err != nil {
		return nil, fmt.Errorf("upgrade: release key chain: %w", err)
	}
	if len(b) > keys.MaxChainBytes {
		return nil, fmt.Errorf("upgrade: release key chain: more than %d bytes", keys.MaxChainBytes)
	}
	c, err := keys.ParseChain(b)
	if err != nil {
		return nil, err
	}
	return &c, nil
}
