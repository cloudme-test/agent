package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.cloud.me/test-agent/internal/fakectl"
	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/settings"
)

// Where things live in the guest (the installer and the packages decide these).
const (
	flashProgram = "/usr/bin/cloudme-test-agent"
	ramProgram   = "/tmp/cloudme-test-pkg/cloudme-test-agent"
	allowFile    = "/etc/cloudme-test/test-allow-downloads" // see the download allow list of the agent's test build
	hostAddr     = "10.0.2.2"                               // the host as QEMU's user networking shows it
)

// jailHint is added to the failure of every step that waits for an upgraded
// agent to come back: the usual cause is the jail.
const jailHint = "if the agent never came back as the new version, check that /tmp/cloudme-test/bin (and, for the RAM " +
	"variant, /tmp/cloudme-test-pkg) is mounted so that programs can be executed in the jail: a noexec mount makes " +
	"the exec of the downloaded program fail"

type scenario struct {
	o         options
	tg        Target
	vm        *VM
	c         *fakegw.Center
	k         *fakectl.Controller
	filesURL  string // http://10.0.2.2:<port>, serves /openwrt-install.sh and /ca.pem
	format    string // ipk | apk
	feedUp    string // directory with <format>/<arch> of the feed that carries the packages of the upgrade version
	feedFirst string // the same for the packages of the first version (dist/dl/openwrt), put back after the package upgrade
	feedsURL  string // where the guest's official feeds point: the harness's feed recordings (http://10.0.2.2:<port>/owrt), or "" for none
	maxConc   string // the max_concurrency the config reload step left in the settings (the package upgrade must keep it)

	lastInstall    installRun // times of the latest install, for the clock wait measurement
	lastInstallOut string     // what the latest install printed
}

func (s *scenario) logf(format string, a ...any) {
	fmt.Printf("[%s %s %s] %s\n", time.Now().Format("15:04:05"), s.o.series, s.o.target, fmt.Sprintf(format, a...))
}

// sh runs a command and fails on a non-zero exit code.
func (s *scenario) sh(cmd string, timeout time.Duration) (string, error) {
	out, code, err := s.vm.Con.Run(cmd, timeout)
	if err != nil {
		return out, fmt.Errorf("%s: %w", cmd, err)
	}
	if code != 0 {
		return out, fmt.Errorf("%s: exit %d\n%s", cmd, code, out)
	}
	return out, nil
}

// check runs a condition (a shell command line) and says what it was about when
// it does not hold.
func (s *scenario) check(what, cond string) error {
	out, code, err := s.vm.Con.Run(cond, 2*time.Minute)
	if err != nil {
		return fmt.Errorf("checking %s: %w", what, err)
	}
	if code != 0 {
		return fmt.Errorf("%s does not hold (exit %d): %s\n%s", what, code, cond, out)
	}
	return nil
}

func (s *scenario) wait(q fakectl.WaitQuery, timeout time.Duration) (fakectl.SessionInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return s.k.Wait(ctx, q)
}

// waitNewSession waits for a live session of node that is newer than after.
func (s *scenario) waitNewSession(node string, after int64, q fakectl.WaitQuery, timeout time.Duration) (fakectl.SessionInfo, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		i, err := s.wait(q, time.Until(deadline))
		if err == nil && i.SeenUnixMs > after {
			return i, nil
		}
		time.Sleep(time.Second)
	}
	return fakectl.SessionInfo{}, fmt.Errorf("no new session of %s since %d", node, after)
}

// binFile is the router test build of ver for this target, relative to dl/
// (the layout of the download directory).
func (s *scenario) binFile(ver string) string {
	return fmt.Sprintf("agent/%s/cloudme-test-agent-%s-router-%s", ver, ver, s.tg.Arch)
}

// agentPidFn finds the agent's process by its name (the kernel cuts it at 15
// characters), whichever program it was started from.
const agentPidFn = `agent_pid() { for f in /proc/[0-9]*/status; do if grep -q '^Name:.cloudme-test-a' "$f" 2>/dev/null; then p=${f#/proc/}; echo "${p%/status}"; return 0; fi; done; return 1; }`

func (s *scenario) agentPid() (string, error) {
	out, err := s.sh("agent_pid", time.Minute)
	if err != nil {
		return "", fmt.Errorf("the agent is not running: %w", err)
	}
	return strings.TrimSpace(out), nil
}

// waitGoneCmd waits for the agent's process to go (%d seconds at most). It runs in a
// subshell: the console's own shell is a login shell, and an exit in it would end the
// session the rest of the test needs.
const waitGoneCmd = `(n=0; while agent_pid >/dev/null; do n=$((n+1)); [ $n -gt %d ] && exit 1; sleep 1; done)`

// waitGone waits until no agent process is left.
func (s *scenario) waitGone(timeout time.Duration) error {
	_, err := s.sh(fmt.Sprintf(waitGoneCmd, int(timeout/time.Second)), timeout+time.Minute)
	if err != nil {
		return fmt.Errorf("the agent did not stop within %s: %w", timeout, err)
	}
	return nil
}

func (s *scenario) ensureCA() error {
	_, err := s.sh(fmt.Sprintf("uclient-fetch -q -O /tmp/ca.pem %s/ca.pem && mkdir -p /etc/ssl/certs && "+
		"(grep -q \"$(sed -n 2p /tmp/ca.pem)\" /etc/ssl/certs/ca-certificates.crt 2>/dev/null || "+
		"cat /tmp/ca.pem >> /etc/ssl/certs/ca-certificates.crt)", s.filesURL), time.Minute)
	return err
}

// allowDownloads lets the agent's test build download upgrades from the host (the
// production guard refuses an address of the guest's own subnet). The installer
// and a package removal delete /etc/cloudme-test, so this follows every install.
func (s *scenario) allowDownloads() error {
	_, err := s.sh(fmt.Sprintf("echo %s/32 > %s && chown cloudme-test:cloudme-test %s && chmod 0600 %s",
		hostAddr, allowFile, allowFile, allowFile), time.Minute)
	return err
}

// healthSec is the upgrade health window the guest runs with: short, so that the
// automatic rollback does not hold the test up, but long enough for the guest to
// bring the upgraded agent up (the emulated CPU of some targets is slow).
func (s *scenario) healthSec() int {
	if s.o.healthSec > 0 {
		return s.o.healthSec
	}
	if s.tg.HealthSec > 0 {
		return s.tg.HealthSec
	}
	return 30
}

