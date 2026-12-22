package main

// OpenWrt's servers and the QEMU tests. The harness reaches downloads.openwrt.org (or
// archive.openwrt.org) for two things only: the image it boots and the guest's own package feeds
// (opkg update / apk update and the dependencies the installer adds). Both come from caches on
// the CI host, checked against digests; OpenWrt's servers are used only when a cache has nothing
// at all for the run (with a WARNING, and what is fetched is kept), and never with
// CMT_OWRT_OFFLINE=1. A damaged cache fails the run: it is never replaced silently.
//
//   - Images: images.lock (embedded) pins, per release and target, the image file and its
//     sha256; the release a series runs is the one release of that series in the lock. The
//     image is cached as <cache>/<release>/<file>, checked against the lock on every run.
//   - Feeds: the guest's official feeds point at the harness (http://10.0.2.2:<port>/owrt/, with
//     downloads.openwrt.org and archive.openwrt.org on 127.0.0.1 in the guest's /etc/hosts). The
//     harness replays a recording of what the same scenario fetched before
//     (<feeds>/<release>/<target>/<kind>/current -> snap/<id>, SHA256SUMS and id as the release
//     clients' snapshot, scripts/ci/owrt-mirror.sh), or, when there is none, records what the
//     guest fetches through it and keeps it once the run passed. The guest's package managers
//     check the signatures of every index and the hash of every package as always.

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// offline reports CMT_OWRT_OFFLINE=1: nothing may come from OpenWrt's servers.
func offline() bool { return os.Getenv("CMT_OWRT_OFFLINE") == "1" }

type offlineTransport struct{}

func (offlineTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("CMT_OWRT_OFFLINE=1: no request to %s (OpenWrt's servers are not used offline)", r.URL.Redacted())
}

// newHTTPClient is the client for OpenWrt's servers: with CMT_OWRT_OFFLINE=1 it refuses every
// request, so whatever was missed below fails instead of going out.
func newHTTPClient() *http.Client {
	if offline() {
		return &http.Client{Transport: offlineTransport{}}
	}
	return &http.Client{Timeout: 30 * time.Minute}
}

//go:embed images.lock
var imageLockText string

type lockEntry struct {
	Release, Target, Server, Name, SHA string
}

// base is the releases directory the entry's image (and the guest's feeds) come from.
func (e lockEntry) base() string {
	if e.Server == "archive" {
		return archiveURL
	}
	return releasesURL
}

// imageLock: release -> target -> entry.
type imageLock map[string]map[string]lockEntry

var (
	releaseRe = regexp.MustCompile(`^(\d+\.\d+)\.\d+$`)
	sha256Re  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	fileRe    = regexp.MustCompile(`^openwrt-[A-Za-z0-9._-]+$`)
)

// parseImageLock reads lines "<release> <target> <downloads|archive> <image file> <sha256>"
// (# starts a comment). One release per series, one entry per release and target.
func parseImageLock(text string) (imageLock, error) {
	l := imageLock{}
	series := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(text))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 5 {
			return nil, fmt.Errorf("images.lock line %d: want <release> <target> <downloads|archive> <file> <sha256>", n)
		}
		e := lockEntry{Release: f[0], Target: f[1], Server: f[2], Name: f[3], SHA: f[4]}
		m := releaseRe.FindStringSubmatch(e.Release)
		switch {
		case m == nil:
			return nil, fmt.Errorf("images.lock line %d: release %q", n, e.Release)
		case targets[e.Target].QEMU == "":
			return nil, fmt.Errorf("images.lock line %d: unknown target %q", n, e.Target)
		case e.Server != "downloads" && e.Server != "archive":
			return nil, fmt.Errorf("images.lock line %d: server %q (downloads or archive)", n, e.Server)
		case !fileRe.MatchString(e.Name):
			return nil, fmt.Errorf("images.lock line %d: file %q", n, e.Name)
		case !sha256Re.MatchString(e.SHA):
			return nil, fmt.Errorf("images.lock line %d: %q is not a sha256", n, e.SHA)
		}
		if r, ok := series[m[1]]; ok && r != e.Release {
			return nil, fmt.Errorf("images.lock line %d: series %s has two releases (%s, %s)", n, m[1], r, e.Release)
		}
		series[m[1]] = e.Release
		if l[e.Release] == nil {
			l[e.Release] = map[string]lockEntry{}
		}
		if _, dup := l[e.Release][e.Target]; dup {
			return nil, fmt.Errorf("images.lock line %d: %s %s twice", n, e.Release, e.Target)
		}
		l[e.Release][e.Target] = e
	}
	return l, sc.Err()
}

