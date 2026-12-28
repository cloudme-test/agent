// Command cloudme-test-agent is the Cloud.me Test measurement agent.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"go.cloud.me/test-agent/keys"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/limits"
	"go.cloud.me/test-agent/runtime/logfile"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/settings"
	"go.cloud.me/test-agent/runtime/single"
	"go.cloud.me/test-agent/runtime/sysinfo"
	"go.cloud.me/test-agent/runtime/upgrade"
	"go.cloud.me/test-agent/version"
)

// Exit codes. Process managers restart the agent after any exit; 75 is the
// agent asking for it (after an upgrade or a rollback). A usage error is a
// configuration error and exits 78 too: there is no other code for it.
const (
	exitOK      = 0
	exitError   = 1
	exitNotConn = 3  // status: the agent is not connected
	exitNoState = 4  // status: there is no status file
	exitRestart = 75 // run: restart requested
	exitConfig  = 78 // run, status: bad configuration, flag or subcommand

	// netinfo (v1.5, phones)
	exitNoNetwork  = 3 // no default network
	exitUnreadable = 4 // Android's answer cannot be read, or a build without Android support
)

// errSignalsRefused: keepNetRawAcrossExec could only keep CAP_NET_RAW for the next program,
// not make it effective in every thread of this one (Linux; see signalsReachThreads).
var errSignalsRefused = errors.New("the kernel refuses signals between this process's threads (an AppArmor profile with no_new_privs?)")

func main() { os.Exit(realMain(os.Args, os.Getenv, os.Stdout, os.Stderr)) }

func usage(w io.Writer) {
	fmt.Fprintln(w, `usage:
  cloudme-test-agent run [--platform P] [--config-dir D] [--state-dir D] [--run-dir D] [--bin-dir D]
                         [--config FILE] [--log-file FILE] [--pin-file FILE]
  cloudme-test-agent status [--platform P] [--run-dir D]
  cloudme-test-agent version | --version
  cloudme-test-agent licenses          (LICENSE, NOTICE and the third-party notices)
  cloudme-test-agent netinfo           (Android: the phone's default network, for the Magisk module)

exit codes:
  run      0 stopped by SIGINT or SIGTERM, 1 error or another copy runs, 75 restart requested (upgrade or
           rollback; the process manager starts the agent again), 78 configuration
           error (bad settings, flag or subcommand)
  status   0 connected, 3 not connected, 4 no status file, 78 bad flag
  version  0
  licenses 0, 78 stray argument
  netinfo  0 a default network, 3 none, 4 Android's answer unreadable, 78 stray argument`)
}

func realMain(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) < 2 {
		usage(stderr)
		return exitConfig
	}
	switch args[1] {
	case "version", "--version":
		fmt.Fprintln(stdout, version.String())
		return exitOK
	case "run":
		return cmdRun(args, getenv, stderr)
	case "status":
		return cmdStatus(args[2:], getenv, stdout, stderr)
	case "licenses":
		return cmdLicenses(args[2:], stdout, stderr)
	case "netinfo":
		if len(args) > 2 {
			usage(stderr)
			return exitConfig
		}
		return netinfoWith(nil, stdout, stderr)
	case "help", "-h", "--help":
		usage(stdout)
		return exitOK
	}
	usage(stderr)
	return exitConfig
}

type dirFlags struct {
	platform, configDir, stateDir, runDir, binDir string
}

func (d *dirFlags) register(fs *flag.FlagSet, withAll bool) {
	fs.StringVar(&d.platform, "platform", "", "linux | docker | openwrt | merlin | android | macos (default: detect)")
	fs.StringVar(&d.runDir, "run-dir", "", "status and runtime files (default: per platform)")
	if withAll {
		fs.StringVar(&d.configDir, "config-dir", "", "identity.json and agent.conf, both (default: per platform)")
		fs.StringVar(&d.stateDir, "state-dir", "", "traffic counters and bootstrap cache (default: per platform)")
		fs.StringVar(&d.binDir, "bin-dir", "", "self-updated binaries and state.json (default: per platform)")
	}
}

