package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

func TestConsoleRunWithLocalShell(t *testing.T) {
	cmd := exec.Command("sh")
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	c := NewConsole(out, in, nil)
	got, code, err := c.Run("echo hello", 5*time.Second)
	if err != nil || got != "hello" || code != 0 {
		t.Fatalf("echo: %q %d %v", got, code, err)
	}
	got, code, err = c.Run("printf 'a\\nb\\n'; false", 5*time.Second)
	if err != nil || got != "a\nb" || code != 1 {
		t.Fatalf("multi-line + false: %q %d %v", got, code, err)
	}
	if _, err := c.WaitFor(regexp.MustCompile(`never-printed`), 200*time.Millisecond); err == nil {
		t.Fatal("WaitFor did not time out")
	}
	if _, _, err := c.Run("sleep 2", 500*time.Millisecond); err == nil {
		t.Fatal("Run did not time out")
	}
}

// echoTerm stands in for a terminal: what is typed is shown again before the
// shell's own output, as on the serial console of a router.
type echoTerm struct {
	in  io.Writer
	out io.Writer
}

func (e echoTerm) Write(p []byte) (int, error) {
	_, _ = e.out.Write(p)
	return e.in.Write(p)
}

func TestConsoleWithEchoAndOddOutput(t *testing.T) {
	pr, pw := io.Pipe()
	cmd := exec.Command("sh")
	in, _ := cmd.StdinPipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	c := NewConsole(pr, echoTerm{in: in, out: pw}, nil)
	// The echo of the command line contains the marker text, but never the markers.
	got, code, err := c.Run("echo __CMT_B1__x", 5*time.Second)
	if err != nil || got != "__CMT_B1__x" || code != 0 {
		t.Fatalf("echo with marker text: %q %d %v", got, code, err)
	}
	// Output without a final newline must not swallow the end marker.
	got, code, err = c.Run("printf abc; exit_code() { return 7; }; exit_code", 5*time.Second)
	if err != nil || got != "abc" || code != 7 {
		t.Fatalf("no trailing newline: %q %d %v", got, code, err)
	}
	// A command that timed out still runs on; its markers do not mix up the next one.
	if _, _, err := c.Run("sleep 1; echo late", 200*time.Millisecond); err == nil {
		t.Fatal("Run did not time out")
	}
	got, code, err = c.Run("echo next", 10*time.Second)
	if err != nil || got != "next" || code != 0 {
		t.Fatalf("after a timeout: %q %d %v", got, code, err)
	}
	if !strings.Contains(c.Tail(100000), "late") {
		t.Error("Tail lost the output of the earlier command")
	}
}

func TestConsoleRefusesWhatTheShellWouldMangle(t *testing.T) {
	c := NewConsole(strings.NewReader(""), io.Discard, nil)
	for _, cmd := range []string{"echo a\necho b", "echo a\rb", "echo\ta", strings.Repeat("x", maxLine)} {
		if _, _, err := c.Run(cmd, time.Second); err == nil {
			t.Errorf("Run accepted %q", cmd)
		}
	}
}

func TestConsoleClosed(t *testing.T) {
	pr, pw := io.Pipe()
	c := NewConsole(pr, io.Discard, nil)
	pw.Close()
	if _, _, err := c.Run("true", 5*time.Second); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("Run on a closed console: %v", err)
	}
	if !c.Closed() {
		t.Error("Closed() is false")
	}
}

func useReleases(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	old, oldArchive := releasesURL, archiveURL
	releasesURL, archiveURL = srv.URL+"/releases/", srv.URL+"/archive/"
	t.Cleanup(func() { releasesURL, archiveURL = old, oldArchive })
	return srv
}

