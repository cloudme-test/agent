package main

// Tests of the OpenWrt image cache and the guest feed recordings: the QEMU tests reach
// OpenWrt's servers only when nothing is cached, never with CMT_OWRT_OFFLINE=1, and a damaged
// cache or recording fails the run instead of falling back.

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func TestOfflineClientRefusesEveryRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	t.Setenv("CMT_OWRT_OFFLINE", "1")
	if _, err := newHTTPClient().Get(srv.URL); err == nil || !strings.Contains(err.Error(), "CMT_OWRT_OFFLINE=1") {
		t.Fatalf("offline client: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatal("the offline client reached the server")
	}
	t.Setenv("CMT_OWRT_OFFLINE", "")
	resp, err := newHTTPClient().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if hits.Load() != 1 {
		t.Fatal("the online client did not reach the server")
	}
}

func TestParseImageLock(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	l, err := parseImageLock("# comment\n\n24.10.8 x86-64 downloads openwrt-24.10.8-x86-64-generic-ext4-combined.img.gz " + sum + "\n" +
		"24.10.8 malta-be downloads openwrt-24.10.8-malta-be-vmlinux-initramfs.elf " + sum + "\n" +
		"21.02.7 x86-64 archive openwrt-21.02.7-x86-64-generic-ext4-combined.img.gz " + sum + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := l.release("24.10"); !ok || r != "24.10.8" {
		t.Errorf("release(24.10) = %q %v", r, ok)
	}
	if _, ok := l.release("23.05"); ok {
		t.Error("release(23.05) found")
	}
	if e := l["21.02.7"]["x86-64"]; e.base() != archiveURL || e.SHA != sum {
		t.Errorf("21.02.7 entry %+v (base %s)", e, e.base())
	}
	for _, bad := range []string{
		"24.10.8 x86-64 downloads openwrt-x.img.gz " + sum + "\n24.10.9 x86-64 downloads openwrt-y.img.gz " + sum, // two releases of a series
		"24.10.8 x86-64 downloads openwrt-x.img.gz 1234",                                                          // not a sha256
		"24.10.8 x86-64 elsewhere openwrt-x.img.gz " + sum,                                                        // unknown server
		"24.10.8 nosuch downloads openwrt-x.img.gz " + sum,                                                        // unknown target
		"24.10.8 x86-64 downloads ../x.img.gz " + sum,                                                             // not a plain file name
		"24.10.8 x86-64 downloads openwrt-x.img.gz",                                                               // too few fields
		"24.10.8 x86-64 downloads a " + sum + "\n24.10.8 x86-64 downloads b " + sum,                               // the same target twice
	} {
		if _, err := parseImageLock(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// The images.lock of the repository: every combination the packaging Makefile and its
// scripts run, one release per series, sha256 of the image files.
func TestEmbeddedImageLock(t *testing.T) {
	l, err := parseImageLock(imageLockText)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ series, target string }{
		{"24.10", "x86-64"}, {"24.10", "armsr-armv8"}, {"24.10", "armsr-armv7"}, {"24.10", "malta-le"}, {"24.10", "malta-be"},
		{"25.12", "x86-64"}, {"25.12", "armsr-armv8"}, {"25.12", "armsr-armv7"}, {"25.12", "malta-le"}, {"25.12", "malta-be"},
		{"23.05", "x86-64"}, {"23.05", "armsr-armv8"},
		{"22.03", "x86-64"}, {"22.03", "armvirt-64"}, {"22.03", "malta-be"}, {"22.03", "armvirt-32"},
		{"21.02", "x86-64"}, {"21.02", "armvirt-64"}, {"21.02", "malta-be"}, {"21.02", "armvirt-32"},
	} {
		rel, ok := l.release(c.series)
		if !ok {
			t.Errorf("no release of %s in images.lock", c.series)
			continue
		}
		if _, ok := l[rel][c.target]; !ok {
			t.Errorf("no %s %s in images.lock", rel, c.target)
		}
	}
	// the release clients' snapshot and the QEMU tests use the same 24.10 and 25.12 releases
	for _, want := range []string{"24.10.8", "25.12.6"} {
		if rel, _ := l.release(want[:5]); rel != want {
			t.Errorf("images.lock has %s for %s, want %s (owrt_releases of scripts/release/repo-clients.sh)", rel, want[:5], want)
		}
	}
}

// lockedServer serves one image (a gzip with trailing bytes, as OpenWrt's x86 images) in the
// layout of downloads.openwrt.org and counts every request.
func lockedServer(t *testing.T, gz []byte) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/releases/24.10.9/targets/x86/64/openwrt-24.10.9-x86-64-generic-ext4-combined.img.gz" {
			w.Write(gz)
			return
		}
		http.NotFound(w, r)
	})
	return useReleases(t, mux), &hits
}

