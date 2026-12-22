//go:build cmt_testkey

package main

import (
	"bytes"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.cloud.me/test-agent/netguard"
)

func nogetenv(string) string { return "" }

func checkerFor(t *testing.T, dir string, getenv func(string) string) (netguard.Checker, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	c := upgradeChecker(getenv, dir, slog.New(slog.NewTextHandler(&logs, nil)))
	if c == nil {
		t.Fatal("no checker")
	}
	return c, &logs
}

func allowed(c netguard.Checker, ip string) bool {
	return c.Check(netip.MustParseAddr(ip)) == nil
}

func writeAllowFile(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, allowFileName), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Without the environment variable and without the file the checker is the
// production guard: the fake center's addresses are refused.
func TestUpgradeCheckerDefaultsToProductionGuard(t *testing.T) {
	c, logs := checkerFor(t, t.TempDir(), nogetenv)
	for _, ip := range []string{"127.0.0.1", "::1", "10.0.2.2", "172.16.1.1"} {
		if allowed(c, ip) {
			t.Errorf("%s was let through with no hook set", ip)
		}
	}
	if !allowed(c, "8.8.8.8") {
		t.Error("a public address is refused: the guard of the test build differs from the production one")
	}
	if logs.Len() != 0 {
		t.Errorf("a missing allow file is not worth a log line: %s", logs)
	}
}

func TestUpgradeCheckerLoopbackEnv(t *testing.T) {
	c, _ := checkerFor(t, t.TempDir(), func(k string) string {
		if k == allowLoopbackEnv {
			return "1"
		}
		return ""
	})
	if !allowed(c, "127.0.0.1") || !allowed(c, "::1") {
		t.Error("loopback refused although the variable is 1")
	}
	if allowed(c, "10.0.2.2") || allowed(c, "172.16.1.1") {
		t.Error("the loopback hook let a private address through")
	}
	c, _ = checkerFor(t, t.TempDir(), func(k string) string {
		if k == allowLoopbackEnv {
			return "yes"
		}
		return ""
	})
	if allowed(c, "127.0.0.1") {
		t.Error("only the value 1 switches the hook on")
	}
}

func TestUpgradeCheckerAllowFile(t *testing.T) {
	dir := t.TempDir()
	c, logs := checkerFor(t, dir, nogetenv)
	// The file is read at every check: written after the checker exists, it counts.
	writeAllowFile(t, dir, "# the virtual machine's host\n10.0.2.2/32\n\n  192.0.2.0/28  \n198.51.100.7\n2001:db8::/32\n::ffff:172.16.5.0/120\nnot-an-ip\n10.0.0.0/33\nfe80::1%eth0\n")
	for ip, want := range map[string]bool{
		"10.0.2.2": true, "192.0.2.9": true, "198.51.100.7": true, "2001:db8::5": true, "172.16.5.77": true,
		"::ffff:10.0.2.2": true, // an IPv4-mapped address means the IPv4 one
		// Only what is listed: everything else is judged by the production guard.
		"10.0.2.3": false, "10.0.2.1": false, "192.0.2.16": false, "198.51.100.8": false, "3fff::1": false,
		"172.16.6.1": false, "127.0.0.1": false, "172.16.1.1": false,
	} {
		if got := allowed(c, ip); got != want {
			t.Errorf("%s: allowed = %v, want %v", ip, got, want)
		}
	}
	if !allowed(c, "8.8.8.8") {
		t.Error("the allow list changed the verdict for a public address")
	}
	// Each bad line is reported once, however many checks look at the file.
	for _, bad := range []string{"not-an-ip", "10.0.0.0/33", "fe80::1%eth0"} {
		if n := strings.Count(logs.String(), "entry="+bad); n != 1 {
			t.Errorf("%q was reported %d times, want once:\n%s", bad, n, logs)
		}
	}
	if !strings.Contains(logs.String(), "level=WARN") {
		t.Errorf("no warning:\n%s", logs)
	}
	// Removing the file takes the exceptions away again.
	if err := os.Remove(filepath.Join(dir, allowFileName)); err != nil {
		t.Fatal(err)
	}
	if allowed(c, "10.0.2.2") {
		t.Error("10.0.2.2 is still let through after the file was removed")
	}
}

