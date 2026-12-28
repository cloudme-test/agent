package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.cloud.me/test-agent/internal/fakectl"
	"go.cloud.me/test-agent/proto"
)

// The -old-uptime run: what a router does that has been up for weeks. ujail on OpenWrt 21.02 does
// not start its program while the uptime is between 2^31 and 2^32 ms (24.86 to 49.71 days), and in
// the same half of every further 2^32 ms. The guest's uptime is moved there: it is stopped, its
// state is saved, QEMU's clock is moved in the saved state, and the guest goes on from it, as
// after a long pause. Only the guests with a kernel and no disk do (-M virt).

const day = 24 * time.Hour

// qmpArgs lets a running QEMU be asked over a socket in the run's work directory.
func qmpArgs(work string) []string {
	return []string{"-qmp", "unix:" + filepath.Join(work, "qmp") + ",server=on,wait=off"}
}

// qmp sends commands, one after the other, and returns the last answer.
func qmp(work string, cmds ...string) (json.RawMessage, error) {
	c, err := net.Dial("unix", filepath.Join(work, "qmp"))
	if err != nil {
		return nil, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(time.Minute))
	r := bufio.NewReader(c)
	if _, err := r.ReadString('\n'); err != nil { // the greeting
		return nil, err
	}
	var last json.RawMessage
	for _, cmd := range append([]string{`{"execute":"qmp_capabilities"}`}, cmds...) {
		if _, err := c.Write([]byte(cmd + "\n")); err != nil {
			return nil, err
		}
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				return nil, err
			}
			var a struct {
				Return json.RawMessage `json:"return"`
				Error  json.RawMessage `json:"error"`
			}
			if err := json.Unmarshal(line, &a); err != nil {
				return nil, err
			}
			if a.Error != nil {
				return nil, fmt.Errorf("%s: %s", cmd, a.Error)
			}
			if a.Return != nil { // the others are events
				last = a.Return
				break
			}
		}
	}
	return last, nil
}

// moveClock adds by to the clock in a state saved by QEMU: section "timer", instance 0, version 2,
// holds cpu_ticks_offset, 8 unused bytes and cpu_clock_offset (nanoseconds, big-endian).
func moveClock(state []byte, by time.Duration) error {
	head := []byte("\x05timer\x00\x00\x00\x00\x00\x00\x00\x02")
	at := bytes.Index(state, head)
	if at < 0 || bytes.Contains(state[at+1:], head) || len(state) < at+len(head)+24 {
		return errors.New("the saved state of the guest has no clock where this harness looks for it (another QEMU?)")
	}
	b := state[at+len(head)+16:][:8]
	binary.BigEndian.PutUint64(b, binary.BigEndian.Uint64(b)+uint64(by))
	return nil
}

func (s *scenario) uptime() (time.Duration, error) {
	out, err := s.sh("cat /proc/uptime", time.Minute)
	if err != nil {
		return 0, err
	}
	sec, err := strconv.ParseFloat(strings.Fields(out + " x")[0], 64)
	return time.Duration(sec * float64(time.Second)), err
}

// forward moves the guest's uptime to up and sets its clock right again. It gets there in a few
// jumps: a guest that is busy when it is stopped may count a big one some tenths of a percent long.
func (s *scenario) forward(up time.Duration) error {
	was, err := s.uptime()
	if err != nil {
		return err
	}
	now := was
	for up-now > 5*time.Minute {
		by := up - now
		if by > time.Hour {
			by = by / 100 * 97
		}
		if err := s.jump(by); err != nil {
			return err
		}
		if now, err = s.uptime(); err != nil {
			return err
		}
	}
	if now > up+10*time.Minute {
		return fmt.Errorf("the guest is up for %v, want %v", now, up)
	}
	if _, err := s.sh(fmt.Sprintf("date -u -s @%d >/dev/null", time.Now().Unix()), time.Minute); err != nil {
		return err
	}
	s.logf("uptime moved from %.2f to %.2f days", was.Hours()/24, now.Hours()/24)
	return nil
}