// installSets are the settings the installer gets: a short clock wait (the guest's
// clock is right at once, and there is nobody to ask for the time), unless the clock
// wait is what is being measured.
func (s *scenario) installSets() string {
	sets := fmt.Sprintf("--set upgrade_health_sec=%d", s.healthSec())
	if !s.o.measureClock {
		sets = "--set clock_wait_sec=5 " + sets
	}
	return sets
}

// installCmd is the command line that fetches and runs the installer. Its output
// goes through a loop that puts the guest's uptime in front of every line (the
// installer says when it starts the service and when the agent has connected), and
// the installer's exit code is printed as "rc=N" (a pipeline reports the last command's).
func (s *scenario) installCmd(token, mode string) string {
	return s.installCmdWith(token, mode, s.c.URL)
}

// installCmdWith is installCmd for a given center URL.
func (s *scenario) installCmdWith(token, mode, centerURL string) string {
	return fmt.Sprintf("uclient-fetch -q -O /tmp/i.sh %s/openwrt-install.sh && ( CMT_INSTALL_WAIT_SEC=900 sh /tmp/i.sh "+
		"--token %s --mode %s --base-url %s --extra-ca /tmp/ca.pem %s; echo rc=$? ) 2>&1 | %s",
		s.filesURL, token, mode, centerURL, s.installSets(), stampLoop)
}

// stampLoop puts the uptime of the machine (seconds, from the kernel's monotonic clock)
// in front of every line it reads.
const stampLoop = `while IFS= read -r l; do echo "$(cut -d' ' -f1 /proc/uptime) $l"; done`

var (
	stampedRe   = regexp.MustCompile(`(?m)^(\d+(?:\.\d+)?) (.*)$`)
	startedRe   = regexp.MustCompile(`^cloudme-test: installed \(.*\), waiting for the agent to connect`)
	connectedRe = regexp.MustCompile(`^cloudme-test: connected as node (\S+)`)
	rcRe        = regexp.MustCompile(`^rc=(\d+)$`)
)

// installRun is what parseInstall finds in the output of installCmd.
type installRun struct {
	RC        int
	Node      string
	Started   float64 // guest uptime when the installer had started the service
	Connected float64 // guest uptime when it saw the agent connected
}

// parseInstall reads the output of installCmd: it needs the exit code, and, when the
// installer succeeded, the node and both times.
func parseInstall(out string) (installRun, error) {
	r := installRun{RC: -1, Started: -1, Connected: -1}
	for _, m := range stampedRe.FindAllStringSubmatch(out, -1) {
		at, _ := strconv.ParseFloat(m[1], 64)
		switch line := strings.TrimSpace(m[2]); {
		case startedRe.MatchString(line):
			r.Started = at
		case connectedRe.MatchString(line):
			r.Connected = at
			r.Node = connectedRe.FindStringSubmatch(line)[1]
		case rcRe.MatchString(line):
			r.RC, _ = strconv.Atoi(rcRe.FindStringSubmatch(line)[1])
		}
	}
	if r.RC < 0 {
		return r, fmt.Errorf("the installer's exit code is not in its output:\n%s", out)
	}
	if r.RC != 0 {
		return r, fmt.Errorf("the installer failed (exit %d):\n%s", r.RC, out)
	}
	if r.Node == "" || r.Started < 0 || r.Connected < r.Started {
		return r, fmt.Errorf("the installer's output lacks the start of the service or the connection:\n%s", out)
	}
	return r, nil
}

func (s *scenario) install(token, mode, node string) (fakectl.SessionInfo, error) {
	if err := s.ensureCA(); err != nil {
		return fakectl.SessionInfo{}, err
	}
	out, err := s.sh(s.installCmd(token, mode), 30*time.Minute)
	if err != nil {
		return fakectl.SessionInfo{}, err
	}
	run, err := parseInstall(out)
	if err != nil {
		return fakectl.SessionInfo{}, err
	}
	if run.Node != node {
		return fakectl.SessionInfo{}, fmt.Errorf("installer connected as node %q, want %q:\n%s", run.Node, node, out)
	}
	s.lastInstall = run
	s.lastInstallOut = out
	i, err := s.wait(fakectl.WaitQuery{Node: node, Version: s.o.t1, Arch: string(s.tg.Arch), Platform: "openwrt",
		Channel: "stable", Caps: []string{"raw_socket", "icmp4"}}, 5*time.Minute)
	if err != nil {
		return i, err
	}
	return i, s.allowDownloads()
}

func (s *scenario) pmInstalled(pkg string) string {
	if s.format == "apk" {
		return "apk info -e " + pkg + " >/dev/null 2>&1"
	}
	return "opkg list-installed " + pkg + " | grep -q '^" + pkg + " '"
}

// keyIDRe is what the installer records of an opkg feed key: 8 bytes of the key
// number in hex, the name of the key's file in /etc/opkg/keys.
var keyIDRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// feedKey returns the file the installer put the feed's key into. For opkg the name
// is the key id the installer recorded, so it has to be read before the removal.
func (s *scenario) feedKey() (string, error) {
	if s.format == "apk" {
		return "/etc/apk/keys/cloudme-test-apk.pem", nil
	}
	out, err := s.sh("cat /etc/opkg/cloudme-test.keyid", time.Minute)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(out)
	if !keyIDRe.MatchString(id) {
		return "", fmt.Errorf("/etc/opkg/cloudme-test.keyid holds %q, not a key id", id)
	}
	return "/etc/opkg/keys/" + id, nil
}

func (s *scenario) uninstall() error {
	key, err := s.feedKey()
	if err != nil {
		return err
	}
	// What the installer sets up is where the package manager looks for it (these paths
	// are part of the documented manual setup): the removal below must find them.
	if err := s.check("the feed key and the feed entry are installed before the removal", "[ -f "+key+" ] && "+s.hasFeedCond()); err != nil {
		return err
	}
	if _, err := s.sh("sh /tmp/i.sh --uninstall", 10*time.Minute); err != nil {
		return err
	}
	for _, c := range []struct{ what, cond string }{
		{"no agent process", `[ -z "$(agent_pid)" ]`},
		{"no /etc/cloudme-test, /tmp/cloudme-test, /tmp/cloudme-test-pkg", `[ ! -e /etc/cloudme-test ] && [ ! -e /tmp/cloudme-test ] && [ ! -e /tmp/cloudme-test-pkg ]`},
		{"no settings file, init script or extra CA", `[ -z "$(ls /etc/config/ | grep cloudme)" ] && [ ! -e /etc/init.d/cloudme-test ] && [ ! -e /etc/cloudme-test-extra-ca.pem ] && [ ! -e /var/run/cloudme-test-jail.conf ]`},
		{"no packages", "! " + s.pmInstalled("cloudme-test-agent") + " && ! " + s.pmInstalled("cloudme-test-agent-tmp") + " && ! " + s.pmInstalled("luci-app-cloudme-test")},
		{"no user", `! id cloudme-test >/dev/null 2>&1 && ! grep -q cloudme-test /etc/passwd /etc/group`},
		{"no feed entry", s.noFeedCond()},
		{"the feed key " + key + " is gone", "[ ! -e " + key + " ]"},
	} {
		if err := s.check(c.what, c.cond); err != nil {
			return err
		}
	}
	return nil
}