// release returns the release images.lock runs for series.
func (l imageLock) release(series string) (string, bool) {
	for r := range l {
		if strings.HasPrefix(r, series+".") {
			return r, true
		}
	}
	return "", false
}

// imageInfo is the image a run boots and where it came from.
type imageInfo struct {
	Path, Release, Target string
	Base                  string // the releases directory OpenWrt publishes it in (releasesURL or archiveURL)
	SHA                   string // sha256 of the file at Path
	Against               string // what SHA was checked against: images.lock or OpenWrt's sha256sums
	Cached                bool   // taken from the image cache as it was (false: downloaded by this run)
}

// URL is where OpenWrt publishes the image.
func (im imageInfo) URL() string {
	return im.Base + im.Release + "/" + targets[im.Target].Dir + "/" + filepath.Base(im.Path)
}

// String is the run's image line: the cached file (or this run's download into the cache), its
// sha256 and what it was checked against, and where OpenWrt published it. An image from the cache
// does not read as if it had been fetched.
func (im imageInfo) String() string {
	how := "from the image cache"
	if !im.Cached {
		how = "downloaded by this run into the image cache"
	}
	return fmt.Sprintf("OpenWrt %s %s: %s %s %s (sha256 %s, checked against %s; originally from %s)",
		im.Release, im.Target, filepath.Base(im.Path), how, im.Path, im.SHA, im.Against, im.URL())
}

// resolveImage returns the image to boot (the cached file as downloaded: a disk image is
// unpacked by startVM into the run's work directory) and where it came from. With an
// images.lock entry the cached file must match the lock's sha256 (else the run fails: damage is
// not repaired by a download); a missing one is downloaded with a warning, checked, and kept;
// offline, a missing one fails. Without an entry the image is looked up live as before (newest
// release of the series, OpenWrt's sha256sums), with a warning; offline that fails.
func resolveImage(ctx context.Context, hc *http.Client, lock imageLock, cache, series, release, target string, warn io.Writer) (imageInfo, error) {
	tg := targets[target]
	if release == "" {
		release, _ = lock.release(series)
	} else if !strings.HasPrefix(release, series+".") {
		return imageInfo{}, fmt.Errorf("release %s is not of series %s", release, series)
	}
	if e, ok := lock[release][target]; ok {
		local := filepath.Join(cache, release, e.Name)
		im := imageInfo{Path: local, Release: release, Target: target, Base: e.base(), SHA: e.SHA, Against: "images.lock", Cached: true}
		switch got := fileSHA(local); {
		case got == e.SHA:
			return im, nil
		case got != "":
			return imageInfo{}, fmt.Errorf("the cached image %s does not match images.lock (sha256 %s, want %s): it is damaged; "+
				"delete it to have it downloaded again", local, got, e.SHA)
		case offline():
			return imageInfo{}, fmt.Errorf("CMT_OWRT_OFFLINE=1: the image %s is not in the cache %s (a run without it downloads it once)", e.Name, cache)
		}
		fmt.Fprintf(warn, "WARNING owrt-harness: %s %s is not in the image cache; downloading it from %s once (checked against images.lock)\n",
			release, target, e.base())
		if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
			return imageInfo{}, err
		}
		tmp, err := download(ctx, hc, im.URL(), local)
		if err != nil {
			return imageInfo{}, err
		}
		if got := fileSHA(tmp); got != e.SHA {
			_ = os.Remove(tmp)
			return imageInfo{}, fmt.Errorf("the download of %s does not match images.lock (sha256 %s, want %s)", e.Name, got, e.SHA)
		}
		if err := os.Rename(tmp, local); err != nil {
			_ = os.Remove(tmp)
			return imageInfo{}, err
		}
		im.Cached = false
		return im, nil
	}
	what := series
	if release != "" {
		what = release
	}
	if offline() {
		return imageInfo{}, fmt.Errorf("CMT_OWRT_OFFLINE=1: images.lock has no image of %s %s", what, target)
	}
	fmt.Fprintf(warn, "WARNING owrt-harness: images.lock has no image of %s %s; looking it up on OpenWrt's servers "+
		"(checked against their sha256sums; add the line -print-lock prints)\n", what, target)
	if release == "" {
		var err error
		if release, err = latestRelease(ctx, hc, series); err != nil {
			return imageInfo{}, err
		}
	}
	im, err := fetchImageInfo(ctx, hc, cache, release, tg)
	im.Target = target
	return im, err
}