// jump lets the guest go on by later.
func (s *scenario) jump(by time.Duration) error {
	file := filepath.Join(s.o.work, "state")
	if _, err := qmp(s.o.work, `{"execute":"stop"}`, `{"execute":"migrate","arguments":{"uri":"file:`+file+`"}}`); err != nil {
		return err
	}
	for i := 0; ; i++ {
		a, err := qmp(s.o.work, `{"execute":"query-migrate"}`)
		if err != nil {
			return err
		}
		if bytes.Contains(a, []byte(`"completed"`)) {
			break
		}
		if bytes.Contains(a, []byte(`"failed"`)) || i > 600 {
			return fmt.Errorf("saving the guest: %s", a)
		}
		time.Sleep(100 * time.Millisecond)
	}
	s.vm.Kill()
	<-s.vm.done
	state, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if err := moveClock(state, by); err != nil {
		return err
	}
	if err := os.WriteFile(file, state, 0o600); err != nil {
		return err
	}
	if s.vm, err = s.vm.again("-incoming", "file:"+file); err != nil {
		return err
	}
	for i := 0; ; i++ {
		a, err := qmp(s.o.work, `{"execute":"query-status"}`)
		if err == nil && !bytes.Contains(a, []byte(`"inmigrate"`)) {
			break
		}
		if i > 600 {
			return fmt.Errorf("the guest does not go on: %s %v", a, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	_, err = qmp(s.o.work, `{"execute":"cont"}`)
	return err
}

// stepOldUptime runs through the times: before the limit, after it, and after its end.
func (s *scenario) stepOldUptime() error {
	const node, f1 = "nOwrtF1", "nOwrtF1"
	old := s.o.series == "21.02"
	connected := func(q fakectl.WaitQuery, after int64) (fakectl.SessionInfo, error) {
		q.Node = node
		return s.waitNewSession(f1, after, q, 10*time.Minute)
	}
	now := func() int64 { return time.Now().UnixMilli() }
	pid := func() string { p, _ := s.agentPid(); return p }
	said := ""
	restart := func() (_ bool, err error) { // whether the agent is there again half a minute after a restart
		if said, err = s.sh("/etc/init.d/cloudme-test restart 2>&1", 2*time.Minute); err != nil {
			return false, err
		}
		time.Sleep(30 * time.Second)
		return pid() != "", nil
	}

	at := now()
	if err := s.forward(24*day + 20*time.Hour); err != nil { // 24.83 days, 32 minutes before the limit
		return err
	}
	if _, err := connected(fakectl.WaitQuery{Version: s.o.t1}, at); err != nil {
		return fmt.Errorf("before the limit: %w", err)
	}
	at = now()
	if ok, err := restart(); err != nil || !ok {
		return fmt.Errorf("before the limit the agent did not start again: %v", err)
	}
	if _, err := connected(fakectl.WaitQuery{Version: s.o.t1}, at); err != nil {
		return err
	}
	if old {
		if err := s.upgradeWaits("half an hour before the limit"); err != nil {
			return err
		}
	}

	at = now()
	if err := s.forward(24*day + 23*time.Hour); err != nil { // 24.96 days
		return err
	}
	q := fakectl.WaitQuery{Version: s.o.t1}
	if old {
		q.UpgradeReason = "router_restart" // the center hears in the next hello why the upgrade waits
	}
	if _, err := connected(q, at); err != nil {
		return fmt.Errorf("after the limit: %w", err)
	}
	if !old {
		if err := s.stepUpgrade(); err != nil {
			return err
		}
		if ok, err := restart(); err != nil || !ok {
			return fmt.Errorf("the agent did not start again: %v", err)
		}
		return s.check("no start moved the agent's directory aside", "! ls -d /tmp/cloudme-test.untrusted.* 2>/dev/null")
	}
	if err := s.upgradeWaits("after the limit"); err != nil {
		return err
	}
	// New settings do not end the agent, by the init script nor by LuCI's way.
	was := pid()
	if _, err := s.sh("uci set cloudme-test.main.max_concurrency=2; uci commit cloudme-test; /etc/init.d/cloudme-test reload; reload_config; sleep 15", 3*time.Minute); err != nil {
		return err
	}
	if p := pid(); p == "" || p != was {
		return fmt.Errorf("a reload ended the agent (pid %s, then %q)", was, p)
	}
	if err := s.check("the log says why the settings wait", "logread | grep -q 'goes on with its old settings until then'"); err != nil {
		return err
	}
	// The installer changes nothing under a node that runs.
	out, err := s.sh(s.installCmd("tokF", "flash"), 5*time.Minute)
	if err != nil {
		return err
	}
	if !strings.Contains(out, " rc=1") || !strings.Contains(out, "then run this installer again") || pid() != was {
		return fmt.Errorf("the installer over a node that runs (pid %s, then %q):\n%s", was, pid(), out)
	}
	s.logf("reload and installer left the agent alone (pid %s)", was)
	// A real restart is one the owner asks for: the agent stays away, the log says what to do, and
	// a new installation says it on the terminal.
	if ok, err := restart(); err != nil || ok {
		return fmt.Errorf("this ujail started the agent after the limit (%v): is the fault repaired there?", err)
	}
	if !strings.Contains(said, "cloudme-test: this router has been running for more than 24 days") {
		return fmt.Errorf("the restart says nothing of it on the terminal: %q", said)
	}
	// Nothing runs now: a reload takes the new settings over for the start that comes.
	if err := s.check("a reload without an agent takes the settings over", "uci set cloudme-test.main.max_concurrency=3; uci commit cloudme-test; "+
		"/etc/init.d/cloudme-test reload 2>/dev/null; grep -q \"^CMT_MAX_CONCURRENCY='3'\" /var/run/cloudme-test-jail.conf"); err != nil {
		return err
	}
	if err := s.check("the log says to restart the router", "logread | grep -q 'does not start the agent: restart the router, or update OpenWrt'"); err != nil {
		return err
	}
	if out, err = s.sh(s.installCmd("tokF", "flash"), 10*time.Minute); err != nil {
		return err
	}
	if !strings.Contains(out, " rc=0") || !strings.Contains(out, "Now restart the router, and the node starts") {
		return fmt.Errorf("the installer after the limit:\n%s", out)
	}
	s.logf("restart: the agent stays away; the installer says to restart the router")

	at = now()
	if err := s.forward(49*day + 17*time.Hour + 10*time.Minute); err != nil { // 7 minutes after 2^32 ms
		return err
	}
	if _, err := connected(fakectl.WaitQuery{Version: s.o.t1}, at); err != nil {
		return fmt.Errorf("after 49.71 days the agent did not start: %w", err)
	}
	if err := s.stepUpgrade(); err != nil { // the center offers it again after every welcome
		return fmt.Errorf("after 49.71 days: %w", err)
	}
	s.logf("after 49.71 days the agent started and took the upgrade")
	return s.check("no start moved the agent's directory aside", "! ls -d /tmp/cloudme-test.untrusted.* 2>/dev/null")
}

// upgradeWaits offers the upgrade: the agent stays as it is, connected, and says why.
func (s *scenario) upgradeWaits(when string) error {
	was, err := s.agentPid()
	if err != nil {
		return err
	}
	if _, err := s.k.Offer("nOwrtF1", s.binFile(s.o.t2), proto.PlatformOpenWrt, s.tg.Arch); err != nil {
		return err
	}
	if _, err := s.sh(`i=0; until grep -q 'the upgrade waits: ' /tmp/cloudme-test/status.json; do sleep 1; i=$((i+1)); [ $i -lt 60 ] || break; done; `+
		`grep '"connected": true' /tmp/cloudme-test/status.json && grep 'the upgrade waits: ' /tmp/cloudme-test/status.json && ! ls /tmp/cloudme-test/bin | grep agent-`, 3*time.Minute); err != nil {
		return fmt.Errorf("%s: %w", when, err)
	}
	time.Sleep(10 * time.Second)
	if p, err := s.agentPid(); err != nil || p != was {
		return fmt.Errorf("%s: the agent was ended for an upgrade (pid %s, then %s, %v)", when, was, p, err)
	}
	s.logf("%s the upgrade waits, the agent runs on (pid %s)", when, was)
	return nil
}

var virtRe = regexp.MustCompile(`^(armvirt|armsr)-`)