// hasFeedCond holds when the package manager's custom feed file has the entry of the
// agent's feed.
func (s *scenario) hasFeedCond() string {
	if s.format == "apk" {
		return `grep -q '/dl/openwrt/apk/.*/packages.adb' /etc/apk/repositories.d/customfeeds.list`
	}
	return `grep -q '^src/gz cloudme_test .*/dl/openwrt/ipk/' /etc/opkg/customfeeds.conf`
}

func (s *scenario) noFeedCond() string {
	if s.format == "apk" {
		return `! grep -qs cloudme /etc/apk/repositories.d/customfeeds.list && [ ! -e /etc/apk/keys/cloudme-test-apk.pem ]`
	}
	return `! grep -qs cloudme /etc/opkg/customfeeds.conf && [ ! -e /etc/opkg/cloudme-test.keyid ] && [ -z "$(ls /var/opkg-lists 2>/dev/null | grep cloudme)" ]`
}

type step struct {
	name string
	fn   func() error
}

func (s *scenario) steps() []step {
	if s.o.jailCheck {
		return []step{
			{"network", s.stepNetwork},
			{"flash install", func() error { _, err := s.install("tokF", "flash", "nOwrtF1"); return err }},
			{"jail and capabilities", func() error { return s.stepJail(flashProgram) }},
			{"task", s.stepTask},
			{"stop, start, restart", s.stepStopStart},
			{"uninstall", s.uninstall},
			{"tmp install", s.stepTmpInstall},
			{"final uninstall", s.uninstall},
		}
	}
	if s.o.oldUptime {
		return []step{
			{"network", s.stepNetwork},
			{"flash install", func() error { _, err := s.install("tokF", "flash", "nOwrtF1"); return err }},
			{"old uptime", s.stepOldUptime},
			{"uninstall", s.uninstall},
		}
	}
	if s.o.measureClock {
		return []step{
			{"network", s.stepNetwork},
			{"flash install with the default clock wait", s.stepClockWait},
			{"uninstall", s.uninstall},
		}
	}
	return []step{
		{"network", s.stepNetwork},
		{"flash install", s.stepFlashInstall},
		{"jail and capabilities", func() error { return s.stepJail(flashProgram) }},
		{"task", s.stepTask},
		{"upgrade", s.stepUpgrade},
		{"rollback frame", s.stepRollbackFrame},
		{"automatic rollback", s.stepAutoRollback},
		{"config reload", s.stepReload},
		{"luci", s.stepLuci},
		{"package upgrade", s.stepPackageUpgrade},
		{"uninstall", s.uninstall},
		{"tmp mode", s.stepTmpMode},
		{"tmp mode: going back after a reboot", s.stepBackAfterReboot},
		{"final uninstall", s.uninstall},
	}
}

// boot waits for the console and for a shell that answers.
func (s *scenario) boot() error {
	con := s.vm.Con
	s.logf("booting")
	if _, err := con.WaitFor(regexp.MustCompile(`Please press Enter to activate this console`), 15*time.Minute); err != nil {
		return fmt.Errorf("boot: %w", err)
	}
	_ = con.Send("\n")
	if err := waitShell(con, 2*time.Minute, 10*time.Second); err != nil {
		return err
	}
	_, err := s.sh(agentPidFn, time.Minute)
	return err
}

// waitShell waits until the shell on the console runs a command (each try waits try
// for the answer). It stops at once when the console has ended, which is what a guest
// that died after its banner looks like, and after limit otherwise.
func waitShell(con *Console, limit, try time.Duration) error {
	deadline := time.Now().Add(limit)
	for {
		if _, code, err := con.Run("true", try); err == nil && code == 0 {
			return nil
		}
		if con.Closed() {
			return errors.New("the guest ended before its console answered")
		}
		if time.Now().After(deadline) {
			return errors.New("the console never answered after the boot")
		}
		time.Sleep(time.Second)
	}
}

func (s *scenario) run() error {
	if err := s.boot(); err != nil {
		return fmt.Errorf("%w\n%s", err, s.vm.Con.Tail(3000))
	}
	steps := s.steps()
	for i, st := range steps {
		s.logf("step %d/%d: %s", i+1, len(steps), st.name)
		began := time.Now()
		if err := st.fn(); err != nil {
			// The console tail first: the diagnostics below send commands of their own.
			tail := s.vm.Con.Tail(2000)
			return fmt.Errorf("step %q: %w\nconsole tail:\n%s\nguest:\n%s", st.name, err, tail, s.diagnose())
		}
		s.logf("step %d/%d done in %s", i+1, len(steps), time.Since(began).Round(time.Second))
	}
	if v := s.c.Violations(); len(v) > 0 {
		return fmt.Errorf("contract violations:\n%s", strings.Join(v, "\n"))
	}
	return nil
}

// diagnose asks the guest what the agent said, as far as the console still
// answers. It gives up at the first command that fails.
func (s *scenario) diagnose() string {
	var b strings.Builder
	// A command that timed out may still be running; end it first, or the questions
	// below wait behind it.
	_ = s.vm.Con.Interrupt()
	time.Sleep(time.Second)
	for _, c := range []string{
		"logread -e cloudme-test | tail -n 25",
		"tail -n 25 /tmp/cloudme-test/agent.log",
		"cat /tmp/cloudme-test/status.json",
		"mount | grep -E 'cloudme|/tmp'",
		"ls -l /tmp/cloudme-test/bin /tmp/cloudme-test-pkg",
		// A failed connection that the agent's own log does not explain (a locally dropped
		// packet shows as "Operation not permitted"): the clock, the system log and the
		// firewall's output rules.
		"date -u; logread | tail -n 15; dmesg | tail -n 10",
		"nft list chain inet fw4 output 2>&1 | head -n 20",
	} {
		out, _, err := s.vm.Con.Run(c, 20*time.Second)
		if err != nil {
			b.WriteString("(the guest does not answer any more)\n")
			break
		}
		fmt.Fprintf(&b, "$ %s\n%s\n", c, out)
	}
	if v := s.c.Violations(); len(v) > 0 {
		fmt.Fprintf(&b, "contract violations so far:\n%s\n", strings.Join(v, "\n"))
	}
	return b.String()
}