// parse parses a subcommand's flags. ok is false when the caller must return
// code: 0 after -h/--help (the usage text was printed), exitConfig for a bad
// flag or a stray argument.
func parse(fs *flag.FlagSet, args []string, stderr io.Writer) (code int, ok bool) {
	fs.SetOutput(stderr)
	fs.Usage = func() { usage(stderr) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK, false
		}
		return exitConfig, false
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "%s: unexpected argument %q\n", fs.Name(), fs.Arg(0))
		usage(stderr)
		return exitConfig, false
	}
	return 0, true
}

func (d *dirFlags) profile(getenv func(string) string) (platform.Profile, error) {
	p := proto.Platform(d.platform)
	if p == "" {
		p = platform.Detect("/", getenv)
	}
	prof, err := platform.For(p)
	if err != nil {
		return prof, err
	}
	for _, o := range []struct {
		dst *string
		v   string
	}{{&prof.ConfigDir, d.configDir}, {&prof.SettingsDir, d.configDir}, {&prof.StateDir, d.stateDir}, {&prof.RunDir, d.runDir},
		{&prof.BinDir, d.binDir}} {
		if o.v != "" {
			abs, err := filepath.Abs(o.v)
			if err != nil {
				return prof, err
			}
			*o.dst = abs
		}
	}
	return prof, nil
}

// selfBinary describes the running program. Its path is fully resolved
// (symlinks included): the launcher compares it with == against the paths in
// bin/state.json, which the upgrader records resolved.
func selfBinary() (upgrade.Binary, error) { return selfBinaryFrom(os.Executable) }