func TestLatestReleaseAndImages(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/":
			w.Write([]byte(`<a href="24.10.0/">24.10.0/</a><a href="24.10.4/">x</a><a href="24.10.10/">x</a>` +
				`<a href="25.12.0-rc1/">x</a><a href="25.12.1/">x</a><a href="23.05.5/">x</a>`))
		case "/releases/24.10.10/targets/malta/le/":
			w.Write([]byte(`<a href="openwrt-24.10.10-malta-le-vmlinux-initramfs.elf">a</a>` +
				`<a href="openwrt-24.10.10-malta-le-vmlinux.elf">b</a><a href="sha256sums">c</a>`))
		default:
			http.NotFound(w, r)
		}
	})
	srv := useReleases(t, mux)

	for series, want := range map[string]string{"24.10": "24.10.10", "25.12": "25.12.1"} {
		got, err := latestRelease(context.Background(), srv.Client(), series)
		if err != nil || got != want {
			t.Errorf("latestRelease(%s) = %q, %v; want %q", series, got, err, want)
		}
	}
	if _, err := latestRelease(context.Background(), srv.Client(), "26.06"); err == nil {
		t.Error("latestRelease found a series that is not there")
	}
	name, err := imageName(context.Background(), srv.Client(), releasesURL, "24.10.10", targets["malta-le"])
	if err != nil || name != "openwrt-24.10.10-malta-le-vmlinux-initramfs.elf" {
		t.Fatalf("imageName = %q, %v", name, err)
	}
	if _, err := imageName(context.Background(), srv.Client(), releasesURL, "24.10.10", targets["x86-64"]); err == nil {
		t.Error("imageName found an image the directory does not list")
	}
}

// imageServer serves one x86 image in the layout of downloads.openwrt.org. The
// gzip file has trailing bytes after the stream, like the real ones, and the
// checksum is the one of the whole file.
func imageServer(t *testing.T, plain []byte, corrupt bool) (*httptest.Server, *atomic.Int32, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write(plain)
	zw.Close()
	buf.WriteString("trailing bytes after the gzip stream")
	gz := buf.Bytes()
	sum := sha256.Sum256(gz)
	if corrupt {
		sum[0] ^= 0xff
	}
	const name = "openwrt-24.10.9-x86-64-generic-ext4-combined.img.gz"
	dir := "/releases/24.10.9/targets/x86/64/"
	var downloads atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc(dir, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case dir:
			fmt.Fprintf(w, `<a href="%s">x</a><a href="openwrt-24.10.9-x86-64-generic-ext4-combined-efi.img.gz">y</a>`, name)
		case dir + "sha256sums":
			fmt.Fprintf(w, "%s *%s\n%s *other\n", hex.EncodeToString(sum[:]), name, strings.Repeat("0", 64))
		case dir + name:
			downloads.Add(1)
			w.Write(gz)
		default:
			http.NotFound(w, r)
		}
	})
	return useReleases(t, mux), &downloads, name
}

// fetchImage (the live lookup, for a release and target that images.lock does not list)
// verifies the download against OpenWrt's sha256sums and keeps it as it is: a disk image is
// unpacked into the run's own work directory (startVM), never into the shared cache. A cached
// file that no longer matches is damage: the run fails instead of fetching it again.
func TestFetchImageVerifiesAndCaches(t *testing.T) {
	plain := bytes.Repeat([]byte("disk image "), 1000)
	srv, downloads, name := imageServer(t, plain, false)
	cache := t.TempDir()
	for i := 0; i < 2; i++ {
		img, _, err := fetchImage(context.Background(), srv.Client(), cache, "24.10.9", targets["x86-64"])
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(img) != name {
			t.Fatalf("image %s is not the download %s", img, name)
		}
	}
	if n := downloads.Load(); n != 1 {
		t.Errorf("the image was downloaded %d times, want 1 (cache)", n)
	}
	if ents, _ := os.ReadDir(filepath.Join(cache, "24.10.9")); len(ents) != 1 {
		t.Errorf("%d files in the cache, want the download only", len(ents))
	}
	if err := os.WriteFile(filepath.Join(cache, "24.10.9", name), []byte("damaged"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := fetchImage(context.Background(), srv.Client(), cache, "24.10.9", targets["x86-64"]); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("a damaged cached image: %v", err)
	}
	if n := downloads.Load(); n != 1 {
		t.Errorf("after damage: %d downloads, want 1 (no fallback)", n)
	}
}

func TestFetchImageRejectsWrongChecksum(t *testing.T) {
	srv, _, _ := imageServer(t, []byte("disk"), true)
	cache := t.TempDir()
	if _, _, err := fetchImage(context.Background(), srv.Client(), cache, "24.10.9", targets["x86-64"]); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("fetchImage with a wrong checksum: %v", err)
	}
	if ents, _ := os.ReadDir(filepath.Join(cache, "24.10.9")); len(ents) != 0 {
		t.Errorf("%d files were left behind (first: %s)", len(ents), ents[0].Name())
	}
}