func (s *scenario) stepNetwork() error {
	if _, err := s.sh("dmesg -n 1", time.Minute); err != nil {
		return err
	}
	// The console can answer before the boot is over (an emulated CPU runs the init scripts
	// slowly, older releases more so): netifd must be up, or the restart below fails ("Command
	// failed: Not found") and the interface keeps its static address.
	// The log service is asked for first (ubus list log): without it logread itself tries for seconds
	// each time, and that can use up the time of the wait.
	if _, err := s.sh(`i=0; while [ $i -lt 300 ] && ! { ubus list log >/dev/null 2>&1 && logread 2>/dev/null | grep -q -- '- init complete -' && `+
		`ubus list network.interface.lan >/dev/null 2>&1; }; do sleep 1; i=$((i+1)); done; true`, 6*time.Minute); err != nil {
		return err
	}
	// The firewall reload of the boot is in the log already: the one to wait for follows this mark.
	const netMark = "cmt-harness-network-restart"
	if _, err := s.sh("logger -t cmt-harness "+netMark+"; uci set network.lan.proto=dhcp; uci -q delete network.lan.ipaddr; uci -q delete network.lan.netmask; "+
		"uci -q delete network.lan.ip6assign; uci commit network; /etc/init.d/network restart", 2*time.Minute); err != nil {
		return err
	}
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		if _, code, err := s.vm.Con.Run("ip -4 addr | grep -q 'inet 10\\.0\\.2\\.'", time.Minute); err == nil && code == 0 {
			if _, err := s.sh(settleCmd(netMark, 30, 5), 2*time.Minute); err != nil {
				return err
			}
			return s.feedsAtHarness()
		}
		time.Sleep(3 * time.Second)
	}
	return fmt.Errorf("no DHCP address from QEMU user networking")
}

// feedsAtHarness points the guest's official package feeds at the harness (the recording of
// this scenario, or the recorder), or at nothing when there is no feed store (-exec-dir,
// -probe), and puts OpenWrt's download servers on 127.0.0.1 in the guest: no request of the
// guest reaches them (the installer installs procd-ujail and ca-bundle from these feeds,
// the LuCI step its dependencies).
func (s *scenario) feedsAtHarness() error {
	url := s.feedsURL
	if url == "" {
		url = "http://" + hostAddr + ":1/no-feeds"
	}
	for _, c := range guestFeedsCmds(url) {
		if _, err := s.sh(c, time.Minute); err != nil {
			return fmt.Errorf("pointing the guest's OpenWrt feeds at %s: %w", url, err)
		}
	}
	return nil
}

// stepClockWait installs with the clock wait the agent has by default and reports how
// long the service took to connect: the agent waits for the kernel to call the clock
// disciplined (a vendor ntpclient may never clear the flag), and must still connect
// within the default wait plus a minute.
func (s *scenario) stepClockWait() error {
	if _, err := s.install("tokF", "flash", "nOwrtF1"); err != nil {
		return err
	}
	took := time.Duration((s.lastInstall.Connected - s.lastInstall.Started) * float64(time.Second))
	fmt.Printf("clock wait: %d s\n", int(took.Round(time.Second)/time.Second))
	// The agent's first log lines (timestamps tell when it left the clock wait), and whether
	// something is setting the clock.
	for _, c := range []string{"date -u", "head -n 8 /tmp/cloudme-test/agent.log", "grep -i clock /tmp/cloudme-test/agent.log | tail -n 5", "ps w | grep -E '[n]tpd'"} {
		if out, _, err := s.vm.Con.Run(c, time.Minute); err == nil {
			fmt.Printf("$ %s\n%s\n", c, out)
		}
	}
	if limit := defaultClockWait() + time.Minute; took > limit {
		return fmt.Errorf("the agent took %s from the start of the service to its connection, more than the default clock wait plus a minute (%s)", took, limit)
	}
	return nil
}

// defaultClockWait is the clock wait the agent has when nothing sets one.
func defaultClockWait() time.Duration {
	st, err := settings.Load("", func(string) string { return "" })
	if err != nil {
		return 10 * time.Minute
	}
	return st.ClockWait
}

// settleCmd waits for what the guest's own network start-up does after the lease: the
// ifup of the lan interface makes the firewall reload its rules, and a connection made
// while that happens can be dropped locally ("Operation not permitted"), which a request
// of the first install step ran into now and then. It waits up to waitSec seconds for
// the log line of the reload that follows the line with mark, then marginSec more for the
// reload to be over. (An image without a firewall never logs it, and only the wait and
// the margin are spent.)
func settleCmd(mark string, waitSec, marginSec int) string {
	return fmt.Sprintf(`i=0; while [ $i -lt %d ] && ! logread | sed -n '/%s/,$p' | grep -q 'firewall: Reloading firewall due to ifup'; do sleep 1; i=$((i+1)); done; sleep %d`,
		waitSec, mark, marginSec)
}

// deadFeed is a feed entry the guest cannot reach (nothing listens on port 1 of the host),
// in a file of its own that the package manager reads: routers often list a feed of others
// that is down, and the installer must still install from its own feed.
func (s *scenario) deadFeed() (file, entry string) {
	if s.format == "apk" {
		return "/etc/apk/repositories.d/cmt-dead.list", "http://" + hostAddr + ":1/dead/packages.adb"
	}
	return "/etc/opkg/cmt-dead.conf", "src/gz cmt_dead http://" + hostAddr + ":1/dead"
}

// deadFeedWarning is what the installer says when the update failed for another feed only.
const deadFeedWarning = "but the Cloud.me Test feed was loaded"

// stepFlashInstall installs with a dead feed of others next to the agent's feed (the
// installer warns and goes on), then removes the dead feed again: later steps update the
// package lists themselves.
func (s *scenario) stepFlashInstall() error {
	file, entry := s.deadFeed()
	if _, err := s.sh(fmt.Sprintf("echo '%s' > %s", entry, file), time.Minute); err != nil {
		return err
	}
	if _, err := s.install("tokF", "flash", "nOwrtF1"); err != nil {
		return err
	}
	if !strings.Contains(s.lastInstallOut, deadFeedWarning) {
		return fmt.Errorf("with the dead feed %s the installer did not warn %q:\n%s", entry, deadFeedWarning, s.lastInstallOut)
	}
	s.logf("the installer warned about the dead feed and went on")
	_, err := s.sh("rm -f "+file, time.Minute)
	return err
}