func selfBinaryFrom(executable func() (string, error)) (upgrade.Binary, error) {
	p, err := executable()
	if err != nil {
		return upgrade.Binary{}, err
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	return upgrade.Binary{Version: version.String(), Path: p}, nil
}

func tlsConfig(extraCA string, log *slog.Logger) (*tls.Config, error) {
	return tlsConfigWith(x509.SystemCertPool, extraCA, log)
}

// tlsConfigWith is tlsConfig with the system roots from systemPool. A router
// without a CA bundle has none (Go finds no file and returns an empty pool, or
// an error): every TLS connection to the center would then fail with an opaque
// "unknown authority", so that is said once at the start.
func tlsConfigWith(systemPool func() (*x509.CertPool, error), extraCA string, log *slog.Logger) (*tls.Config, error) {
	roots, err := systemPool()
	if err != nil || roots == nil || roots.Equal(x509.NewCertPool()) {
		log.Warn("no system CA certificates; TLS to the center and the gateways will fail "+
			"(install a CA bundle such as ca-bundle or ca-certificates)", "err", err)
		roots = x509.NewCertPool()
	}
	if extraCA != "" {
		pem, err := os.ReadFile(extraCA)
		if err != nil {
			return nil, err
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("no certificate in %s", extraCA)
		}
	}
	return &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, nil
}

// logOutput is where the log goes: the log file (nil: none) and stderr. Every
// record is written to the file first and then to stderr, and the error of
// either is ignored (slog drops write errors anyway), so a stderr that fails
// (its reader is gone) does not keep records from the log file, nor a full log
// file from stderr. A write to a closed stderr pipe still raises SIGPIPE, which
// ends the process unless SIGPIPE is handled (the service scripts in
// agent/packaging keep stderr open).
func logOutput(stderr, file io.Writer) io.Writer {
	if file == nil {
		return stderr
	}
	return teeWriter{file, stderr}
}

// teeWriter writes p to each writer in turn, whatever the others do.
type teeWriter []io.Writer

func (t teeWriter) Write(p []byte) (int, error) {
	for _, w := range t {
		_, _ = w.Write(p)
	}
	return len(p), nil
}

func cmdRun(args []string, getenv func(string) string, stderr io.Writer) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	var d dirFlags
	d.register(fs, true)
	configFile := fs.String("config", "", "settings file (default: agent.conf in the platform's settings directory, or in --config-dir)")
	logFile := fs.String("log-file", "", "also log here, capped at 512 KiB plus one rotation")
	pinFile := fs.String("pin-file", "", "OpenWrt /tmp mode: record the confirmed version here (removed when a rollback undoes the version it names)")
	if code, ok := parse(fs, args[2:], stderr); !ok {
		return code
	}
	prof, err := d.profile(getenv)
	var warnRoot string
	if err == nil {
		// Before anything is written, the log file included.
		text, refuse := rootByHand(prof, os.Geteuid(), ownerOf, fromTerminal)
		if refuse {
			fmt.Fprintln(stderr, text)
			return exitConfig
		}
		warnRoot = text
	}
	out := stderr
	var early *logfile.Writer // the log file, where it is open from the start
	if onMac && *logFile != "" {
		early, out = openMacLog(*logFile, stderr)
	}
	boot := slog.New(slog.NewTextHandler(out, nil))
	if warnRoot != "" {
		boot.Warn(warnRoot)
	}
	if err != nil {
		boot.Error("bad platform or directory", "err", err)
		return exitConfig
	}
	if prof.Platform == proto.PlatformAndroid {
		// Before anything loads the system roots (they are read once).
		if ca := androidCADir(getenv, androidCADirs); ca != "" {
			if err := os.Setenv("SSL_CERT_DIR", ca); err != nil {
				boot.Warn("cannot use the Android CA store", "dir", ca, "err", err)
			}
		}
	}
	self, err := selfBinary()
	if err != nil {
		boot.Error("cannot locate own binary", "err", err)
		return exitError
	}
	// Held from here until the process ends, whatever program it is then.
	asked := make(chan os.Signal, 1)
	signal.Notify(asked, syscall.SIGINT, syscall.SIGTERM)
	waitCtx, stopWaiting := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	lock, err := single.Hold(waitCtx, prof.RunDir, otherCopyWait, func(pid int) {
		boot.Warn("another copy runs already; waiting for it to end", "process", pid, "for", otherCopyWait)
	})
	stopped := waitCtx.Err() != nil
	stopWaiting() // a signal ends the process again, until the launcher is done
	signal.Stop(asked)
	select {
	case <-asked: // it came just before that, and waitCtx was not told in time
		stopped = true
	default:
	}
	switch {
	case stopped:
		return exitOK
	case errors.Is(err, single.ErrHeld):
		boot.Error("not starting", "err", err)
		return exitError
	case err != nil:
		boot.Warn("cannot make sure that no other copy runs", "err", err)
	}
	// The Docker image's binary has CAP_NET_RAW as a permitted file capability only, and an
	// upgraded binary has none: CAP_NET_RAW is made effective here and kept as an ambient
	// capability for the binary the launcher starts.
	if err := keepNetRawAcrossExec(); errors.Is(err, errSignalsRefused) {
		boot.Info("CAP_NET_RAW is raised only where a raw socket is opened, and kept for an upgraded binary", "reason", err)
	} else if err != nil {
		boot.Warn("cannot keep CAP_NET_RAW for an upgraded binary", "err", err)
	}
	lock.PassOn(true)
	if err := upgrade.Launch(prof.BinDir, *pinFile, prof.Platform, self, args, time.Now(), boot); err != nil {
		boot.Error("cannot start the upgraded binary, continuing with this one", "err", err)
	}
	lock.PassOn(false)
	runtime.UnlockOSThread() // see keepNetRawAcrossExec; a no-op when nothing was locked
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cf := *configFile
	if cf == "" {
		cf = filepath.Join(prof.SettingsDir, "agent.conf")
	}
	s, err := settings.Load(cf, getenv)
	if err != nil {
		boot.Error("invalid settings", "err", err)
		return badSettings(ctx, prof, self, err, boot, cf)
	}
	if early != nil {
		defer early.Close()
	} else if *logFile != "" {
		if w, err := logfile.Open(*logFile, maxLogBytes); err == nil {
			defer w.Close()
			out = logOutput(stderr, w)
		} else {
			boot.Warn("cannot open log file", "err", err)
		}
	}
	log := slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: s.LogLevel}))
	tlsCfg, err := tlsConfig(s.ExtraCAFile, log)
	if err != nil {
		log.Error("invalid CMT_EXTRA_CA", "err", err)
		return badSettings(ctx, prof, self, fmt.Errorf("CMT_EXTRA_CA: %w", err), log, cf, s.ExtraCAFile)
	}
	mayGoBack, err := useLine(s.RealLine, self, log)
	if err != nil {
		log.Error("invalid "+settings.RealLineKey, "err", err)
		return badSettings(ctx, prof, self, fmt.Errorf("%s: %w", settings.RealLineKey, err), log, cf)
	}
	releaseKey := keys.ReleasePublicKey()
	if releaseKey == nil {
		log.Warn("no release key built in; upgrades disabled")
	}
	arch := proto.Arch(version.Arch)
	if !arch.Valid() {
		log.Warn("build has no canonical arch; upgrades disabled", "arch", version.Arch)
	}
	log.Info("starting", "version", version.String(), "platform", prof.Platform, "arch", arch, "binary", self.Path)
	if onMac {
		go logClock(ctx, log, sysinfo.KernelSynced, clockWait)
	}
	// The container the agent runs in, for hello's container_engine and
	// container_rootless: read once, it does not change while the process runs. Only the container image
	// (platform docker) reports it; every other platform reports nothing.
	containerEngine, containerRootless := platform.Container("/", prof.Platform)
	var droid *androidRuntime
	var emulator *bool
	if prof.Platform == proto.PlatformAndroid {
		droid, emulator = startAndroid(ctx, log)
	}
	if err := limits.YieldMemory("/proc/self/oom_score_adj"); err != nil {
		log.Debug("cannot offer this process first when memory runs out", "err", err)
	}
	servers := ownServers(s.CenterURL, droid, log)
	go servers.Run(ctx)
	// The measurement executor is built inside Run, after the router clock wait.
	setup, recheck := setupMeasurement(prof, s, log, droid, servers)
	err = agent.Run(ctx, agent.Config{Profile: prof, Settings: s, Setup: setup, Recheck: recheck,
		Self: self, Arch: arch, ReleaseKey: releaseKey, UpgradeChecker: upgradeChecker(getenv, prof.SettingsDir, log),
		ReleaseKeyNext: keys.NextReleaseKeyFingerprint(), TLS: tlsCfg, Log: log, PinFile: *pinFile, MayGoBack: mayGoBack,
		NotNow:  func() error { return ujailWaits(prof.Platform, os.Getpid(), getenv, uptime("/proc/uptime")) },
		NetType: androidNetType(droid), Emulator: emulator, Awake: androidAwake(droid, getenv, log),
		PackageVersion: packageVersion(prof.Platform, packageVersionFile), LogCounters: probeCounters, NameServers: servers,
		ContainerEngine: containerEngine, ContainerRootless: containerRootless,
		Stuck: func(restart bool) {
			if restart {
				os.Exit(exitRestart)
			}
			os.Exit(exitError)
		}})
	switch {
	case errors.Is(err, agent.ErrRestart):
		log.Info("exiting so the process manager restarts the agent")
		return exitRestart
	case err != nil:
		log.Error("agent stopped", "err", err)
		return exitError
	}
	return exitOK
}

func cmdStatus(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	var d dirFlags
	d.register(fs, false)
	if code, ok := parse(fs, args, stderr); !ok {
		return code
	}
	prof, err := d.profile(getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitConfig
	}
	st, err := agent.ReadStatus(filepath.Join(prof.RunDir, agent.StatusFile))
	if err != nil {
		fmt.Fprintln(stderr, "no status (agent not running?):", err)
		return exitNoState
	}
	if running, known := single.Look(prof.RunDir); known && !running && st.Phase != "stopped" && st.Phase != agent.PhaseConfigError {
		// What the file says is of an agent that is gone without a word.
		fmt.Fprintln(stderr, "the agent is not running; its last status is of", time.UnixMilli(st.UpdatedUnixMs).Format(time.RFC3339))
		st.Phase, st.Connected, st.GatewayID, st.RunningTasks = agent.PhaseNotRunning, false, "", 0
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	fmt.Fprintln(stdout, string(b))
	if !st.Connected {
		return exitNotConn
	}
	return exitOK
}