// liveImage looks the image of release and target up on OpenWrt's servers: the releases
// directory that has it, its file name and its sha256 from that directory's sha256sums.
func liveImage(ctx context.Context, hc *http.Client, release string, tg Target) (base, name, sum string, err error) {
	base = releasesURL
	sums, err := get(ctx, hc, base+release+"/"+tg.Dir+"/sha256sums")
	if err != nil {
		base = archiveURL
		var aerr error
		if sums, aerr = get(ctx, hc, base+release+"/"+tg.Dir+"/sha256sums"); aerr != nil {
			return "", "", "", fmt.Errorf("%w (archive: %v)", err, aerr)
		}
	}
	if name, err = imageName(ctx, hc, base, release, tg); err != nil {
		return "", "", "", err
	}
	for _, line := range strings.Split(sums, "\n") {
		if f := strings.Fields(line); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			sum = f[0]
		}
	}
	if sum == "" {
		return "", "", "", fmt.Errorf("%s not in sha256sums", name)
	}
	return base, name, sum, nil
}

// lockLine is the images.lock line of series (its newest release unless release is set) and
// target, looked up on OpenWrt's servers (-print-lock).
func lockLine(ctx context.Context, hc *http.Client, series, release, target string) (string, error) {
	tg, ok := targets[target]
	if !ok {
		return "", fmt.Errorf("unknown target %q", target)
	}
	if release == "" {
		var err error
		if release, err = latestRelease(ctx, hc, series); err != nil {
			return "", err
		}
	}
	base, name, sum, err := liveImage(ctx, hc, release, tg)
	if err != nil {
		return "", err
	}
	server := "downloads"
	if base == archiveURL {
		server = "archive"
	}
	return fmt.Sprintf("%s %s %s %s %s", release, target, server, name, sum), nil
}

// gunzipTo unpacks src into dst (a new file). OpenWrt's x86 images carry trailing data after
// the gzip stream; it stops at the end of the stream.
func gunzipTo(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	zr, err := gzip.NewReader(in)
	if err != nil {
		return fmt.Errorf("%s: %w", src, err)
	}
	zr.Multistream(false)
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, zr)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(dst)
		return fmt.Errorf("unpacking %s: %w", src, err)
	}
	return nil
}

// The feed recordings.

const (
	feedKeep      = 3         // recordings kept per release, target and kind
	feedFileLimit = 256 << 20 // the biggest file the recorder keeps
)

var snapIDRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// feedStore serves the guest's official feeds of one release (mounted at /owrt/ of the
// harness's file server, the prefix stripped): from a recording (replay), or through OpenWrt's
// server into a new recording (record).
type feedStore struct {
	dir      string // <root>/<release>/<target>/<kind>
	release  string
	upstream string // record: the releases directory of OpenWrt's server (releasesURL or archiveURL)
	hc       *http.Client
	snap     string            // replay: the recording's directory
	files    map[string]string // replay: path below the recording -> sha256
	staging  string            // record
	mu       sync.Mutex
	misses   []string
}