// stepJail checks how the agent runs: as uid 377 with CAP_NET_RAW and nothing
// else, no new privileges, a child of ujail that shows it only a few files, and
// logging into RAM. program is what it was started from.
func (s *scenario) stepJail(program string) error {
	if err := s.check("ujail is installed", "[ -x /sbin/ujail ]"); err != nil {
		return err
	}
	if out, _, err := s.vm.Con.Run(`. /etc/openwrt_release; echo "$DISTRIB_DESCRIPTION"; `+
		`opkg list-installed procd-ujail 2>/dev/null || apk list -I procd-ujail 2>/dev/null`, time.Minute); err == nil {
		s.logf("jail: %s", strings.Join(strings.Fields(out), " "))
	}
	out, err := s.sh(`p=$(agent_pid) && grep -E '^(Uid|NoNewPrivs|CapEff|CapPrm|CapBnd|CapAmb|NSpid|PPid):' /proc/$p/status && `+
		`pp=$(sed -n 's/^PPid:.//p' /proc/$p/status) && echo "parent: $(tr '\0' ' ' < /proc/$pp/cmdline)" && `+
		`echo "cmd: $(tr '\0' ' ' < /proc/$p/cmdline)" && echo "exe: $(readlink /proc/$p/exe)"`, time.Minute)
	if err != nil {
		return err
	}
	if err := checkProcStatus(out, program); err != nil {
		return err
	}
	// The installer takes errors of ujail in the system log (with no agent process and no
	// status) for a jail that can not start the agent: a jail that does start it must log none.
	if s.o.jailCheck {
		if err := s.check("ujail logged no error", `! logread | grep -E '\.err [^:]*: jail: '`); err != nil {
			return err
		}
		// A ujail without -e (OpenWrt 21.02) gets the settings as a file of root's in RAM that
		// only the agent's group can read; with any other ujail that file only ever has the token.
		if err := s.check("the settings file has settings exactly when ujail drops the environment", jailConfCond("running")); err != nil {
			return err
		}
	}
	// The agent has registered, so the token is used. procd shows the environment of a service to
	// every LuCI user, and the jail holds the file it was started with, also when another one takes its place.
	if err := s.check("the used install token is not in procd's list of services, in the settings file or in the jail's",
		`l=$(ubus call service list '{"name":"cloudme-test"}') && echo "$l" | grep -q cloudme-test-agent && ! echo "$l" | grep -q CMT_TOKEN && `+
			`p=$(agent_pid) && ! grep -qs '^CMT_TOKEN=' /var/run/cloudme-test-jail.conf /proc/$p/root/var/run/cloudme-test-jail.conf`); err != nil {
		return err
	}
	if err := s.check("the jail shows the agent /etc/passwd but not /etc/shadow or the settings",
		`p=$(agent_pid) && [ -e /proc/$p/root/etc/passwd ] && [ ! -e /proc/$p/root/etc/shadow ] && [ ! -e /proc/$p/root/etc/config/cloudme-test ]`); err != nil {
		return err
	}
	if err := s.check("both lock files are in RAM, none in flash, and the program could take them",
		`ls -la /tmp/cloudme-test/ && test -e /tmp/cloudme-test/agent.lock && test -e /tmp/cloudme-test/agent.own.lock && `+
			`! find /etc/cloudme-test -name '*.lock' | grep -q . && ! grep 'no other copy runs' /tmp/cloudme-test/agent.log && ! logread | grep 'no other copy runs' && `+
			`i=$(ls -i /tmp/cloudme-test/agent.own.lock | awk '{print $1}') && grep ":$i " /proc/locks`); err != nil {
		return err
	}
	return s.check("the log is in RAM", "test -s /tmp/cloudme-test/agent.log && test ! -e /etc/cloudme-test/agent.log")
}

var (
	uidRe     = regexp.MustCompile(`(?m)^Uid:\s+377\s+377\s+377\s+377\s*$`)
	capEffRe  = regexp.MustCompile(`(?m)^CapEff:\s+0*2000\s*$`) // CAP_NET_RAW is capability 13
	capPrmRe  = regexp.MustCompile(`(?m)^CapPrm:\s+0*2000\s*$`)
	noNewRe   = regexp.MustCompile(`(?m)^NoNewPrivs:\s+1\s*$`)
	parentRe  = regexp.MustCompile(`(?m)^parent: .*ujail`)
	commandRe = `(?m)^cmd: ` // followed by the program and " run "
)

// checkProcStatus judges the lines printed by stepJail: out holds the selected
// lines of /proc/<pid>/status and the "parent:", "cmd:" and "exe:" lines.
func checkProcStatus(out, program string) error {
	var bad []string
	if !uidRe.MatchString(out) {
		bad = append(bad, "the agent must run as uid 377 (all four ids)")
	}
	if !capEffRe.MatchString(out) || !capPrmRe.MatchString(out) {
		bad = append(bad, "the agent must have CAP_NET_RAW (0x2000) and nothing else, effective and permitted")
	}
	if !noNewRe.MatchString(out) {
		bad = append(bad, "NoNewPrivs must be 1")
	}
	if !parentRe.MatchString(out) {
		bad = append(bad, "the agent must be a child of ujail")
	}
	if !regexp.MustCompile(commandRe + regexp.QuoteMeta(program) + ` run `).MatchString(out) {
		bad = append(bad, "the agent must be started from "+program)
	}
	if len(bad) > 0 {
		return fmt.Errorf("%s:\n%s", strings.Join(bad, "; "), out)
	}
	return nil
}

// jailConfCond holds when the settings file for a ujail that drops the environment has settings
// exactly when this ujail drops it (want "running"; with another ujail it can be there, empty,
// after the installer has taken the used token out of it), or is not there at all (want "stopped").
func jailConfCond(want string) string {
	if want == "stopped" {
		return `[ ! -e /var/run/cloudme-test-jail.conf ]`
	}
	return `if grep -q 'import environment variable' /sbin/ujail; then [ ! -s /var/run/cloudme-test-jail.conf ]; ` +
		`else ls -ln /var/run/cloudme-test-jail.conf | grep -qE '^-rw-r----- +1 +0 +377 '; fi`
}