func TestTargetsCoverMainArches(t *testing.T) {
	want := map[proto.Arch]bool{proto.ArchAMD64: false, proto.ArchARM64: false, proto.ArchARMv7: false,
		proto.ArchMIPS: false, proto.ArchMIPSLE: false}
	for name, tg := range targets {
		if !tg.Arch.Valid() {
			t.Errorf("%s: invalid arch %q", name, tg.Arch)
		}
		want[tg.Arch] = true
		if len(tg.Args("/img")) == 0 || tg.QEMU == "" {
			t.Errorf("%s: no qemu command", name)
		}
		args := strings.Join(tg.Args("/img"), " ")
		if !strings.Contains(args, "-accel tcg") || strings.Contains(args, "kvm") || !strings.Contains(args, "-nic user") ||
			!strings.Contains(args, "/img") {
			t.Errorf("%s: unexpected qemu arguments: %s", name, args)
		}
	}
	for a, seen := range want {
		if !seen {
			t.Errorf("no QEMU target for main arch %s", a)
		}
	}
	if feedFormat("24.10") != "ipk" || feedFormat("25.12") != "apk" {
		t.Fatal("feedFormat wrong")
	}
}

func TestFeedOverlay(t *testing.T) {
	dir := t.TempDir()
	feed := filepath.Join(dir, "ipk", "mipsle_softfloat")
	if err := os.MkdirAll(filepath.Join(feed, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"Packages": "p", "Packages.sig": "s", "cloudme-test-agent_0.2.0-1_all.ipk": "ipk"} {
		if err := os.WriteFile(filepath.Join(feed, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := feedOverlay(dir, "ipk", proto.ArchMIPSLE)
	if err != nil || len(got) != 3 || string(got["openwrt/ipk/mipsle_softfloat/Packages"]) != "p" ||
		string(got["openwrt/ipk/mipsle_softfloat/cloudme-test-agent_0.2.0-1_all.ipk"]) != "ipk" {
		t.Fatalf("feedOverlay = %v, %v", got, err)
	}
	if _, err := feedOverlay(dir, "apk", proto.ArchMIPSLE); err == nil || !strings.Contains(err.Error(), "make openwrt-feeds") {
		t.Errorf("a missing feed: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "apk", "amd64"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := feedOverlay(dir, "apk", proto.ArchAMD64); err == nil {
		t.Error("an empty feed directory is not a feed")
	}
}

func TestCheckProcStatus(t *testing.T) {
	good := "Uid:\t377\t377\t377\t377\nNoNewPrivs:\t1\nCapInh:\t0000000000002000\nCapPrm:\t0000000000002000\n" +
		"CapEff:\t0000000000002000\nCapBnd:\t0000000000002000\nCapAmb:\t0000000000002000\nNSpid:\t1234\t1\nPPid:\t1233\n" +
		"parent: /sbin/ujail -t 5 -n cloudme-test -r /etc/ssl/certs -- /usr/bin/cloudme-test-agent run --platform openwrt \n" +
		"cmd: /usr/bin/cloudme-test-agent run --platform openwrt --log-file /tmp/cloudme-test/agent.log \n" +
		"exe: /usr/bin/cloudme-test-agent"
	if err := checkProcStatus(good, "/usr/bin/cloudme-test-agent"); err != nil {
		t.Fatalf("a good process was refused: %v", err)
	}
	for what, c := range map[string]struct{ from, to, program string }{
		"root":           {"Uid:\t377\t377\t377\t377", "Uid:\t0\t0\t0\t0", ""},
		"one id is root": {"Uid:\t377\t377\t377\t377", "Uid:\t377\t377\t0\t377", ""},
		"more caps":      {"CapEff:\t0000000000002000", "CapEff:\t0000000000003000", ""},
		"all caps":       {"CapPrm:\t0000000000002000", "CapPrm:\t000001ffffffffff", ""},
		"other cap":      {"CapEff:\t0000000000002000", "CapEff:\t0000000000000400", ""},
		"no caps":        {"CapEff:\t0000000000002000", "CapEff:\t0000000000000000", ""},
		"new privs":      {"NoNewPrivs:\t1", "NoNewPrivs:\t0", ""},
		"no jail":        {"/sbin/ujail", "/sbin/procd", ""},
		"wrong program":  {"", "", "/tmp/cloudme-test-pkg/cloudme-test-agent"},
	} {
		out := strings.Replace(good, c.from, c.to, 1)
		program := c.program
		if program == "" {
			program = "/usr/bin/cloudme-test-agent"
		}
		if err := checkProcStatus(out, program); err == nil {
			t.Errorf("%s was accepted", what)
		}
	}
}

func TestJailHintNamesTheDirectories(t *testing.T) {
	for _, want := range []string{"/tmp/cloudme-test/bin", "/tmp/cloudme-test-pkg", "exec"} {
		if !strings.Contains(jailHint, want) {
			t.Errorf("jailHint does not mention %s: %s", want, jailHint)
		}
	}
}

// localConsole is a console on a local shell, with the shell's own functions
// standing in for the guest's commands.
func localConsole(t *testing.T) *Console {
	t.Helper()
	cmd := exec.Command("sh")
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return NewConsole(out, in, nil)
}

func localScenario(t *testing.T, format string) *scenario {
	return &scenario{vm: &VM{Con: localConsole(t)}, format: format, o: options{t1: "v0.1.0", t2: "v0.2.0"}}
}

// A wait that gives up must not end the console's shell: the rest of the run needs it.
func TestWaitGoneGivingUpKeepsTheShell(t *testing.T) {
	s := localScenario(t, "ipk")
	if _, err := s.sh("agent_pid() { echo 123; return 0; }", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := s.waitGone(time.Second); err == nil {
		t.Fatal("waitGone returned although the agent is still there")
	}
	if out, err := s.sh("echo still-here", 5*time.Second); err != nil || out != "still-here" {
		t.Fatalf("the shell is gone after waitGone gave up: %q %v", out, err)
	}
	if _, err := s.sh("agent_pid() { return 1; }", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := s.waitGone(time.Second); err != nil {
		t.Fatalf("waitGone with no agent: %v", err)
	}
}

func TestWaitShell(t *testing.T) {
	// A guest that died after its banner: the console ends and the wait stops at once.
	pr, pw := io.Pipe()
	c := NewConsole(pr, io.Discard, nil)
	go func() { time.Sleep(100 * time.Millisecond); pw.Close() }()
	began := time.Now()
	err := waitShell(c, time.Minute, time.Second)
	if err == nil || !strings.Contains(err.Error(), "ended") {
		t.Fatalf("waitShell on a console that ends: %v", err)
	}
	if d := time.Since(began); d > 5*time.Second {
		t.Errorf("waitShell took %s on a console that had ended", d)
	}
	// A console that stays silent: gives up after the limit.
	pr2, pw2 := io.Pipe()
	defer pw2.Close()
	if err := waitShell(NewConsole(pr2, io.Discard, nil), 1500*time.Millisecond, 300*time.Millisecond); err == nil ||
		!strings.Contains(err.Error(), "never answered") {
		t.Fatalf("waitShell on a silent console: %v", err)
	}
	// And a shell that answers is found.
	if err := waitShell(localConsole(t), time.Minute, 5*time.Second); err != nil {
		t.Fatalf("waitShell on a shell: %v", err)
	}
}

func TestConsoleInterrupt(t *testing.T) {
	var sent bytes.Buffer
	c := NewConsole(strings.NewReader(""), &sent, nil)
	if err := c.Interrupt(); err != nil {
		t.Fatal(err)
	}
	if sent.String() != "\x03\n" {
		t.Errorf("Interrupt sent %q, want Ctrl-C and a newline", sent.String())
	}
}

// What a guest prints right before QEMU exits must reach the console, however fast
// Wait returns.
func TestLaunchKeepsTheLastOutput(t *testing.T) {
	for i := 0; i < 20; i++ {
		v, err := launch(exec.Command("sh", "-c", "head -c 300000 /dev/zero | tr '\\0' x; echo; echo THE-LAST-WORDS"), io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		<-v.done // the process is gone and Wait has returned
		if _, err := v.Con.WaitFor(regexp.MustCompile(`THE-LAST-WORDS`), 10*time.Second); err != nil {
			t.Fatalf("round %d: the last output was lost: %v", i, err)
		}
		v.Stop()
		if !v.Con.Closed() {
			t.Errorf("round %d: the console did not see the end of the stream", i)
		}
	}
}

// The feed key of an opkg install is named by the id the installer recorded; apk
// has one fixed name.
func TestFeedKey(t *testing.T) {
	s := localScenario(t, "ipk")
	if _, err := s.sh("cat() { echo 0123456789abcdef; }", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if got, err := s.feedKey(); err != nil || got != "/etc/opkg/keys/0123456789abcdef" {
		t.Fatalf("feedKey = %q, %v", got, err)
	}
	for _, bad := range []string{"", "../../etc/shadow", "0123456789ABCDEF", "0123456789abcde"} {
		if _, err := s.sh("cat() { echo '"+bad+"'; }", 5*time.Second); err != nil {
			t.Fatal(err)
		}
		if got, err := s.feedKey(); err == nil {
			t.Errorf("feedKey accepted the key id %q: %q", bad, got)
		}
	}
	a := localScenario(t, "apk")
	if got, err := a.feedKey(); err != nil || got != "/etc/apk/keys/cloudme-test-apk.pem" {
		t.Fatalf("feedKey (apk) = %q, %v", got, err)
	}
}

// Only a failed download after the mark counts, not an older one.
func TestFailedDownloadAfterMark(t *testing.T) {
	s := localScenario(t, "ipk")
	older := "logread() { printf '%s\\n' 'daemon.err cloudme-test: download of http://x failed' 'user.notice cmt-harness: cmt-harness-mark-7'; }"
	newer := "logread() { printf '%s\\n' 'user.notice cmt-harness: cmt-harness-mark-7' 'daemon.err cloudme-test: download of http://x failed'; }"
	other := "logread() { printf '%s\\n' 'user.notice cmt-harness: cmt-harness-mark-7' 'daemon.err other: download of http://x failed'; }"
	for what, c := range map[string]struct {
		fn   string
		want bool
	}{"before the mark": {older, false}, "after the mark": {newer, true}, "another program": {other, false}} {
		if _, err := s.sh(c.fn, 5*time.Second); err != nil {
			t.Fatal(err)
		}
		_, code, err := s.vm.Con.Run(failedDownloadAfter("cmt-harness-mark-7"), 5*time.Second)
		if err != nil || (code == 0) != c.want {
			t.Errorf("%s: exit %d (%v), want success %v", what, code, err, c.want)
		}
	}
}

func TestPkgAt(t *testing.T) {
	ipk := &scenario{format: "ipk"}
	apk := &scenario{format: "apk"}
	if got := ipk.pkgAt("cloudme-test-agent-tmp", "v0.1.0"); !strings.Contains(got, "'cloudme-test-agent-tmp - 0.1.0-1'") {
		t.Errorf("ipk condition: %s", got)
	}
	if got := apk.pkgAt("cloudme-test-agent-tmp", "v0.2.0"); !strings.Contains(got, "'^cloudme-test-agent-tmp-0.2.0-r1 '") {
		t.Errorf("apk condition: %s", got)
	}
}

// The packages of the first version can be served again after those of the upgrade
// version replaced them: a file that both feeds have ends up with the content of the
// one served last.
func TestPutFeedPutsTheFeedBack(t *testing.T) {
	mk := func(content string) string {
		dir := t.TempDir()
		feed := filepath.Join(dir, "ipk", "amd64")
		if err := os.MkdirAll(feed, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{"Packages", "Packages.sig"} {
			if err := os.WriteFile(filepath.Join(feed, f), []byte(content+f), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	t1, t2 := mk("one-"), mk("two-")
	served := map[string][]byte{}
	put := func(name string, data []byte) { served[name] = data }
	if err := putFeed(put, t2, "ipk", proto.ArchAMD64); err != nil {
		t.Fatal(err)
	}
	if string(served["openwrt/ipk/amd64/Packages"]) != "two-Packages" {
		t.Fatalf("the feed of the upgrade version is not served: %v", served)
	}
	if err := putFeed(put, t1, "ipk", proto.ArchAMD64); err != nil {
		t.Fatal(err)
	}
	if string(served["openwrt/ipk/amd64/Packages"]) != "one-Packages" || string(served["openwrt/ipk/amd64/Packages.sig"]) != "one-Packages.sig" {
		t.Fatalf("the feed of the first version is not served again: %v", served)
	}
	if err := putFeed(put, t1, "apk", proto.ArchAMD64); err == nil {
		t.Error("a feed that is not there was accepted")
	}
}

// SIGINT/SIGTERM must end a lookup or a download that is in progress.
func TestHTTPCallsEndWithTheContext(t *testing.T) {
	block := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".img.gz") {
			w.Write([]byte("partial"))
			w.(http.Flusher).Flush()
		}
		select {
		case <-block:
		case <-r.Context().Done():
		}
		switch {
		case r.URL.Path == "/releases/":
			w.Write([]byte(`<a href="24.10.9/">x</a>`))
		case strings.HasSuffix(r.URL.Path, "/"):
			w.Write([]byte(`<a href="openwrt-24.10.9-x86-64-generic-ext4-combined.img.gz">x</a>`))
		case strings.HasSuffix(r.URL.Path, "sha256sums"):
			w.Write([]byte(strings.Repeat("0", 64) + " *openwrt-24.10.9-x86-64-generic-ext4-combined.img.gz\n"))
		}
	})
	srv := useReleases(t, mux)
	defer close(block)

	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(200 * time.Millisecond); cancel() }()
	began := time.Now()
	if _, err := latestRelease(ctx, srv.Client(), "24.10"); err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("latestRelease after cancel: %v", err)
	}
	if time.Since(began) > 5*time.Second {
		t.Error("latestRelease did not stop with the context")
	}

	// The same for a download in progress; nothing is left behind.
	cache := t.TempDir()
	ctx2, cancel2 := context.WithCancel(context.Background())
	go func() { time.Sleep(300 * time.Millisecond); cancel2() }()
	began = time.Now()
	if _, err := download(ctx2, srv.Client(), srv.URL+"/releases/24.10.9/targets/x86/64/openwrt-24.10.9-x86-64-generic-ext4-combined.img.gz",
		filepath.Join(cache, "image.img.gz")); err == nil {
		t.Fatal("download after cancel returned no error")
	}
	if time.Since(began) > 5*time.Second {
		t.Error("download did not stop with the context")
	}
	if ents, _ := os.ReadDir(cache); len(ents) != 0 {
		t.Errorf("an interrupted download left %d files behind", len(ents))
	}
}

// Downloads and unpacked images get names of their own, so that runs sharing a cache
// never write to the same file, and nothing stays behind.
func TestDownloadUsesOwnNames(t *testing.T) {
	srv, _, name := imageServer(t, []byte("disk"), false)
	cache := t.TempDir()
	path := filepath.Join(cache, name)
	a, err := download(context.Background(), srv.Client(), srv.URL+"/releases/24.10.9/targets/x86/64/"+name, path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := download(context.Background(), srv.Client(), srv.URL+"/releases/24.10.9/targets/x86/64/"+name, path)
	if err != nil {
		t.Fatal(err)
	}
	if a == b || a == path || b == path || a == path+".dl" || a == path+".part" {
		t.Errorf("fixed or shared download names: %s %s", a, b)
	}
	if fi, err := os.Stat(a); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("download file: %v %v", fi, err)
	}
	if _, err := download(context.Background(), srv.Client(), srv.URL+"/releases/24.10.9/targets/x86/64/nothing", path); err == nil {
		t.Error("a 404 was accepted")
	}
	if ents, _ := os.ReadDir(cache); len(ents) != 2 {
		t.Errorf("%d files in the cache, want the two downloads", len(ents))
	}
}

func TestParseInstall(t *testing.T) {
	good := "1.50 cloudme-test: adding the amd64 feed (opkg)\n" +
		"20.25 cloudme-test: installed (cloudme-test-agent), waiting for the agent to connect...\n" +
		"41.75 cloudme-test: connected as node nOwrtF1\n42.00 rc=0\n"
	r, err := parseInstall(good)
	if err != nil || r.Node != "nOwrtF1" || r.Started != 20.25 || r.Connected != 41.75 || r.RC != 0 {
		t.Fatalf("parseInstall = %+v, %v", r, err)
	}
	for what, out := range map[string]string{
		"no exit code":               "20.25 cloudme-test: installed (x), waiting for the agent to connect...\n41.75 cloudme-test: connected as node n\n",
		"failed":                     "3.00 cloudme-test: the install token was rejected\n3.10 rc=1\n",
		"no connection":              "20.25 cloudme-test: installed (x), waiting for the agent to connect...\n900.00 rc=0\n",
		"connected before the start": "5.00 cloudme-test: connected as node n\n20.25 cloudme-test: installed (x), waiting for the agent to connect...\n21.00 rc=0\n",
		"nothing":                    "",
	} {
		if _, err := parseInstall(out); err == nil {
			t.Errorf("%s: parseInstall accepted the output", what)
		}
	}
}

// The command line must fit the guest's line editor, and the loop that stamps the
// uptime must keep the installer's exit code and every line, as ash runs it.
func TestInstallCmdAndStamps(t *testing.T) {
	// the center URL comes from the fake center; any URL of that shape will do
	s := &scenario{o: options{t1: "v0.1.0"}, filesURL: "http://10.0.2.2:45678"}
	cmd := s.installCmdWith("tokF", "flash", "https://10.0.2.2:45679")
	if len(cmd) > maxLine-200 {
		t.Errorf("the install command is %d bytes long; the console takes %d", len(cmd), maxLine)
	}
	for _, want := range []string{"--set upgrade_health_sec=30", "--set clock_wait_sec=5", "CMT_INSTALL_WAIT_SEC=900"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("install command lacks %s: %s", want, cmd)
		}
	}
	s.o.measureClock = true
	s.tg.HealthSec = 120
	cmd = s.installCmdWith("tokF", "flash", "https://10.0.2.2:45679")
	if strings.Contains(cmd, "clock_wait_sec") || !strings.Contains(cmd, "upgrade_health_sec=120") {
		t.Errorf("measuring the clock wait or a slow target changes the settings: %s", cmd)
	}
	s.o.healthSec = 200
	if got := s.healthSec(); got != 200 {
		t.Errorf("-health-sec did not win: %d", got)
	}

	c := localConsole(t)
	out, code, err := c.Run("( echo first; echo 'second line'; echo rc=3 ) 2>&1 | "+stampLoop, 10*time.Second)
	if err != nil || code != 0 {
		t.Fatal(out, code, err)
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 3 || !regexp.MustCompile(`^\d+\.\d+ first$`).MatchString(lines[0]) || !strings.HasSuffix(lines[1], " second line") || !strings.HasSuffix(lines[2], " rc=3") {
		t.Fatalf("stamped output: %q", out)
	}
	if _, err := parseInstall(out); err == nil || !strings.Contains(err.Error(), "exit 3") {
		t.Errorf("the exit code is not carried through: %v", err)
	}
}

// The wait for the firewall reload ends at once (plus the margin) when its line is there
// after the mark, and after the limit when it never comes or came before the mark.
func TestSettleCmd(t *testing.T) {
	s := localScenario(t, "ipk")
	reload := "daemon.notice firewall: Reloading firewall due to ifup of lan (br-lan)"
	run := func(log string, wait, margin int) time.Duration {
		t.Helper()
		if _, err := s.sh("logread() { printf '%s\\n' "+log+"; }", 5*time.Second); err != nil {
			t.Fatal(err)
		}
		began := time.Now()
		if _, err := s.sh(settleCmd("net-mark", wait, margin), 30*time.Second); err != nil {
			t.Fatal(err)
		}
		return time.Since(began)
	}
	if d := run("'"+reload+"' 'user.notice cmt-harness: net-mark' 'daemon.notice firewall: Reloading firewall due to ifup of lan (br-lan)'", 10, 1); d < time.Second || d > 5*time.Second {
		t.Errorf("reload line after the mark: took %s, want about the margin (1 s)", d)
	}
	if d := run("'user.notice cmt-harness: net-mark' 'nothing about it'", 2, 1); d < 3*time.Second || d > 8*time.Second {
		t.Errorf("no reload line: took %s, want the wait plus the margin (3 s)", d)
	}
	// The boot's own reload is before the mark and does not count.
	if d := run("'"+reload+"' 'user.notice cmt-harness: net-mark'", 2, 1); d < 3*time.Second || d > 8*time.Second {
		t.Errorf("reload line before the mark: took %s, want the wait plus the margin (3 s)", d)
	}
}

// A release that downloads.openwrt.org no longer serves (it answers 503 for the old series)
// comes from archive.openwrt.org: the listing, the checksums and the image; fetchImage says
// so, and the feed recorder fetches the guest's feeds from there.
func TestOldReleasesComeFromTheArchive(t *testing.T) {
	plain := []byte("old disk image")
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write(plain)
	zw.Close()
	gz := buf.Bytes()
	sum := sha256.Sum256(gz)
	const name = "openwrt-21.02.7-x86-64-generic-ext4-combined.img.gz"
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases/" {
			w.Write([]byte(`<a href="24.10.4/">x</a>`))
			return
		}
		http.Error(w, "gone", http.StatusServiceUnavailable)
	})
	dir := "/archive/21.02.7/targets/x86/64/"
	mux.HandleFunc("/archive/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/archive/":
			w.Write([]byte(`<a href="21.02.6/">x</a><a href="21.02.7/">x</a>`))
		case dir:
			fmt.Fprintf(w, `<a href="%s">x</a>`, name)
		case dir + "sha256sums":
			fmt.Fprintf(w, "%s *%s\n", hex.EncodeToString(sum[:]), name)
		case dir + name:
			w.Write(gz)
		default:
			http.NotFound(w, r)
		}
	})
	srv := useReleases(t, mux)
	rel, err := latestRelease(context.Background(), srv.Client(), "21.02")
	if err != nil || rel != "21.02.7" {
		t.Fatalf("latestRelease(21.02) = %q, %v", rel, err)
	}
	img, mirror, err := fetchImage(context.Background(), srv.Client(), t.TempDir(), rel, targets["x86-64"])
	if err != nil {
		t.Fatal(err)
	}
	if mirror != archiveURL {
		t.Errorf("mirror %s, want the archive %s", mirror, archiveURL)
	}
	if got, _ := os.ReadFile(img); !bytes.Equal(got, gz) {
		t.Errorf("image %s is not the download", img)
	}
	_ = plain
	if _, _, err := fetchImage(context.Background(), srv.Client(), t.TempDir(), "21.02.5", targets["x86-64"]); err == nil {
		t.Error("fetchImage found a release that neither mirror has")
	}
}

// -jail-check runs the installs and the jail checks only.
func TestJailCheckSteps(t *testing.T) {
	s := &scenario{o: options{jailCheck: true}}
	var names []string
	for _, st := range s.steps() {
		names = append(names, st.name)
	}
	want := []string{"network", "flash install", "jail and capabilities", "task", "stop, start, restart", "uninstall", "tmp install", "final uninstall"}
	if !slices.Equal(names, want) {
		t.Errorf("steps %q, want %q", names, want)
	}
}

// The clock in a saved guest is found by its section's name and moved; a state that has none, or
// two, is refused.
func TestMoveClock(t *testing.T) {
	head := "\x05timer\x00\x00\x00\x00\x00\x00\x00\x02"
	state := []byte("ram...cpu_ticks" + head + strings.Repeat("t", 16) + "\x00\x00\x00\x00\x3b\x9a\xca\x00" + "more")
	if err := moveClock(state, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if want := "ram...cpu_ticks" + head + strings.Repeat("t", 16) + "\x00\x00\x00\x00\xb2\xd0\x5e\x00" + "more"; string(state) != want { // 1 s, then 3 s
		t.Errorf("moved to %x", state)
	}
	for what, s := range map[string]string{"none": "timer", "cut off": head + "12345", "two": string(state) + string(state)} {
		if err := moveClock([]byte(s), time.Second); err == nil {
			t.Errorf("%s: no error", what)
		}
	}
}
