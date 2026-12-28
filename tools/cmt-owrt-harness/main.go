// Command cmt-owrt-harness boots an official OpenWrt image in QEMU (TCG only, no
// KVM) and tests the agent packages through the serial console against an
// in-process fake center. Test tool; not part of any release.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"go.cloud.me/test-agent/internal/fakectl"
	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
)

type options struct {
	series, release, target, dist, cache, work, logPath string
	feedCache                                           string
	rerecord, printLock                                 bool
	t1, t2, t3                                          string
	feedUp                                              string
	probe                                               string
	execDir                                             string
	measureClock                                        bool
	jailCheck                                           bool
	oldUptime                                           bool
	healthSec                                           int
}

func main() {
	var o options
	flag.StringVar(&o.series, "series", "24.10", "OpenWrt release series: 21.02 to 24.10 (ipk) or 25.12 (apk)")
	flag.StringVar(&o.release, "release", "", "this release of the series (e.g. 21.02.4) instead of the one images.lock pins (a release the lock lacks is looked up live, with a warning)")
	flag.StringVar(&o.target, "target", "x86-64", "malta-be | malta-le | armsr-armv7, armsr-armv8 (23.05 and later) | armvirt-32, armvirt-64 (21.02, 22.03) | x86-64")
	flag.StringVar(&o.dist, "dist", "/src/dist", "dist directory with dl/ and test-keys/ (CMT_SCHEMA_DIR must be set)")
	flag.StringVar(&o.cache, "cache", "/cache/openwrt-images", "image cache directory (images.lock pins the release of a series and the sha256 of its images)")
	flag.StringVar(&o.feedCache, "feed-cache", "/cache/openwrt-feeds", "recordings of the guest's OpenWrt feeds (replayed; recorded when there is none)")
	flag.BoolVar(&o.rerecord, "rerecord", false, "record the guest's OpenWrt feeds again (through OpenWrt's servers) and keep the new recording once the run passed")
	flag.BoolVar(&o.printLock, "print-lock", false, "print the images.lock line of -series (its newest release, or -release) and -target, looked up on OpenWrt's servers, and exit")
	flag.StringVar(&o.work, "work", "", "work directory (default: a new temp dir)")
	flag.StringVar(&o.logPath, "log", "", "write the serial console here")
	flag.StringVar(&o.t1, "t1", "v0.1.0", "installed version")
	flag.StringVar(&o.t2, "t2", "v0.2.0", "upgrade version")
	flag.StringVar(&o.t3, "t3", "v0.3.0", "version the fake center rejects (automatic rollback)")
	flag.StringVar(&o.feedUp, "feed-up", "", "feeds (ipk/<arch>, apk/<arch>) whose packages have the upgrade version (default: <dist>/build/feeds-up)")
	flag.StringVar(&o.probe, "probe", "", "debugging: boot, bring the network up and run the commands of this file (one per line), then power off")
	flag.StringVar(&o.execDir, "exec-dir", "", "with -probe: serve this directory (programs built for the target) at @FILES@/exec/, "+
		"boot, bring the network up and run the commands; any command that exits non-zero fails the run. No packages, no dist needed")
	flag.BoolVar(&o.measureClock, "measure-clock-wait", false, "install without a clock wait override, print how long the service took to connect (clock wait: N s), then uninstall")
	flag.BoolVar(&o.jailCheck, "jail-check", false, "only install both variants with the installer and check that procd's ujail runs the agent (and one task), then uninstall")
	flag.BoolVar(&o.oldUptime, "old-uptime", false, "install, then move the guest's uptime past 24.86 and 49.71 days: what the agent, the init script and the installer do while the ujail of 21.02 waits, and that newer releases go on (ARM targets; a run by hand)")
	flag.IntVar(&o.healthSec, "health-sec", 0, "upgrade_health_sec the guest runs with (default: the target's, 30 s unless it needs more)")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, o); err != nil {
		fmt.Fprintln(os.Stderr, "owrt-harness: FAIL:", err)
		os.Exit(1)
	}
	fmt.Printf("owrt-harness: OK (%s %s)\n", o.series, o.target)
}