// stepStopStart stops the service (no agent, no settings file left), starts it (the agent
// connects again, the file is there again where ujail needs it) and restarts it (the same).
func (s *scenario) stepStopStart() error {
	before, err := s.wait(fakectl.WaitQuery{Node: "nOwrtF1"}, time.Minute)
	if err != nil {
		return err
	}
	if _, err := s.sh("/etc/init.d/cloudme-test stop", 2*time.Minute); err != nil {
		return err
	}
	if err := s.waitGone(time.Minute); err != nil {
		return err
	}
	if err := s.check("no settings file after the stop", jailConfCond("stopped")); err != nil {
		return err
	}
	for _, c := range []string{"start", "restart"} {
		if _, err := s.sh("/etc/init.d/cloudme-test "+c, 2*time.Minute); err != nil {
			return err
		}
		after, err := s.waitNewSession("nOwrtF1", before.SeenUnixMs, fakectl.WaitQuery{Node: "nOwrtF1"}, 5*time.Minute)
		if err != nil {
			return fmt.Errorf("the agent did not connect again after %s: %w", c, err)
		}
		if err := s.check("the settings file after "+c, jailConfCond("running")); err != nil {
			return err
		}
		before = after
	}
	return nil
}

func (s *scenario) stepTask() error {
	if err := s.k.Task("nOwrtF1", "kOwrt1", proto.KindDNS, json.RawMessage(`{"name":"example.com"}`)); err != nil {
		return err
	}
	deadline := time.Now().Add(2 * time.Minute)
	for s.c.ResultCount("kOwrt1") == 0 {
		if time.Now().After(deadline) {
			return fmt.Errorf("no result for kOwrt1")
		}
		time.Sleep(time.Second)
	}
	if r, ok := s.c.LastResult("kOwrt1"); ok {
		s.logf("dns result: status %s %s %s", r.Status, r.Code, r.Message)
	}
	return nil
}

func (s *scenario) stepUpgrade() error {
	if _, err := s.k.Offer("nOwrtF1", s.binFile(s.o.t2), proto.PlatformOpenWrt, s.tg.Arch); err != nil {
		return err
	}
	if _, err := s.wait(fakectl.WaitQuery{Node: "nOwrtF1", Version: s.o.t2}, 10*time.Minute); err != nil {
		return fmt.Errorf("%w\n%s", err, jailHint)
	}
	return nil
}

func (s *scenario) stepRollbackFrame() error {
	if err := s.k.Rollback("nOwrtF1", s.o.t1); err != nil {
		return err
	}
	_, err := s.wait(fakectl.WaitQuery{Node: "nOwrtF1", Version: s.o.t1, UpgradeReason: "requested"}, 10*time.Minute)
	return err
}

func (s *scenario) stepAutoRollback() error {
	s.c.RejectVersion(s.o.t3, true)
	if _, err := s.k.Offer("nOwrtF1", s.binFile(s.o.t3), proto.PlatformOpenWrt, s.tg.Arch); err != nil {
		return err
	}
	_, err := s.wait(fakectl.WaitQuery{Node: "nOwrtF1", Version: s.o.t1, UpgradeReason: "no_welcome"}, 15*time.Minute)
	return err
}

// stepReload changes a setting the ways an owner really does. A bare uci commit
// does not restart the agent: the setting applies when the owner says so. What
// does is the procd reload trigger of the settings file (config.change), which
// comes from the init script's reload (a shell user) and from the commit that
// rpcd's uci object makes (the LuCI page's Save & Apply): rpcd sends config.change
// itself, so this holds for the first change after the install too. Nothing here
// runs reload_config, which would reload every other settings file as well.
func (s *scenario) stepReload() error {
	pid0, err := s.agentPid()
	if err != nil {
		return err
	}
	if _, err := s.sh("uci set cloudme-test.main.max_concurrency=2; uci commit cloudme-test", time.Minute); err != nil {
		return err
	}
	time.Sleep(10 * time.Second)
	pid1, err := s.agentPid()
	if err != nil {
		return err
	}
	if pid1 != pid0 {
		return fmt.Errorf("uci commit alone restarted the agent (pid %s -> %s): settings would apply before the owner says so", pid0, pid1)
	}
	s.logf("uci commit alone: the agent keeps running (pid %s)", pid0)
	if err := s.applyRestarts("the init script's reload", "/etc/init.d/cloudme-test reload", "CMT_MAX_CONCURRENCY=2"); err != nil {
		return err
	}
	s.maxConc = "2"
	// The LuCI path. rpcd answers root on the ubus socket without a session. An image
	// without rpcd has no LuCI page to apply from; one that has it must show the uci object.
	if _, code, err := s.vm.Con.Run("[ -x /sbin/rpcd ]", time.Minute); err != nil {
		return err
	} else if code != 0 {
		s.logf("rpcd is not installed on this image: the LuCI apply path is not checked")
		return nil
	}
	if err := s.check("rpcd offers its uci object", "ubus -t 60 wait_for uci"); err != nil {
		return err
	}
	if err := s.applyRestarts("rpcd uci commit (what LuCI's apply calls)",
		`ubus call uci set '{"config":"cloudme-test","section":"main","values":{"max_concurrency":"3"}}' && `+
			`ubus call uci commit '{"config":"cloudme-test"}'`,
		"CMT_MAX_CONCURRENCY=3"); err != nil {
		return err
	}
	s.maxConc = "3"
	return nil
}

// applyRestarts runs cmd, a way of applying settings, and checks that it made the
// service start a new agent process (a new session of the node, a different pid)
// that runs with env.
func (s *scenario) applyRestarts(what, cmd, env string) error {
	before, err := s.wait(fakectl.WaitQuery{Node: "nOwrtF1"}, time.Minute)
	if err != nil {
		return err
	}
	pid0, err := s.agentPid()
	if err != nil {
		return err
	}
	if _, err := s.sh(cmd, 2*time.Minute); err != nil {
		return err
	}
	if _, err := s.waitNewSession("nOwrtF1", before.SeenUnixMs, fakectl.WaitQuery{Node: "nOwrtF1"}, 5*time.Minute); err != nil {
		return fmt.Errorf("%s did not restart the agent: %w", what, err)
	}
	pid1, err := s.agentPid()
	if err != nil {
		return err
	}
	if pid1 == pid0 {
		return fmt.Errorf("%s: the node has a new session but the agent process is the same (pid %s)", what, pid0)
	}
	s.logf("%s: the agent restarted (pid %s -> %s)", what, pid0, pid1)
	return s.check("the agent runs with "+env, "tr '\\0' '\\n' < /proc/$(agent_pid)/environ | grep -qx "+env)
}