// Both hooks together, and a file that is not readable as a file.
func TestUpgradeCheckerHooksCombine(t *testing.T) {
	dir := t.TempDir()
	writeAllowFile(t, dir, "10.0.2.2\n")
	c, _ := checkerFor(t, dir, func(k string) string {
		if k == allowLoopbackEnv {
			return "1"
		}
		return ""
	})
	if !allowed(c, "127.0.0.1") || !allowed(c, "10.0.2.2") || allowed(c, "10.0.2.3") {
		t.Error("loopback variable and allow file do not add up")
	}

	bad := t.TempDir()
	if err := os.Mkdir(filepath.Join(bad, allowFileName), 0o755); err != nil { // a directory in its place
		t.Fatal(err)
	}
	c, logs := checkerFor(t, bad, nogetenv)
	if allowed(c, "10.0.2.2") {
		t.Error("an unreadable allow file let an address through")
	}
	if !strings.Contains(logs.String(), "level=WARN") {
		t.Errorf("an unreadable allow file is not reported: %s", logs)
	}
}

// A file longer than the limit is refused as a whole: reading only the first part
// would end in the middle of a line, and "3fff:0:1::/48" cut to "3fff:0:1::/4" is the
// prefix 3000::/4, which holds addresses the production guard refuses.
func TestUpgradeCheckerRefusesATooLongAllowFile(t *testing.T) {
	cut := "3fff:0:1::/4"
	// Comment lines up to the point where the limit falls inside the last address.
	filler := strings.Repeat("#", allowFileMax-len(cut)-1)
	long := "10.0.2.2\n" + filler[len("10.0.2.2\n"):] + "\n" + cut + "8\n"
	if len(long) != allowFileMax+2 {
		t.Fatalf("test file has %d bytes, want %d", len(long), allowFileMax+2)
	}
	if strings.Index(long, "\n"+cut)+1+len(cut) != allowFileMax {
		t.Fatalf("the limit does not fall after %q", cut)
	}
	dir := t.TempDir()
	writeAllowFile(t, dir, long)
	c, logs := checkerFor(t, dir, nogetenv)
	for _, ip := range []string{"3fff::1", "3fff:0:1::1", "10.0.2.2"} {
		if allowed(c, ip) {
			t.Errorf("%s was let through by a file over the limit", ip)
		}
	}
	if n := strings.Count(logs.String(), "level=WARN"); n != 1 || !strings.Contains(logs.String(), "longer than the limit") {
		t.Errorf("a file over the limit must be reported once:\n%s", logs)
	}

	// Exactly at the limit is still read, even without a final newline.
	exact := "10.0.2.2\n" + strings.Repeat("#", allowFileMax-len("10.0.2.2\n")-len("192.0.2.9")-1) + "\n192.0.2.9"
	if len(exact) != allowFileMax {
		t.Fatalf("test file has %d bytes, want %d", len(exact), allowFileMax)
	}
	writeAllowFile(t, dir, exact)
	c, logs = checkerFor(t, dir, nogetenv)
	if !allowed(c, "10.0.2.2") || !allowed(c, "192.0.2.9") || allowed(c, "3fff::1") {
		t.Error("a file of exactly the limit was not read as a whole")
	}
	if logs.Len() != 0 {
		t.Errorf("a file of exactly the limit is not worth a log line: %s", logs)
	}
}

func TestParseAllowed(t *testing.T) {
	for in, want := range map[string]string{
		"10.0.2.2": "10.0.2.2/32", "10.0.2.2/32": "10.0.2.2/32", "2001:db8::1": "2001:db8::1/128",
		"::ffff:10.0.2.0/120": "10.0.2.0/24", "::ffff:10.0.2.2": "10.0.2.2/32",
	} {
		p, err := parseAllowed(in)
		if err != nil || p.String() != want {
			t.Errorf("parseAllowed(%q) = %v, %v; want %s", in, p, err, want)
		}
	}
	for _, in := range []string{"", "x", "10.0.2.2/33", "10.0.2.2/", "fe80::1%eth0", "1.2.3"} {
		if p, err := parseAllowed(in); err == nil {
			t.Errorf("parseAllowed(%q) = %v, want an error", in, p)
		}
	}
}