// openFeedStore opens the recording of release, target and kind below root: replay when there
// is one (it must be intact: current a relative link to snap/<id>, <id> the start of
// sha256(SHA256SUMS), the files exactly those SHA256SUMS lists), record (with a warning) when
// there is none or rerecord is set; offline without a recording, or with rerecord, it fails.
func openFeedStore(root, release, target, kind, upstream string, hc *http.Client, rerecord bool, warn io.Writer) (*feedStore, error) {
	f := &feedStore{dir: filepath.Join(root, release, target, kind), release: release, upstream: upstream, hc: hc}
	cur := filepath.Join(f.dir, "current")
	_, lerr := os.Lstat(cur)
	switch {
	case lerr == nil && !rerecord:
		snap, files, err := checkFeedRecording(f.dir, release)
		if err != nil {
			return nil, fmt.Errorf("the recording of OpenWrt's %s feeds for %s (%s) is damaged, not falling back to OpenWrt's servers: %w; "+
				"delete %s to record it again", release, target, kind, err, cur)
		}
		f.snap, f.files = snap, files
		return f, nil
	case lerr != nil && !errors.Is(lerr, fs.ErrNotExist):
		return nil, lerr
	case offline():
		return nil, fmt.Errorf("CMT_OWRT_OFFLINE=1: no recording of OpenWrt's %s feeds for %s (%s) in %s, or a new one was asked for "+
			"(a run without CMT_OWRT_OFFLINE records it)", release, target, kind, f.dir)
	}
	if err := os.MkdirAll(f.dir, 0o755); err != nil {
		return nil, err
	}
	// what a run that was killed left (a live run's staging is younger than its time limit)
	if old, _ := filepath.Glob(filepath.Join(f.dir, "staging-*")); len(old) > 0 {
		for _, d := range old {
			if fi, err := os.Stat(d); err == nil && time.Since(fi.ModTime()) > 24*time.Hour {
				_ = os.RemoveAll(d)
			}
		}
	}
	staging, err := os.MkdirTemp(f.dir, "staging-")
	if err != nil {
		return nil, err
	}
	f.staging = staging
	why := "there is no recording of them yet"
	if rerecord {
		why = "-rerecord"
	}
	fmt.Fprintf(warn, "WARNING owrt-harness: the guest's OpenWrt %s feeds come from %s (%s); what it fetches is recorded "+
		"for %s (%s) and kept once the run passed\n", release, upstream, why, target, kind)
	return f, nil
}

func (f *feedStore) recording() bool { return f != nil && f.staging != "" }

// missed lists the files the guest asked for that the recording lacks (replay).
func (f *feedStore) missed() []string {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.misses...)
}

// relPath turns a request path into releases/<release>/..., or "" when it is anything else.
func (f *feedStore) relPath(p string) string {
	if strings.Contains(p, "\\") || strings.Contains(p, "\x00") {
		return ""
	}
	clean := path.Clean("/" + p)
	if clean != "/"+strings.TrimPrefix(p, "/") || strings.HasSuffix(p, "/") {
		return "" // dot segments, double slashes, directories
	}
	rel := strings.TrimPrefix(clean, "/")
	if !strings.HasPrefix(rel, "releases/"+f.release+"/") || len(rel) == len("releases/"+f.release+"/") {
		return ""
	}
	return rel
}

func (f *feedStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rel := f.relPath(r.URL.Path)
	if rel == "" || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	if !f.recording() {
		if _, ok := f.files[rel]; !ok {
			f.mu.Lock()
			f.misses = append(f.misses, rel)
			f.mu.Unlock()
			http.NotFound(w, r)
			return
		}
		serveFile(w, r, filepath.Join(f.snap, filepath.FromSlash(rel)))
		return
	}
	local := filepath.Join(f.staging, filepath.FromSlash(rel))
	if _, err := os.Stat(local); err == nil {
		serveFile(w, r, local)
		return
	}
	code, err := f.record(r.Context(), rel, local)
	if err != nil {
		fmt.Fprintf(os.Stderr, "owrt-harness: recording %s: %v\n", rel, err)
		http.Error(w, "the recorder could not fetch it", http.StatusBadGateway)
		return
	}
	if code != http.StatusOK {
		http.Error(w, http.StatusText(code), code)
		return
	}
	serveFile(w, r, local)
}

func serveFile(w http.ResponseWriter, r *http.Request, p string) {
	fh, err := os.Open(p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, "", st.ModTime(), fh)
}

// record fetches releases/<release>/... from OpenWrt's server into local (a 200 complete to
// its announced length only; up to 3 tries on a transport error or a 5xx) and returns the
// status OpenWrt's server answered.
func (f *feedStore) record(ctx context.Context, rel, local string) (int, error) {
	url := f.upstream + strings.TrimPrefix(rel, "releases/")
	var last error
	for try := 1; try <= 3; try++ {
		code, err := f.fetchOnce(ctx, url, local)
		if err == nil && code < 500 {
			return code, nil
		}
		if err == nil {
			err = fmt.Errorf("GET %s: HTTP %d", url, code)
		}
		last = err
		if ctx.Err() != nil {
			break
		}
		time.Sleep(time.Duration(try) * time.Second)
	}
	return 0, last
}