func (s *scenario) stepLuci() error {
	if s.o.target != "x86-64" {
		s.logf("the LuCI check runs on x86-64 only")
		return nil
	}
	add := "opkg install luci-app-cloudme-test"
	if s.format == "apk" {
		add = "apk add luci-app-cloudme-test"
	}
	if _, err := s.sh(add, 20*time.Minute); err != nil {
		return err
	}
	if err := s.check("the LuCI files are in place", "[ -f /www/luci-static/resources/view/cloudme-test/settings.js ] && "+
		"[ -f /usr/share/luci/menu.d/luci-app-cloudme-test.json ] && [ -f /usr/share/rpcd/acl.d/luci-app-cloudme-test.json ]"); err != nil {
		return err
	}
	// rpcd comes with luci-base and is not started by the install. The page reads the status
	// through the package's rpcd plugin (as the agent's user), and saves through it too.
	_, err := s.sh("/etc/init.d/rpcd restart; ubus -t 60 wait_for luci.cloudme-test && "+
		"ubus call luci.cloudme-test status | grep -q node_id", 3*time.Minute)
	return err
}

// feedOverlay returns the files of the feed that carries the packages of the upgrade version for arch,
// keyed by their path below the download directory.
func feedOverlay(dir, format string, arch proto.Arch) (map[string][]byte, error) {
	src := filepath.Join(dir, format, string(arch))
	ents, err := os.ReadDir(src)
	if err != nil {
		return nil, fmt.Errorf("no feed with the upgraded packages (run make openwrt-feeds): %w", err)
	}
	out := map[string][]byte{}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			return nil, err
		}
		out[path.Join("openwrt", format, string(arch), e.Name())] = b
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s is empty", src)
	}
	return out, nil
}

// serveFeed makes the fake center answer for the packages of dir (<format>/<arch>
// below it) in place of the files of the same names in its download directory.
func (s *scenario) serveFeed(dir string) error {
	return putFeed(s.c.PutFile, dir, s.format, s.tg.Arch)
}

// putFeed hands every file of the feed of arch in dir to put, under its path below
// the download directory.
func putFeed(put func(name string, data []byte), dir, format string, arch proto.Arch) error {
	files, err := feedOverlay(dir, format, arch)
	if err != nil {
		return err
	}
	for name, data := range files {
		put(name, data)
	}
	return nil
}

// pkgVersion is the version string the package manager shows for the agent version v.
func (s *scenario) pkgVersion(v string) string {
	if s.format == "apk" {
		return strings.TrimPrefix(v, "v") + "-r1"
	}
	return strings.TrimPrefix(v, "v") + "-1"
}

// pkgAt is a condition that holds when pkg is installed in agent version v.
func (s *scenario) pkgAt(pkg, v string) string {
	if s.format == "apk" {
		return "apk list -I " + pkg + " | grep -q '^" + pkg + "-" + s.pkgVersion(v) + " '"
	}
	return "opkg list-installed " + pkg + " | grep -qx '" + pkg + " - " + s.pkgVersion(v) + "'"
}

// stepPackageUpgrade upgrades the installed package from a feed whose packages have
// the upgrade version: settings and identity stay, the service runs again, and the node
// reconnects as itself.
func (s *scenario) stepPackageUpgrade() error {
	if err := s.check("the flash package is installed in the first version", s.pkgAt("cloudme-test-agent", s.o.t1)); err != nil {
		return err
	}
	pre, err := s.sh("md5sum /etc/cloudme-test/identity.json | cut -d' ' -f1", time.Minute)
	if err != nil {
		return err
	}
	pre = strings.TrimSpace(pre)
	before, err := s.wait(fakectl.WaitQuery{Node: "nOwrtF1"}, time.Minute)
	if err != nil {
		return err
	}
	if err := s.serveFeed(s.feedUp); err != nil {
		return err
	}
	upgrade := "opkg update && opkg upgrade cloudme-test-agent"
	if s.format == "apk" {
		upgrade = "apk update && apk upgrade cloudme-test-agent"
	}
	if _, err := s.sh(upgrade, 15*time.Minute); err != nil {
		return err
	}
	for _, c := range []struct{ what, cond string }{
		{"the package manager shows the new version", s.pkgAt("cloudme-test-agent", s.o.t2)},
		{"the package has the new version", "/usr/bin/cloudme-test-agent version | grep -qx " + s.o.t2},
		{"the setting made with --set survived", `[ "$(uci -q get cloudme-test.main.clock_wait_sec)" = 5 ]`},
		{"the setting made later survived", `[ "$(uci -q get cloudme-test.main.max_concurrency)" = ` + s.maxConc + ` ]`},
		{"center and extra CA survived", `[ -n "$(uci -q get cloudme-test.main.center)" ] && [ "$(uci -q get cloudme-test.main.extra_ca)" = /etc/cloudme-test-extra-ca.pem ]`},
		{"the identity is the same file", `[ "$(md5sum /etc/cloudme-test/identity.json | cut -d' ' -f1)" = ` + pre + ` ]`},
		{"the service is enabled", "/etc/init.d/cloudme-test enabled"},
	} {
		if err := s.check(c.what, c.cond); err != nil {
			return err
		}
	}
	// The package manager leaves the packaged settings next to the owner's changed ones
	// (cloudme-test-opkg, cloudme-test.apk-new); the removal at the end deletes them.
	if out, err := s.sh("ls /etc/config | grep cloudme | tr '\\n' ' '", time.Minute); err == nil {
		s.logf("settings files after the package upgrade: %s", out)
	}
	if _, err := s.waitNewSession("nOwrtF1", before.SeenUnixMs, fakectl.WaitQuery{Node: "nOwrtF1", Version: s.o.t2}, 5*time.Minute); err != nil {
		return fmt.Errorf("after the package upgrade the node did not reconnect as itself with %s: %w", s.o.t2, err)
	}
	if err := s.check("the service runs again", `[ -n "$(agent_pid)" ] && /etc/init.d/cloudme-test status | grep -q running`); err != nil {
		return err
	}
	// The packages of the first version are served again, so that what is installed
	// next (the RAM variant) comes from that feed, as the first install did.
	if err := s.serveFeed(s.feedFirst); err != nil {
		return err
	}
	return s.allowDownloads() // a package upgrade keeps /etc/cloudme-test, this only makes sure
}

// stepTmpInstall installs the RAM variant (it replaces the flash one) and checks that the
// jail runs the program fetched into RAM.
func (s *scenario) stepTmpInstall() error {
	if _, err := s.install("tokT", "tmp", "nOwrtT1"); err != nil {
		return err
	}
	if err := s.check("the program is in RAM only", "[ -x "+ramProgram+" ] && [ ! -e "+flashProgram+" ]"); err != nil {
		return err
	}
	if err := s.check("the RAM package is installed in the first version", s.pkgAt("cloudme-test-agent-tmp", s.o.t1)); err != nil {
		return err
	}
	return s.stepJail(ramProgram)
}

