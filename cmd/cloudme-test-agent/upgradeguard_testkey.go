//go:build cmt_testkey

package main

import (
	"errors"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"go.cloud.me/test-agent/netguard"
)

// allowLoopbackEnv, set to 1, lets a cmt_testkey build download upgrades from
// a center on the loopback address (the end-to-end tests run the fake center
// on 127.0.0.1, which the production guard refuses). It is read only here;
// builds without the cmt_testkey tag neither read it nor contain its name, and
// release builds never carry the tag.
const allowLoopbackEnv = "CMT_TEST_ALLOW_LOOPBACK_DOWNLOADS"

// allowFileName is a file of the agent's settings directory that lets a
// cmt_testkey build download upgrades from the addresses it lists, one IP or
// CIDR prefix per line (blank lines and lines starting with # are skipped). The
// QEMU OpenWrt tests need it: the virtual machine reaches the fake center at
// 10.0.2.2, an address of its own subnet that the production guard refuses. Like
// allowLoopbackEnv it is read only by this file's build.
const allowFileName = "test-allow-downloads"

// allowFileMax is the longest allow file that is read; a longer one is ignored.
const allowFileMax = 64 << 10

// upgradeChecker is the production guard plus the addresses of the test hooks:
// the loopback addresses when allowLoopbackEnv is 1, and the prefixes listed in
// allowFileName of settingsDir. The file is read at every check, so a test can
// write it after the agent has started. Nothing else is let through: every
// other address, and every address when neither hook is set, is judged by the
// production guard.
func upgradeChecker(getenv func(string) string, settingsDir string, log *slog.Logger) netguard.Checker {
	g, err := netguard.New(netguard.Options{})
	if err != nil {
		return nil
	}
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &testAllowed{inner: g, loopback: getenv(allowLoopbackEnv) == "1",
		file: filepath.Join(settingsDir, allowFileName), log: log, warned: map[string]bool{}}
}

type testAllowed struct {
	inner    netguard.Checker
	loopback bool
	file     string
	log      *slog.Logger

	mu     sync.Mutex
	warned map[string]bool // what was already complained about, so a check does not repeat it
}

func (c *testAllowed) Check(ip netip.Addr) error {
	if c.loopback && ip.IsLoopback() {
		return nil
	}
	plain := ip.Unmap() // Prefix.Contains does not match an IPv4-mapped address against an IPv4 prefix
	for _, p := range c.listed() {
		if p.Contains(plain) {
			return nil
		}
	}
	return c.inner.Check(ip)
}

// listed returns the prefixes of the allow file; none when there is no file.
func (c *testAllowed) listed() []netip.Prefix {
	f, err := os.Open(c.file)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			c.warn(c.file, "cannot read the download allow list", err)
		}
		return nil
	}
	defer f.Close()
	// One byte more than the limit: a longer file would end in the middle of a line, and
	// half an address is another address ("2001:db8::/48" cut to "2001:db8::/4"), so it
	// is refused as a whole.
	b, err := io.ReadAll(io.LimitReader(f, allowFileMax+1))
	if err != nil {
		c.warn(c.file, "cannot read the download allow list", err)
		return nil
	}
	if len(b) > allowFileMax {
		c.warn(c.file, "ignoring the download allow list: it is longer than the limit", errors.New("file too long"))
		return nil
	}
	var out []netip.Prefix
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		p, err := parseAllowed(line)
		if err != nil {
			c.warn(line, "ignoring a line of the download allow list", err)
			continue
		}
		out = append(out, p)
	}
	return out
}

func (c *testAllowed) warn(key, msg string, err error) {
	c.mu.Lock()
	seen := c.warned[key]
	c.warned[key] = true
	c.mu.Unlock()
	if !seen {
		c.log.Warn(msg, "file", c.file, "entry", key, "err", err)
	}
}

// parseAllowed reads one IP address or CIDR prefix. An IPv4-mapped IPv6 entry
// means the IPv4 prefix it spells, like the center blocklist (netguard.Options).
func parseAllowed(s string) (netip.Prefix, error) {
	var p netip.Prefix
	if strings.Contains(s, "/") {
		var err error
		if p, err = netip.ParsePrefix(s); err != nil {
			return p, err
		}
	} else {
		a, err := netip.ParseAddr(s)
		if err != nil {
			return p, err
		}
		if a.Zone() != "" {
			return p, errors.New("a zone is not allowed")
		}
		p = netip.PrefixFrom(a, a.BitLen())
	}
	if p.Addr().Is4In6() && p.Bits() >= 96 {
		p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
	}
	return p, nil
}