func loadKey(path string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("invalid key in %s", path)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func run(ctx context.Context, o options) error {
	tg, ok := targets[o.target]
	if !ok {
		return fmt.Errorf("unknown target %q", o.target)
	}
	if o.printLock {
		line, err := lockLine(ctx, newHTTPClient(), o.series, o.release, o.target)
		if err != nil {
			return err
		}
		fmt.Println(line)
		os.Exit(0)
	}
	if offline() {
		fmt.Println("owrt-harness: CMT_OWRT_OFFLINE=1: the image and the guest's OpenWrt feeds come from the caches only, never from OpenWrt's servers")
	}
	if o.execDir != "" {
		return runExec(ctx, o, tg)
	}
	if o.oldUptime && !virtRe.MatchString(o.target) {
		return fmt.Errorf("-old-uptime runs on the ARM targets, not on %s", o.target)
	}
	format := feedFormat(o.series)
	feed := filepath.Join(o.dist, "dl", "openwrt", format, string(tg.Arch))
	if _, err := os.Stat(feed); err != nil {
		return fmt.Errorf("no %s feed for %s (run make openwrt-feeds): %w", format, tg.Arch, err)
	}
	if o.feedUp == "" {
		o.feedUp = filepath.Join(o.dist, "build", "feeds-up")
	}
	if _, err := feedOverlay(o.feedUp, format, tg.Arch); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(o.dist, "dl", "openwrt", "install.sh")); err != nil {
		return fmt.Errorf("no dl/openwrt/install.sh (run make openwrt-installer-check): %w", err)
	}
	if _, err := os.Stat(filepath.Join(o.dist, "dl", "agent", "stable.txt")); err != nil {
		return fmt.Errorf("no dl/agent/stable.txt (run make build): %w", err)
	}
	if dir := os.Getenv("CMT_SCHEMA_DIR"); dir == "" {
		return fmt.Errorf("set CMT_SCHEMA_DIR to agent/proto/schema (the fake center checks every frame against it)")
	} else if _, err := os.Stat(filepath.Join(dir, "frame.json")); err != nil {
		return fmt.Errorf("CMT_SCHEMA_DIR: %w", err)
	}
	key, err := loadKey(filepath.Join(o.dist, "test-keys", "release.key"))
	if err != nil {
		return err
	}
	if o.work == "" {
		if o.work, err = os.MkdirTemp("", "owrt-"+o.target+"-"); err != nil {
			return err
		}
		defer os.RemoveAll(o.work)
	}
	var log io.Writer = io.Discard
	if o.logPath != "" {
		f, err := os.Create(o.logPath)
		if err != nil {
			return err
		}
		defer f.Close()
		log = f
	}

	hc := newHTTPClient()
	lock, err := parseImageLock(imageLockText)
	if err != nil {
		return err
	}
	im, err := resolveImage(ctx, hc, lock, o.cache, o.series, o.release, o.target, os.Stdout)
	if err != nil {
		return err
	}
	fmt.Println(im)
	img, mirror, release := im.Path, im.Base, im.Release
	// The guest's official feeds: replayed from the recording of this scenario, or recorded
	// through OpenWrt's server when there is none (-probe changes nothing: no recording).
	var feeds *feedStore
	if o.probe == "" {
		kind := "scenario"
		switch {
		case o.jailCheck, o.oldUptime: // the same packages
			kind = "jail"
		case o.measureClock:
			kind = "clock"
		}
		if feeds, err = openFeedStore(o.feedCache, release, o.target, kind, mirror, hc, o.rerecord, os.Stdout); err != nil {
			return err
		}
		defer feeds.discard()
	}

	// The guest reaches the container's 127.0.0.1 as 10.0.2.2 (QEMU user networking).
	c, err := fakegw.New(fakegw.Options{Addr: "127.0.0.1:0", PublicHost: hostAddr, Gateways: []string{"hk"},
		Tokens: map[string]string{"tokF": "nOwrtF1", "tokT": "nOwrtT1"},
		DLDir:  filepath.Join(o.dist, "dl"), Config: proto.NodeConfig{HeartbeatSec: 2}})
	if err != nil {
		return err
	}
	defer c.Close()
	// The fallback is served by the listed gateway hk (as agent.cloud.me is by
	// a listed gateway in production), whose own paths stay down: every session
	// goes through the fallback, and the agent signs its challenge only because
	// the nonce names a gateway of its list (session Fallback=true).
	if err := c.Gateway("hk").SetDown(true); err != nil {
		return err
	}
	c.SetFallbackGateway("hk")
	kctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// fakectl drains every session's frames, so a long run never fills fakegw's queue.
	k := fakectl.New(c, key, filepath.Join(o.dist, "dl"))
	go k.Run(kctx)
	if err := k.PublishManifests(); err != nil {
		return err
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	files := http.NewServeMux()
	files.HandleFunc("/openwrt-install.sh", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, filepath.Join(o.dist, "dl", "openwrt", "install.sh"))
	})
	files.HandleFunc("/ca.pem", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(c.CAPEM) })
	if feeds != nil {
		files.Handle("/owrt/", http.StripPrefix("/owrt", feeds))
	}
	fsrv := &http.Server{Handler: files, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = fsrv.Serve(ln) }()
	defer fsrv.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())

	var more []string
	if o.oldUptime {
		more = qmpArgs(o.work)
	}
	vm, err := startVM(tg, img, o.work, log, more...)
	if err != nil {
		return err
	}
	s := &scenario{o: o, tg: tg, vm: vm, c: c, k: k, filesURL: "http://" + net.JoinHostPort(hostAddr, port), format: format, feedUp: o.feedUp,
		feedFirst: filepath.Join(o.dist, "dl", "openwrt")}
	defer func() { s.vm.Stop() }()
	go func() { // SIGINT or SIGTERM: the console closes and the running step fails
		<-ctx.Done()
		s.vm.Kill()
	}()
	if feeds != nil {
		s.feedsURL = s.filesURL + "/owrt"
	}
	if o.probe != "" {
		return s.runProbe(o.probe)
	}
	if err := s.run(); err != nil {
		if m := feeds.missed(); len(m) > 0 {
			err = fmt.Errorf("%w\nthe recording of OpenWrt's feeds lacks what the guest asked for: %s (record it again: -rerecord, without CMT_OWRT_OFFLINE)",
				err, strings.Join(m, ", "))
		}
		return err
	}
	if m := feeds.missed(); len(m) > 0 {
		fmt.Printf("owrt-harness: note: the guest asked for files the recording lacks and went on without them: %s\n", strings.Join(m, ", "))
	}
	if err := feeds.commit(os.Stdout); err != nil {
		return fmt.Errorf("keeping the recording of OpenWrt's feeds: %w", err)
	}
	return nil
}