func (s *scenario) stepTmpMode() error {
	if err := s.stepTmpInstall(); err != nil {
		return err
	}
	if _, err := s.k.Offer("nOwrtT1", s.binFile(s.o.t2), proto.PlatformOpenWrt, s.tg.Arch); err != nil {
		return err
	}
	after, err := s.wait(fakectl.WaitQuery{Node: "nOwrtT1", Version: s.o.t2}, 10*time.Minute)
	if err != nil {
		return fmt.Errorf("%w\n%s", err, jailHint)
	}
	deadline := time.Now().Add(2 * time.Minute)
	for {
		if _, code, _ := s.vm.Con.Run("grep -qx VERSION="+s.o.t2+" /etc/cloudme-test/pin && grep -qx FROM="+s.o.t1+" /etc/cloudme-test/pin.back", time.Minute); code == 0 {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("pin file not updated to %s, or no record of where it came from", s.o.t2)
		}
		time.Sleep(2 * time.Second)
	}
	return s.simulateReboot(after, s.o.t2)
}

// stepBackAfterReboot takes the upgrade version back when the reboot has emptied RAM: the
// first version is not on the router any more, and the stable manifest names the version that
// is taken back. The agent fetches the first version again, and the next boot stays with it.
func (s *scenario) stepBackAfterReboot() error {
	if err := s.check("RAM has no copy of the first version", "! ls /tmp/cloudme-test/bin 2>/dev/null | grep -qF "+s.o.t1); err != nil {
		return err
	}
	if err := s.k.PublishStable(s.o.t2); err != nil {
		return err
	}
	if _, err := s.k.RollbackTo("nOwrtT1", s.binFile(s.o.t1), proto.PlatformOpenWrt, s.tg.Arch); err != nil {
		return err
	}
	after, err := s.wait(fakectl.WaitQuery{Node: "nOwrtT1", Version: s.o.t1, UpgradeReason: "requested"}, 10*time.Minute)
	if err != nil {
		return fmt.Errorf("the agent did not go back to %s: %w\n%s", s.o.t1, err, jailHint)
	}
	if err := s.check("the pin names the first version, the record the one taken back", "grep -qx VERSION="+s.o.t1+
		" /etc/cloudme-test/pin && grep -qx TAKEN="+s.o.t2+" /etc/cloudme-test/pin.back"); err != nil {
		return err
	}
	return s.simulateReboot(after, s.o.t1)
}

// failedDownloadAfter is a condition that holds when the system log has a line of the
// fetcher about a failed download after the line that holds mark.
func failedDownloadAfter(mark string) string {
	return "logread | sed -n '/" + mark + "/,$p' | grep cloudme-test | grep -q 'download of .* failed'"
}

// simulateReboot does to the RAM variant what a reboot does: the agent stops, RAM
// is empty, the service starts. The first fetch fails (the host refuses the
// connection), so the service starts its fetcher, which retries by itself and then
// starts the agent through the init script; the program it downloads is the one the
// pin file names, ver.
func (s *scenario) simulateReboot(after fakectl.SessionInfo, ver string) error {
	if _, err := s.sh("/etc/init.d/cloudme-test stop", 2*time.Minute); err != nil {
		return err
	}
	if err := s.waitGone(60 * time.Second); err != nil {
		return err
	}
	block := fmt.Sprintf("nft add table inet cmt_block && nft add chain inet cmt_block out '{ type filter hook output priority -10; }' && "+
		"nft add rule inet cmt_block out ip daddr %s reject", hostAddr)
	if _, err := s.sh(block, time.Minute); err != nil {
		return fmt.Errorf("cannot block the host: %w", err)
	}
	unblocked := false
	defer func() {
		if !unblocked {
			_, _, _ = s.vm.Con.Run("nft delete table inet cmt_block", time.Minute)
		}
	}()
	// Whatever the log said before is old news: look for the failed download after a mark.
	mark := fmt.Sprintf("cmt-harness-mark-%d", time.Now().UnixNano())
	if _, err := s.sh("logger -t cmt-harness "+mark, time.Minute); err != nil {
		return err
	}
	if _, err := s.sh("rm -rf /tmp/cloudme-test /tmp/cloudme-test-pkg; /etc/init.d/cloudme-test start", 5*time.Minute); err != nil {
		return err
	}
	if err := s.check("the service started its fetcher, not the agent",
		`[ -z "$(agent_pid)" ] && ubus call service list '{"name":"cloudme-test"}' | grep -q '"fetcher"'`); err != nil {
		return err
	}
	if _, err := s.sh("nft delete table inet cmt_block", time.Minute); err != nil {
		return err
	}
	unblocked = true
	if _, err := s.waitNewSession("nOwrtT1", after.SeenUnixMs, fakectl.WaitQuery{Node: "nOwrtT1", Version: ver}, 10*time.Minute); err != nil {
		return fmt.Errorf("the fetcher did not bring the agent back as %s: %w", ver, err)
	}
	data, err := os.ReadFile(filepath.Join(s.o.dist, "dl", s.binFile(ver)))
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	out, err := s.sh("sha256sum "+ramProgram, time.Minute)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(out, hex.EncodeToString(sum[:])) {
		return fmt.Errorf("RAM binary is not %s: %s", ver, out)
	}
	if err := s.check("the first fetch failed and the fetcher tried again", failedDownloadAfter(mark)); err != nil {
		return err
	}
	return s.check("the fetcher is gone and the agent runs in the jail", `[ -n "$(agent_pid)" ] && `+
		`! ubus call service list '{"name":"cloudme-test"}' | grep -q '"fetcher"'`)
}

// runProbe is a debugging aid: it brings the guest up like the scenario does, then
// runs the commands of file (one per line, # starts a comment) and prints what
// they say; @FILES@ and @CENTER@ stand for the URLs of the host's file server and
// of the fake center. It is how the guest's own tools are looked at before a check
// is written against them.
func (s *scenario) runProbe(file string) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if err := s.boot(); err != nil {
		return err
	}
	if err := s.stepNetwork(); err != nil {
		return err
	}
	if err := s.ensureCA(); err != nil {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.NewReplacer("@FILES@", s.filesURL, "@CENTER@", s.c.URL).Replace(line)
		out, code, err := s.vm.Con.Run(line, 10*time.Minute)
		fmt.Printf("$ %s\n%s\n[exit %d]\n", line, out, code)
		if err != nil {
			return err
		}
	}
	return nil
}