func gzWithTrailer(plain []byte) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write(plain)
	zw.Close()
	buf.WriteString("trailing bytes after the gzip stream")
	return buf.Bytes()
}

func TestResolveImageFromTheLock(t *testing.T) {
	gz := gzWithTrailer(bytes.Repeat([]byte("disk "), 500))
	srv, hits := lockedServer(t, gz)
	const name = "openwrt-24.10.9-x86-64-generic-ext4-combined.img.gz"
	lock, err := parseImageLock("24.10.9 x86-64 downloads " + name + " " + sha(gz))
	if err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	ctx := context.Background()
	var warn bytes.Buffer

	// not cached: downloaded (with a warning), checked against the lock, kept
	im, err := resolveImage(ctx, srv.Client(), lock, cache, "24.10", "", "x86-64", &warn)
	if err != nil {
		t.Fatal(err)
	}
	img := im.Path
	if img != filepath.Join(cache, "24.10.9", name) || im.Base != releasesURL || im.Release != "24.10.9" {
		t.Errorf("resolveImage = %+v", im)
	}
	// the image line says where the file is, where OpenWrt published it and its sha256
	published := releasesURL + "24.10.9/targets/x86/64/" + name
	if l := im.String(); l != "OpenWrt 24.10.9 x86-64: "+name+" downloaded by this run into the image cache "+img+" (sha256 "+sha(gz)+
		", checked against images.lock; originally from "+published+")" {
		t.Errorf("image line of a download: %s", l)
	}
	if b, _ := os.ReadFile(img); !bytes.Equal(b, gz) {
		t.Error("the cached image is not the download")
	}
	if !strings.Contains(warn.String(), "WARNING") || hits.Load() != 1 {
		t.Errorf("first fetch: warning %q, %d requests (want a warning and only the image)", warn.String(), hits.Load())
	}
	// cached: no request, no warning, also offline
	warn.Reset()
	t.Setenv("CMT_OWRT_OFFLINE", "1")
	im, err = resolveImage(ctx, newHTTPClient(), lock, cache, "24.10", "", "x86-64", &warn)
	if err != nil {
		t.Fatal(err)
	}
	// offline (from the cache): no "(from https://...)" as if it had been fetched
	if l := im.String(); l != "OpenWrt 24.10.9 x86-64: "+name+" from the image cache "+img+" (sha256 "+sha(gz)+
		", checked against images.lock; originally from "+published+")" || strings.Contains(l, "(from http") {
		t.Errorf("image line of a cached image: %s", l)
	}
	t.Setenv("CMT_OWRT_OFFLINE", "")
	if _, err := resolveImage(ctx, srv.Client(), lock, cache, "24.10", "24.10.9", "x86-64", &warn); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 || warn.Len() != 0 {
		t.Errorf("cached image: %d requests, warning %q", hits.Load(), warn.String())
	}
	// damaged: fails, no download, the file stays for a look
	if err := os.WriteFile(img, []byte("damaged"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveImage(ctx, srv.Client(), lock, cache, "24.10", "", "x86-64", &warn); err == nil || !strings.Contains(err.Error(), "does not match images.lock") {
		t.Fatalf("damaged cache: %v", err)
	}
	if b, _ := os.ReadFile(img); string(b) != "damaged" || hits.Load() != 1 {
		t.Error("the damaged image was replaced or downloaded again")
	}
	os.Remove(img)
	// not cached, offline: fails without a request
	t.Setenv("CMT_OWRT_OFFLINE", "1")
	if _, err := resolveImage(ctx, newHTTPClient(), lock, cache, "24.10", "", "x86-64", &warn); err == nil || !strings.Contains(err.Error(), "CMT_OWRT_OFFLINE=1") {
		t.Fatalf("offline, not cached: %v", err)
	}
	// no lock entry, offline: fails
	if _, err := resolveImage(ctx, newHTTPClient(), lock, cache, "25.12", "", "x86-64", &warn); err == nil || !strings.Contains(err.Error(), "images.lock") {
		t.Fatalf("offline, no lock entry: %v", err)
	}
	t.Setenv("CMT_OWRT_OFFLINE", "")
	if hits.Load() != 1 {
		t.Errorf("offline runs made %d requests", hits.Load()-1)
	}
	// a download that is not what the lock says: fails, nothing is left in the cache
	other, err := parseImageLock("24.10.9 x86-64 downloads " + name + " " + strings.Repeat("0", 64))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolveImage(ctx, srv.Client(), other, cache, "24.10", "", "x86-64", &warn); err == nil || !strings.Contains(err.Error(), "does not match images.lock") {
		t.Fatalf("download against another digest: %v", err)
	}
	if ents, _ := os.ReadDir(filepath.Join(cache, "24.10.9")); len(ents) != 0 {
		t.Errorf("%d files left in the cache (first %s)", len(ents), ents[0].Name())
	}
}

// Without a lock entry the image is looked up live as before (listing, sha256sums), with a
// warning naming the missing entry.
func TestResolveImageWithoutALockEntry(t *testing.T) {
	plain := []byte("disk image")
	srv, downloads, name := imageServer(t, plain, false)
	var warn bytes.Buffer
	cache := t.TempDir()
	for i, how := range []string{"downloaded by this run into the image cache", "from the image cache"} {
		im, err := resolveImage(context.Background(), srv.Client(), imageLock{}, cache, "24.10", "24.10.9", "x86-64", &warn)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(im.Path) != name || im.Release != "24.10.9" || downloads.Load() != 1 {
			t.Errorf("resolveImage = %+v (%d downloads)", im, downloads.Load())
		}
		want := "OpenWrt 24.10.9 x86-64: " + name + " " + how + " " + im.Path + " (sha256 " + im.SHA +
			", checked against OpenWrt's sha256sums; originally from " + releasesURL + "24.10.9/targets/x86/64/" + name + ")"
		if im.String() != want || im.SHA != fileSHA(im.Path) {
			t.Errorf("run %d: image line %s", i, im.String())
		}
	}
	if !strings.Contains(warn.String(), "WARNING") || !strings.Contains(warn.String(), "images.lock") {
		t.Errorf("warning %q", warn.String())
	}
}

func TestGunzipStopsAtTheEndOfTheStream(t *testing.T) {
	plain := bytes.Repeat([]byte("disk "), 1000)
	dir := t.TempDir()
	src := filepath.Join(dir, "i.img.gz")
	if err := os.WriteFile(src, gzWithTrailer(plain), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "disk.img")
	if err := gunzipTo(src, dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); !bytes.Equal(b, plain) {
		t.Error("the unpacked disk differs")
	}
	if err := gunzipTo(filepath.Join(dir, "missing.gz"), dst); err == nil {
		t.Error("a missing file was unpacked")
	}
}

// upstreamFeeds plays downloads.openwrt.org for the feed recorder: two files of 24.10.8, an
// answer of 503 first for the signature (a retry gets it), and a counter of requests.
func upstreamFeeds(t *testing.T, gen *atomic.Int32) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits, sigTries atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/releases/24.10.8/targets/x86/64/packages/Packages.gz":
			fmt.Fprintf(w, "index %d", gen.Load())
		case "/releases/24.10.8/targets/x86/64/packages/Packages.sig":
			if sigTries.Add(1) == 1 {
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
			fmt.Fprintf(w, "signature %d", gen.Load())
		default:
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &hits
}

func fetch(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code, rec.Body.String()
}

const (
	idxPath = "/releases/24.10.8/targets/x86/64/packages/Packages.gz"
	sigPath = "/releases/24.10.8/targets/x86/64/packages/Packages.sig"
)

func TestFeedRecordingRecordsAndReplays(t *testing.T) {
	var gen atomic.Int32
	up, hits := upstreamFeeds(t, &gen)
	root := t.TempDir()
	var warn bytes.Buffer
	open := func(rerecord bool) (*feedStore, error) {
		warn.Reset()
		return openFeedStore(root, "24.10.8", "x86-64", "scenario", up.URL+"/releases/", up.Client(), rerecord, &warn)
	}

	// nothing recorded: records through OpenWrt's server, with a warning
	fs, err := open(false)
	if err != nil {
		t.Fatal(err)
	}
	if !fs.recording() || !strings.Contains(warn.String(), "WARNING") {
		t.Fatalf("no recording yet: recording=%v warning %q", fs.recording(), warn.String())
	}
	if c, b := fetch(t, fs, idxPath); c != 200 || b != "index 0" {
		t.Fatalf("index: %d %q", c, b)
	}
	if c, b := fetch(t, fs, sigPath); c != 200 || b != "signature 0" {
		t.Fatalf("signature (a 503 first): %d %q", c, b)
	}
	before := hits.Load()
	if c, _ := fetch(t, fs, idxPath); c != 200 || hits.Load() != before {
		t.Error("a recorded file was fetched again")
	}
	if c, _ := fetch(t, fs, "/releases/24.10.8/packages/x86_64/base/nothing.ipk"); c != 404 {
		t.Errorf("a file OpenWrt's server does not have: %d", c)
	}
	before = hits.Load()
	for _, p := range []string{"/releases/25.12.6/targets/x86/64/packages/packages.adb", "/releases/24.10.8/../25.12.6/x", "/etc/passwd", "/releases/24.10.8/"} {
		if c, _ := fetch(t, fs, p); c != 404 {
			t.Errorf("%s: %d, want 404", p, c)
		}
	}
	if hits.Load() != before {
		t.Error("a request outside releases/24.10.8/ went to OpenWrt's server")
	}
	if err := fs.commit(io.Discard); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "24.10.8", "x86-64", "scenario")
	cur, err := os.Readlink(filepath.Join(dir, "current"))
	if err != nil || !strings.HasPrefix(cur, "snap/") || len(cur) != len("snap/")+16 {
		t.Fatalf("current -> %q, %v", cur, err)
	}
	sums, _ := os.ReadFile(filepath.Join(dir, cur, "SHA256SUMS"))
	if strings.Count(string(sums), "\n") != 2 || sha(sums)[:16] != filepath.Base(cur) {
		t.Errorf("SHA256SUMS %q of %s", sums, cur)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "staging-*")); len(left) != 0 {
		t.Errorf("staging left: %v", left)
	}

	// recorded: replayed, no request to OpenWrt's server, a miss is a 404 and remembered
	before = hits.Load()
	fs, err = open(false)
	if err != nil {
		t.Fatal(err)
	}
	if fs.recording() || warn.Len() != 0 {
		t.Fatalf("replay: recording=%v warning %q", fs.recording(), warn.String())
	}
	if c, b := fetch(t, fs, idxPath); c != 200 || b != "index 0" {
		t.Errorf("replayed index: %d %q", c, b)
	}
	if c, _ := fetch(t, fs, "/releases/24.10.8/packages/x86_64/base/ca-bundle.ipk"); c != 404 {
		t.Errorf("a file the recording lacks: %d", c)
	}
	if m := fs.missed(); len(m) != 1 || m[0] != "releases/24.10.8/packages/x86_64/base/ca-bundle.ipk" {
		t.Errorf("missed %q", m)
	}
	if hits.Load() != before {
		t.Error("the replay reached OpenWrt's server")
	}
	// offline: replayed the same way
	t.Setenv("CMT_OWRT_OFFLINE", "1")
	if fs, err = open(false); err != nil || fs.recording() {
		t.Fatalf("offline replay: %v", err)
	}
	// offline with nothing recorded (another target): fails
	if _, err := openFeedStore(root, "24.10.8", "malta-be", "scenario", up.URL+"/releases/", newHTTPClient(), false, &warn); err == nil ||
		!strings.Contains(err.Error(), "CMT_OWRT_OFFLINE=1") {
		t.Fatalf("offline without a recording: %v", err)
	}
	t.Setenv("CMT_OWRT_OFFLINE", "")

	// -rerecord with the same content keeps the snapshot; new content makes a new one, 3 kept
	if fs, err = open(true); err != nil || !fs.recording() {
		t.Fatalf("rerecord: %v", err)
	}
	fetch(t, fs, idxPath)
	fetch(t, fs, sigPath)
	if err := fs.commit(io.Discard); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.Readlink(filepath.Join(dir, "current")); again != cur {
		t.Errorf("the same content made %s, was %s", again, cur)
	}
	for i := 1; i <= 4; i++ {
		gen.Store(int32(i))
		if fs, err = open(true); err != nil {
			t.Fatal(err)
		}
		fetch(t, fs, idxPath)
		if err := fs.commit(io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	snaps, _ := filepath.Glob(filepath.Join(dir, "snap", "*"))
	cur, _ = os.Readlink(filepath.Join(dir, "current"))
	if len(snaps) != 3 || !strings.Contains(strings.Join(snaps, " "), cur) {
		t.Errorf("snapshots %v (current %s), want 3 with the current one", snaps, cur)
	}
	// a failed run's recording is thrown away
	if fs, err = open(true); err != nil {
		t.Fatal(err)
	}
	fetch(t, fs, idxPath)
	fs.discard()
	if left, _ := filepath.Glob(filepath.Join(dir, "staging-*")); len(left) != 0 {
		t.Errorf("discard left %v", left)
	}
}

// A recording that is there but not intact stops the run: no fallback to OpenWrt's server.
func TestFeedRecordingDamagedFails(t *testing.T) {
	var gen atomic.Int32
	up, hits := upstreamFeeds(t, &gen)
	root := t.TempDir()
	fs, err := openFeedStore(root, "24.10.8", "x86-64", "jail", up.URL+"/releases/", up.Client(), false, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	fetch(t, fs, idxPath)
	fetch(t, fs, sigPath)
	if err := fs.commit(io.Discard); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "24.10.8", "x86-64", "jail")
	cur, _ := os.Readlink(filepath.Join(dir, "current"))
	snap := filepath.Join(dir, cur)
	idx := filepath.Join(snap, "releases/24.10.8/targets/x86/64/packages/Packages.gz")
	before := hits.Load()
	broken := func(what, want string) {
		t.Helper()
		if _, err := openFeedStore(root, "24.10.8", "x86-64", "jail", up.URL+"/releases/", up.Client(), false, io.Discard); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v (want %q)", what, err, want)
		}
	}
	os.WriteFile(idx, []byte("changed"), 0o644)
	broken("a changed file", "SHA256SUMS")
	os.WriteFile(idx, []byte("index 0"), 0o644)
	os.WriteFile(filepath.Join(snap, "releases/24.10.8/extra"), []byte("x"), 0o644)
	broken("an extra file", "SHA256SUMS")
	os.Remove(filepath.Join(snap, "releases/24.10.8/extra"))
	link := filepath.Join(dir, "current")
	os.Remove(link)
	os.Symlink(snap, link)
	broken("an absolute link", "absolute")
	os.Remove(link)
	os.Symlink("snap/0000000000000000", link)
	broken("a dangling link", "current")
	os.Remove(link)
	exec.Command("cp", "-R", snap, filepath.Join(dir, "snap", "0123456789abcdef")).Run()
	os.Symlink("snap/0123456789abcdef", link)
	broken("a renamed snapshot", "start of sha256(SHA256SUMS)")
	os.Remove(link)
	os.RemoveAll(filepath.Join(dir, "snap", "0123456789abcdef"))
	os.Symlink(cur, link)
	if _, err := openFeedStore(root, "24.10.8", "x86-64", "jail", up.URL+"/releases/", up.Client(), false, io.Discard); err != nil {
		t.Errorf("the repaired recording: %v", err)
	}
	if hits.Load() != before {
		t.Error("a damaged recording led to a request to OpenWrt's server")
	}
}

// The guest's official feeds go to the harness, and OpenWrt's download servers resolve to
// the guest itself: a request that went elsewhere fails instead of reaching them. Run on
// copies of the feed files of the 24.10 and 25.12 images.
func TestGuestFeedsCmd(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"etc/opkg/distfeeds.conf": "src/gz openwrt_core https://downloads.openwrt.org/releases/24.10.8/targets/x86/64/packages\n" +
			"src/gz openwrt_base https://downloads.openwrt.org/releases/24.10.8/packages/x86_64/base\n",
		"etc/opkg/customfeeds.conf": "# add your custom package feeds here\n#\n# src/gz example_feed_name http://www.example.com/path/to/files\n",
		"etc/apk/repositories.d/distfeeds.list": "https://downloads.openwrt.org/releases/25.12.6/targets/x86/64/packages/packages.adb\n" +
			"https://archive.openwrt.org/releases/25.12.6/packages/x86_64/base/packages.adb\n",
		"etc/hosts": "127.0.0.1 localhost\n",
	}
	for f, c := range files {
		os.MkdirAll(filepath.Join(root, filepath.Dir(f)), 0o755)
		os.WriteFile(filepath.Join(root, f), []byte(c), 0o644)
	}
	cmds := guestFeedsCmdsAt(root, "http://10.0.2.2:1234/owrt")
	// Short lines: the serial console of a guest lost the end of a 760-byte line.
	for _, c := range cmds {
		if n := len(c) + 80; n > 400 {
			t.Errorf("a console line of about %d bytes: %s", n, c)
		}
	}
	run := func() (string, error) {
		var all []byte
		for _, c := range cmds {
			out, err := exec.Command("sh", "-c", c).CombinedOutput()
			all = append(all, out...)
			if err != nil {
				return string(all), err
			}
		}
		return string(all), nil
	}
	for i := 0; i < 2; i++ { // twice: the hosts line goes in once
		if out, err := run(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	got := func(f string) string { b, _ := os.ReadFile(filepath.Join(root, f)); return string(b) }
	if g := got("etc/opkg/distfeeds.conf"); strings.Contains(g, "openwrt.org") || !strings.Contains(g, "http://10.0.2.2:1234/owrt/releases/24.10.8/targets/x86/64/packages") {
		t.Errorf("opkg feeds: %s", g)
	}
	if g := got("etc/apk/repositories.d/distfeeds.list"); strings.Contains(g, "openwrt.org") || strings.Count(g, "http://10.0.2.2:1234/owrt/releases/25.12.6/") != 2 {
		t.Errorf("apk repositories: %s", g)
	}
	if g := got("etc/hosts"); strings.Count(g, "downloads.openwrt.org archive.openwrt.org") != 1 || !strings.Contains(g, "127.0.0.1 downloads.openwrt.org") {
		t.Errorf("hosts: %s", g)
	}
	// a feed of OpenWrt's that the rewrite does not cover fails the step
	os.WriteFile(filepath.Join(root, "etc/opkg/customfeeds.conf"), []byte("src/gz x https://sources.openwrt.org/x\n"), 0o644)
	if out, err := run(); err == nil || !strings.Contains(out, "openwrt.org") {
		t.Errorf("a remaining openwrt.org feed passed: %v %s", err, out)
	}
	if !slices.Equal(guestFeedsCmds("u"), guestFeedsCmdsAt("", "u")) {
		t.Error("guestFeedsCmds is not guestFeedsCmdsAt with the guest's root")
	}
}