func (f *feedStore) fetchOnce(ctx context.Context, url, local string) (int, error) {
	resp, err := httpGet(ctx, f.hc, url)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return resp.StatusCode, nil
	}
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(local), ".rec-*")
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(tmp, io.LimitReader(resp.Body, feedFileLimit+1))
	switch {
	case err != nil:
	case n > feedFileLimit:
		err = fmt.Errorf("%s is bigger than %d bytes", url, feedFileLimit)
	case resp.ContentLength >= 0 && n != resp.ContentLength:
		err = fmt.Errorf("%s: %d of %d bytes", url, n, resp.ContentLength)
	}
	if err == nil {
		err = tmp.Chmod(0o644)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), local)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return 0, err
	}
	return http.StatusOK, nil
}

// discard throws a recording away (the run failed: what it fetched is not kept).
func (f *feedStore) discard() {
	if f != nil && f.staging != "" {
		_ = os.RemoveAll(f.staging)
	}
}

// commit keeps what was recorded: SHA256SUMS, snap/<id>, current replaced by a rename; the
// newest feedKeep recordings stay. Replay: nothing to do.
func (f *feedStore) commit(out io.Writer) error {
	if !f.recording() {
		return nil
	}
	defer f.discard()
	lock, err := os.OpenFile(filepath.Join(f.dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	var lines []string
	err = filepath.WalkDir(f.staging, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.HasPrefix(d.Name(), ".rec-") {
			return os.Remove(p) // a fetch still in flight when the run ended
		}
		rel, _ := filepath.Rel(f.staging, p)
		lines = append(lines, fileSHA(p)+"  "+filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return err
	}
	if len(lines) == 0 {
		return fmt.Errorf("the guest fetched nothing from OpenWrt's %s feeds: nothing to keep", f.release)
	}
	sort.Slice(lines, func(i, j int) bool { return lines[i][66:] < lines[j][66:] })
	sums := []byte(strings.Join(lines, "\n") + "\n")
	if err := os.WriteFile(filepath.Join(f.staging, "SHA256SUMS"), sums, 0o644); err != nil {
		return err
	}
	sum := sha256.Sum256(sums)
	id := hex.EncodeToString(sum[:])[:16]
	snaps := filepath.Join(f.dir, "snap")
	dest := filepath.Join(snaps, id)
	if err := os.MkdirAll(snaps, 0o755); err != nil {
		return err
	}
	if _, _, cerr := checkSnapDir(dest, f.release, id); cerr == nil {
		now := time.Now()
		_ = os.Chtimes(dest, now, now)
		fmt.Fprintf(out, "owrt-harness: the recording %s of OpenWrt's %s feeds is unchanged\n", id, f.release)
	} else {
		if _, err := os.Stat(dest); err == nil {
			_ = os.RemoveAll(dest) // a damaged copy of the same content: replaced by the one just made
		}
		if err := os.Rename(f.staging, dest); err != nil {
			return err
		}
		fmt.Fprintf(out, "owrt-harness: recorded OpenWrt's %s feeds as %s (%d files)\n", f.release, id, len(lines))
	}
	tmp := filepath.Join(f.dir, ".current-"+randHex())
	if err := os.Symlink("snap/"+id, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(f.dir, "current")); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return pruneSnaps(snaps, id)
}

func randHex() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// pruneSnaps keeps the newest feedKeep recordings, keep among them.
func pruneSnaps(snaps, keep string) error {
	ents, err := os.ReadDir(snaps)
	if err != nil {
		return err
	}
	type snap struct {
		name string
		mod  time.Time
	}
	var all []snap
	for _, e := range ents {
		if !e.IsDir() || e.Name() == keep || !snapIDRe.MatchString(e.Name()) {
			continue
		}
		if fi, err := e.Info(); err == nil {
			all = append(all, snap{e.Name(), fi.ModTime()})
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].mod.After(all[j].mod) })
	for i, s := range all {
		if i+1 >= feedKeep {
			if err := os.RemoveAll(filepath.Join(snaps, s.name)); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkFeedRecording checks dir/current: a relative link to snap/<16 hex>, and that snapshot
// intact (checkSnapDir). It returns the snapshot's directory and its files.
func checkFeedRecording(dir, release string) (string, map[string]string, error) {
	cur := filepath.Join(dir, "current")
	t, err := os.Readlink(cur)
	if err != nil {
		return "", nil, fmt.Errorf("%s is not a link to snap/<id>: %w", cur, err)
	}
	if filepath.IsAbs(t) {
		return "", nil, fmt.Errorf("%s is an absolute link (%s): it must be relative, snap/<id>", cur, t)
	}
	id := strings.TrimPrefix(t, "snap/")
	if !strings.HasPrefix(t, "snap/") || !snapIDRe.MatchString(id) {
		return "", nil, fmt.Errorf("%s points at %s, not at snap/<16 hex digits>", cur, t)
	}
	snap := filepath.Join(dir, "snap", id)
	files, err := checkSnapDirFiles(snap, release, id)
	if err != nil {
		return "", nil, fmt.Errorf("%s -> %s: %w", cur, t, err)
	}
	return snap, files, nil
}

func checkSnapDir(snap, release, id string) (string, map[string]string, error) {
	files, err := checkSnapDirFiles(snap, release, id)
	return snap, files, err
}

// checkSnapDirFiles: snap is a directory whose name id is the start of sha256(SHA256SUMS), and
// the plain files below releases/<release>/ are exactly those SHA256SUMS lists, each matching.
func checkSnapDirFiles(snap, release, id string) (map[string]string, error) {
	st, err := os.Lstat(snap)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("no snapshot directory %s", snap)
	}
	sums, err := os.ReadFile(filepath.Join(snap, "SHA256SUMS"))
	if err != nil || len(sums) == 0 {
		return nil, fmt.Errorf("%s has no SHA256SUMS", snap)
	}
	sum := sha256.Sum256(sums)
	if hex.EncodeToString(sum[:])[:16] != id {
		return nil, fmt.Errorf("%s: its name is not the start of sha256(SHA256SUMS)", snap)
	}
	want := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(string(sums), "\n"), "\n") {
		if len(line) < 67 || line[64:66] != "  " || !sha256Re.MatchString(line[:64]) {
			return nil, fmt.Errorf("%s/SHA256SUMS: line %q", snap, line)
		}
		p := line[66:]
		if !strings.HasPrefix(p, "releases/"+release+"/") || path.Clean(p) != p {
			return nil, fmt.Errorf("%s/SHA256SUMS lists %s, not a file below releases/%s/", snap, p, release)
		}
		want[p] = line[:64]
	}
	got := map[string]bool{}
	err = filepath.WalkDir(snap, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(snap, p)
		rel = filepath.ToSlash(rel)
		switch {
		case d.IsDir() || rel == "SHA256SUMS":
			return nil
		case !d.Type().IsRegular():
			return fmt.Errorf("%s is not a plain file", rel)
		case want[rel] == "":
			return fmt.Errorf("%s is not in its SHA256SUMS", rel)
		case fileSHA(p) != want[rel]:
			return fmt.Errorf("%s does not match its SHA256SUMS", rel)
		}
		got[rel] = true
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", snap, err)
	}
	for p := range want {
		if !got[p] {
			return nil, fmt.Errorf("%s: %s is in its SHA256SUMS but missing", snap, p)
		}
	}
	return want, nil
}

// guestFeedsCmds are the guest's commands that point its official feeds at url (the harness),
// fail when an active feed line still names openwrt.org (grep prints it), and put OpenWrt's
// download servers on 127.0.0.1 in /etc/hosts, so that a request that went elsewhere fails
// instead of reaching them. Three short lines: the serial console of a guest lost the end of a
// 760-byte one.
func guestFeedsCmds(url string) []string { return guestFeedsCmdsAt("", url) }

// guestFeedsCmdsAt is guestFeedsCmds with the guest's root at root (tests).
func guestFeedsCmdsAt(root, url string) []string {
	return []string{
		fmt.Sprintf(`for f in %s %s; do [ -f "$f" ] && sed -i -E 's#https?://(downloads|archive)\.openwrt\.org/#%s/#' "$f"; done; true`,
			root+"/etc/opkg/distfeeds.conf", root+"/etc/apk/repositories.d/distfeeds.list", url),
		fmt.Sprintf(`! cat %s/*.conf %s/*.list %s 2>/dev/null | grep -v '^[[:space:]]*#' | grep 'openwrt\.org'`,
			root+"/etc/opkg", root+"/etc/apk/repositories.d", root+"/etc/apk/repositories"),
		fmt.Sprintf(`grep -q cmt-harness-owrt %[1]s || echo '127.0.0.1 downloads.openwrt.org archive.openwrt.org # cmt-harness-owrt' >> %[1]s`,
			root+"/etc/hosts"),
	}
}
