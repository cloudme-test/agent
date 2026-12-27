package centerapi

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

func client(srv *httptest.Server) *Client {
	return &Client{BaseURL: srv.URL, HTTP: srv.Client(), UserAgent: "test"}
}

func TestRegister(t *testing.T) {
	var got proto.RegisterRequest
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != proto.RegisterPath {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		switch got.Token {
		case "good":
			_ = json.NewEncoder(w).Encode(proto.RegisterResponse{NodeID: "nNew1"})
		case "bad":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":"unauthorized","message":"invalid install token"}`))
		case "weird":
			_ = json.NewEncoder(w).Encode(proto.RegisterResponse{NodeID: "../etc"})
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	c := client(srv)
	ctx := context.Background()

	out, err := c.Register(ctx, proto.RegisterRequest{Token: "good", Arch: proto.ArchARMv7})
	if err != nil || out.NodeID != "nNew1" || got.Arch != proto.ArchARMv7 {
		t.Fatalf("good: %+v %v (sent %+v)", out, err, got)
	}
	_, err = c.Register(ctx, proto.RegisterRequest{Token: "bad"})
	var e *Error
	if !IsPermanent(err) || !asError(err, &e) || e.Code != "unauthorized" {
		t.Fatalf("bad token: %v", err)
	}
	if _, err := c.Register(ctx, proto.RegisterRequest{Token: "busy"}); err == nil || IsPermanent(err) {
		t.Fatalf("503 must be transient: %v", err)
	}
	if _, err := c.Register(ctx, proto.RegisterRequest{Token: "weird"}); err == nil {
		t.Fatal("invalid node ID from the center accepted")
	}
}

func TestIsPermanent(t *testing.T) {
	// These statuses are permanent whatever the body is (a CDN page included).
	for _, st := range []int{400, 401, 409, 410, 422} {
		if !IsPermanent(&Error{Status: st}) {
			t.Errorf("HTTP %d must be permanent", st)
		}
	}
	for _, st := range []int{408, 425, 429, 500, 502, 503, 504} {
		if IsPermanent(&Error{Status: st}) {
			t.Errorf("HTTP %d must be transient", st)
		}
	}
	if IsPermanent(nil) || IsPermanent(context.DeadlineExceeded) {
		t.Error("non-HTTP errors must be transient")
	}
	// 403 and 404 are permanent only with our API error body; an Error that
	// carries none of it, as from a CDN page, is transient.
	for _, st := range []int{403, 404} {
		if IsPermanent(&Error{Status: st}) {
			t.Errorf("HTTP %d without our error body must be transient", st)
		}
		if !IsPermanent(&Error{Status: st, Code: "forbidden", MessageKey: "errors.forbidden", Message: "x"}) {
			t.Errorf("HTTP %d with our error body must be permanent", st)
		}
	}
}

// A 403 or 404 from a CDN or WAF in front of the center is not an answer of the
// center; it must not leave a new node in token_rejected until the next
// restart. They are permanent only when the body is the center's API error
// ({"code","message_key":"errors.<code>","message"}) with a code we know.
func TestRegisterForbiddenAndNotFoundNeedOurErrorBody(t *testing.T) {
	ours := func(code string) string {
		return `{"code":"` + code + `","message_key":"errors.` + code + `","message":"m"}`
	}
	cases := []struct {
		name      string
		status    int
		ctype     string
		body      string
		permanent bool
	}{
		{"403 token_invalid", 403, "application/json", ours("token_invalid"), true},
		{"403 forbidden", 403, "application/json", ours("forbidden"), true},
		{"403 unauthorized", 403, "application/json", ours("unauthorized"), true},
		{"403 invalid_request", 403, "application/json", ours("invalid_request"), true},
		{"403 conflict", 403, "application/json", ours("conflict"), true},
		{"403 not_found", 403, "application/json", ours("not_found"), true},
		{"404 not_found", 404, "application/json", ours("not_found"), true},
		{"404 token_invalid", 404, "application/json", ours("token_invalid"), true},
		{"403 Cloudflare-style page", 403, "text/html; charset=UTF-8",
			`<!DOCTYPE html><html><head><title>Attention Required! | Cloudflare</title></head><body>Sorry, you have been blocked</body></html>`, false},
		{"403 empty body", 403, "", ``, false},
		{"404 plain text", 404, "text/plain; charset=utf-8", "404 page not found\n", false},
		{"404 HTML", 404, "text/html", `<html>nope</html>`, false},
		{"403 unknown code", 403, "application/json", ours("waf_blocked"), false},
		{"404 unknown code", 404, "application/json", ours("rate_limited"), false},
		{"403 without message_key", 403, "application/json", `{"code":"token_invalid","message":"m"}`, false},
		{"403 message_key of another code", 403, "application/json",
			`{"code":"token_invalid","message_key":"errors.forbidden","message":"m"}`, false},
		{"403 foreign JSON", 403, "application/json", `{"error":"blocked","request_id":"abc"}`, false},
		{"403 JSON that is not an object", 403, "application/json", `["token_invalid"]`, false},
		// The other statuses are decided by the status alone.
		{"400 HTML", 400, "text/html", `<html>bad</html>`, true},
		{"401 HTML", 401, "text/html", `<html>no</html>`, true},
		{"409 plain text", 409, "text/plain", "conflict", true},
		{"429 our JSON", 429, "application/json", ours("rate_limited"), false},
		{"503 HTML", 503, "text/html", `<html>down</html>`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if c.ctype != "" {
					w.Header().Set("Content-Type", c.ctype)
				}
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()
			_, err := client(srv).Register(context.Background(), proto.RegisterRequest{Token: "t"})
			var e *Error
			if err == nil || !asError(err, &e) || e.Status != c.status {
				t.Fatalf("err = %v, want an HTTP %d error", err, c.status)
			}
			if got := IsPermanent(err); got != c.permanent {
				t.Fatalf("IsPermanent = %v, want %v (error %+v)", got, c.permanent, e)
			}
		})
	}
}

func TestBootstrapQueryAndValidation(t *testing.T) {
	var body string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != proto.BootstrapPath || q.Get("platform") != "openwrt" || q.Get("arch") != "mipsle_softfloat" ||
			q.Get("version") != "v1.0.0" || q.Get("channel") != "beta" {
			t.Errorf("request %s", r.URL)
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := client(srv)
	q := BootstrapQuery{Platform: proto.PlatformOpenWrt, Arch: proto.ArchMIPSLE, Version: "v1.0.0", Channel: "beta"}

	body = `{"gateways":[` +
		`{"id":"hk","url":"wss://gw-hk.cloud.me/v1/ws","region":"hk"},{"id":"eu","url":"wss://gw-eu.cloud.me/v1/ws","region":"eu"},` +
		`{"id":"us","url":"wss://gw-us.cloud.me/v1/ws","region":"us"},{"id":"sg","url":"wss://gw-sg.cloud.me/v1/ws","region":"sg"},` +
		`{"id":"la","url":"wss://gw-la.cloud.me/v1/ws","region":"la"}],"fallback_url":"wss://agent.cloud.me/v1/ws"}`
	b, err := c.Bootstrap(context.Background(), q)
	if err != nil || len(b.Gateways) != 5 || b.Gateways[4].ID != "la" {
		t.Fatalf("good: %+v %v", b, err)
	}
	for name, bad := range map[string]string{
		"ws scheme": `{"gateways":[{"id":"hk","url":"ws://gw/v1/ws","region":"a"}],"fallback_url":"wss://a/v1/ws"}`,
		"https fb":  `{"gateways":[],"fallback_url":"https://agent.cloud.me"}`,
		"not json":  `<html>`,
		// A bad gateway entry rejects the whole bootstrap, a good upgrade offer
		// included (the center validates its entries by the same rules).
		"bad gateway with upgrade": `{"gateways":[{"id":"hk","url":"ws://gw/v1/ws","region":"a"}],"fallback_url":"wss://a/v1/ws",` +
			`"min_agent_version":"v1.0.0"}`,
		// A URL without a hostname (only a port) is not a gateway.
		"gateway no hostname":  `{"gateways":[{"id":"hk","url":"wss://:443/v1/ws","region":"hk"}],"fallback_url":"wss://a/v1/ws"}`,
		"fallback no hostname": `{"gateways":[],"fallback_url":"wss://:443/"}`,
		"gateway credentials":  `{"gateways":[{"id":"hk","url":"wss://u:p@gw/v1/ws","region":"hk"}],"fallback_url":"wss://a/v1/ws"}`,
		// Duplicate IDs and IDs outside [0-9A-Za-z_-].
		"duplicate id": `{"gateways":[{"id":"hk","url":"wss://gw-hk.cloud.me/v1/ws","region":"hk"},` +
			`{"id":"hk","url":"wss://gw-eu.cloud.me/v1/ws","region":"eu"}],"fallback_url":"wss://a/v1/ws"}`,
		"empty id":        `{"gateways":[{"id":"","url":"wss://gw/v1/ws","region":"hk"}],"fallback_url":"wss://a/v1/ws"}`,
		"id with slash":   `{"gateways":[{"id":"../hk","url":"wss://gw/v1/ws","region":"hk"}],"fallback_url":"wss://a/v1/ws"}`,
		"id with space":   `{"gateways":[{"id":"h k","url":"wss://gw/v1/ws","region":"hk"}],"fallback_url":"wss://a/v1/ws"}`,
		"id with newline": `{"gateways":[{"id":"hk\n","url":"wss://gw/v1/ws","region":"hk"}],"fallback_url":"wss://a/v1/ws"}`,
		"id with dot":     `{"gateways":[{"id":"hk.1","url":"wss://gw/v1/ws","region":"hk"}],"fallback_url":"wss://a/v1/ws"}`,
		"id non-ascii":    `{"gateways":[{"id":"香港","url":"wss://gw/v1/ws","region":"hk"}],"fallback_url":"wss://a/v1/ws"}`,
		"id 33 bytes":     `{"gateways":[{"id":"` + strings.Repeat("a", 33) + `","url":"wss://gw/v1/ws","region":"hk"}],"fallback_url":"wss://a/v1/ws"}`,
	} {
		body = bad
		if _, err := c.Bootstrap(context.Background(), q); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	gateways := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = fmt.Sprintf(`{"id":"g%02d","url":"wss://gw%02d.cloud.me/v1/ws","region":"hk"}`, i, i)
		}
		return `{"gateways":[` + strings.Join(parts, ",") + `],"fallback_url":"wss://a/v1/ws"}`
	}
	body = gateways(32)
	if b, err := c.Bootstrap(context.Background(), q); err != nil || len(b.Gateways) != 32 {
		t.Errorf("32 gateways: %d %v", len(b.Gateways), err)
	}
	body = gateways(33)
	if _, err := c.Bootstrap(context.Background(), q); err == nil {
		t.Error("33 gateways accepted")
	}
	// A 32-byte ID with every allowed character class is fine.
	body = `{"gateways":[{"id":"` + strings.Repeat("aZ0_-", 6) + `aZ","url":"wss://gw/v1/ws","region":"hk"}],"fallback_url":"wss://a/v1/ws"}`
	if _, err := c.Bootstrap(context.Background(), q); err != nil {
		t.Errorf("32-byte ID with [0-9A-Za-z_-] rejected: %v", err)
	}
}

// A bad upgrade offer or an unparsable min_agent_version does not take the
// gateway list with it (following the registry needs the list): the bad part is
// dropped with a warning in the log, the gateways and the fallback are kept.
func TestBadUpgradeOrMinVersionIsDropped(t *testing.T) {
	var body string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
	defer srv.Close()
	var logs bytes.Buffer
	c := client(srv)
	c.Log = slog.New(slog.NewTextHandler(&logs, nil))
	q := BootstrapQuery{Platform: proto.PlatformLinux, Arch: proto.ArchAMD64, Version: "v1.0.0", Channel: "stable"}
	const gws = `"gateways":[{"id":"hk","url":"wss://gw-hk.cloud.me/v1/ws","region":"hk"}],"fallback_url":"wss://agent.cloud.me/v1/ws"`
	for name, tc := range map[string]struct {
		doc, warn string
		minKept   bool
	}{
		"rollback offer": {`{` + gws + `,"min_agent_version":"v1.2.0","upgrade":{"version":"v2.0.0","channel":"stable","url":"https://www.cloud.me/dl/a","sha256":"` + strings.Repeat("ab", 32) + `","signature":"x","size":1,"rollback":true}}`, "upgrade", true},
		"invalid offer":  {`{` + gws + `,"min_agent_version":"v1.2.0","upgrade":{"version":"latest","channel":"","url":"","sha256":"","signature":"","size":0}}`, "upgrade", true},
		"min version":    {`{` + gws + `,"min_agent_version":"latest"}`, "min_agent_version", false},
		"both bad":       {`{` + gws + `,"min_agent_version":"1.x","upgrade":{"version":"v2.0.0","channel":"","url":"","sha256":"","signature":"","size":0,"rollback":true}}`, "min_agent_version", false},
	} {
		logs.Reset()
		body = tc.doc
		b, err := c.Bootstrap(context.Background(), q)
		if err != nil {
			t.Errorf("%s: rejected: %v", name, err)
			continue
		}
		if len(b.Gateways) != 1 || b.Gateways[0].ID != "hk" || b.FallbackURL != "wss://agent.cloud.me/v1/ws" || b.Upgrade != nil {
			t.Errorf("%s: bootstrap = %+v, want the gateways and fallback without the offer", name, b)
		}
		if (b.MinAgentVersion == "v1.2.0") != tc.minKept || (!tc.minKept && b.MinAgentVersion != "") {
			t.Errorf("%s: min_agent_version = %q", name, b.MinAgentVersion)
		}
		if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), tc.warn) {
			t.Errorf("%s: log = %q, want a warning about %s", name, logs.String(), tc.warn)
		}
	}

	// ValidateBootstrap itself reports what it dropped.
	in := proto.Bootstrap{Gateways: []proto.GatewayInfo{{ID: "hk", URL: "wss://gw-hk.cloud.me/v1/ws", Region: "hk"}},
		FallbackURL: "wss://agent.cloud.me/v1/ws", MinAgentVersion: "latest", Upgrade: &proto.Upgrade{Version: "v2.0.0", Rollback: true}}
	out, warnings, err := ValidateBootstrap(in)
	if err != nil || len(warnings) != 2 || out.Upgrade != nil || out.MinAgentVersion != "" || len(out.Gateways) != 1 {
		t.Fatalf("ValidateBootstrap = %+v, %q, %v", out, warnings, err)
	}
	if in.Upgrade == nil || in.MinAgentVersion != "latest" {
		t.Fatal("ValidateBootstrap modified its argument")
	}
	// A good bootstrap passes unchanged and without warnings.
	good := proto.Bootstrap{Gateways: in.Gateways, FallbackURL: in.FallbackURL, MinAgentVersion: "v1.0.0"}
	if out, warnings, err := ValidateBootstrap(good); err != nil || len(warnings) != 0 || out.MinAgentVersion != "v1.0.0" {
		t.Fatalf("good bootstrap: %+v, %q, %v", out, warnings, err)
	}
}

func TestBootstrapErrorStatuses(t *testing.T) {
	status := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`<html>nope</html>`))
	}))
	defer srv.Close()
	c := client(srv)
	q := BootstrapQuery{Platform: proto.PlatformLinux, Arch: proto.ArchAMD64, Version: "dev", Channel: "stable"}
	// A 404 page that is not the center's API error is not permanent.
	for st, permanent := range map[int]bool{404: false, 429: false, 502: false} {
		status = st
		_, err := c.Bootstrap(context.Background(), q)
		var e *Error
		if err == nil || !asError(err, &e) || e.Status != st || IsPermanent(err) != permanent {
			t.Errorf("status %d: err=%v permanent=%v", st, err, IsPermanent(err))
		}
	}
}

func TestOversizedResponseIsRejected(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"gateways":[],"fallback_url":"wss://a/v1/ws","pad":"` + strings.Repeat("x", maxBody) + `"}`))
	}))
	defer srv.Close()
	q := BootstrapQuery{Platform: proto.PlatformLinux, Arch: proto.ArchAMD64, Version: "dev", Channel: "stable"}
	if _, err := client(srv).Bootstrap(context.Background(), q); err == nil {
		t.Fatal("response over the size limit accepted")
	}
}

func TestCacheRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bootstrap.json")
	in := proto.Bootstrap{Gateways: []proto.GatewayInfo{{ID: "sg", URL: "wss://gw-sg.cloud.me/v1/ws", Region: "sg"}},
		FallbackURL: "wss://agent.cloud.me/v1/ws"}
	if err := SaveCache(p, in); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("cache mode %v, want 0600", st.Mode().Perm())
	}
	out, err := LoadCache(p)
	if err != nil || len(out.Gateways) != 1 || out.Gateways[0].ID != "sg" {
		t.Fatalf("cache = %+v %v", out, err)
	}
	if _, err := LoadCache(filepath.Join(t.TempDir(), "none.json")); err == nil {
		t.Fatal("missing cache returned no error")
	}
}

func TestCacheWithoutGatewaysKeepsEmptyArray(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bootstrap.json")
	if err := SaveCache(p, proto.Bootstrap{FallbackURL: "wss://agent.cloud.me/v1/ws"}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	if !strings.Contains(string(raw), `"gateways":[]`) {
		t.Fatalf("cache must carry gateways as [], got %s", raw)
	}
}

func TestLoadCacheRejectsInvalidContent(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"corrupt": `{"gateways":[`,
		"ws url":  `{"gateways":[{"id":"hk","url":"ws://gw/v1/ws","region":"hk"}],"fallback_url":"wss://a/v1/ws"}`,
		"dup ids": `{"gateways":[{"id":"hk","url":"wss://a/v1/ws","region":"hk"},{"id":"hk","url":"wss://b/v1/ws","region":"hk"}],"fallback_url":"wss://a/v1/ws"}`,
	} {
		p := filepath.Join(dir, name+".json")
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		b, err := LoadCache(p)
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
		if len(b.Gateways) != 0 || b.FallbackURL != "" || b.Upgrade != nil {
			t.Errorf("%s: invalid cache content leaked to the caller: %+v", name, b)
		}
	}
}

// A cached bootstrap with a bad upgrade offer keeps its gateways; the offer is
// dropped (the agent never takes an offer from the cache anyway).
func TestLoadCacheDropsABadOffer(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bootstrap.json")
	content := `{"gateways":[{"id":"hk","url":"wss://gw/v1/ws","region":"hk"}],"fallback_url":"wss://a/v1/ws",` +
		`"upgrade":{"version":"v2.0.0","channel":"","url":"","sha256":"","signature":"","size":0,"rollback":true}}`
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := LoadCache(p)
	if err != nil || len(b.Gateways) != 1 || b.Upgrade != nil {
		t.Fatalf("LoadCache = %+v, %v", b, err)
	}
}

// IP-direct addresses and the certificate pin of a gateway. Addrs without a pin
// are valid (the agent never uses them); a malformed pin or address is not.
const testPin = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

func directBootstrap(addrs []string, pin string) proto.Bootstrap {
	return proto.Bootstrap{
		Gateways:    []proto.GatewayInfo{{ID: "hk", URL: "wss://gw-hk.cloud.me/v1/ws", Region: "hk", Addrs: addrs, CertPin: pin}},
		FallbackURL: "wss://agent.cloud.me/v1/ws",
	}
}

func TestValidateBootstrapDirectAddrsAndPin(t *testing.T) {
	eight := make([]string, 8)
	for i := range eight {
		eight[i] = fmt.Sprintf("203.0.113.%d:8443", i+1)
	}
	good := map[string]proto.Bootstrap{
		"ipv4 with pin":          directBootstrap([]string{"203.0.113.7:8443"}, testPin),
		"ipv6 bracketed":         directBootstrap([]string{"[2001:db8::1]:8443"}, testPin),
		"both families":          directBootstrap([]string{"203.0.113.7:8443", "[2001:db8::1]:8443"}, testPin),
		"eight addrs":            directBootstrap(eight, testPin),
		"addrs without pin":      directBootstrap([]string{"203.0.113.7:8443"}, ""),
		"pin without addrs":      directBootstrap(nil, testPin),
		"empty addrs":            directBootstrap([]string{}, testPin),
		"neither (older center)": directBootstrap(nil, ""),
		"other port":             directBootstrap([]string{"203.0.113.7:65535"}, testPin),
	}
	for name, b := range good {
		if _, _, err := ValidateBootstrap(b); err != nil {
			t.Errorf("%s: rejected: %v", name, err)
		}
	}
	bad := map[string]proto.Bootstrap{
		"nine addrs":             directBootstrap(append(append([]string{}, eight...), "203.0.113.9:8443"), testPin),
		"nine addrs without pin": directBootstrap(append(append([]string{}, eight...), "203.0.113.9:8443"), ""),
		"no port":                directBootstrap([]string{"203.0.113.7"}, testPin),
		"port zero":              directBootstrap([]string{"203.0.113.7:0"}, testPin),
		"port too large":         directBootstrap([]string{"203.0.113.7:65536"}, testPin),
		"ipv6 without brackets":  directBootstrap([]string{"2001:db8::1:8443"}, testPin),
		"ipv6 no port":           directBootstrap([]string{"[2001:db8::1]"}, testPin),
		"hostname":               directBootstrap([]string{"gw-hk.cloud.me:8443"}, testPin),
		"only a port":            directBootstrap([]string{":8443"}, testPin),
		"empty string":           directBootstrap([]string{""}, testPin),
		"ipv6 zone":              directBootstrap([]string{"[fe80::1%eth0]:8443"}, testPin),
		"path appended":          directBootstrap([]string{"203.0.113.7:8443/v1/ws"}, testPin),
		"one bad among good":     directBootstrap([]string{"203.0.113.7:8443", "bogus"}, testPin),
		"bad addr without pin":   directBootstrap([]string{"bogus"}, ""),
		"pin not base64":         directBootstrap([]string{"203.0.113.7:8443"}, "not base64!"),
		"pin 31 bytes":           directBootstrap([]string{"203.0.113.7:8443"}, base64.StdEncoding.EncodeToString(make([]byte, 31))),
		"pin 33 bytes":           directBootstrap([]string{"203.0.113.7:8443"}, base64.StdEncoding.EncodeToString(make([]byte, 33))),
		"pin 64 bytes":           directBootstrap([]string{"203.0.113.7:8443"}, base64.StdEncoding.EncodeToString(make([]byte, 64))),
		"pin without padding":    directBootstrap([]string{"203.0.113.7:8443"}, strings.TrimSuffix(testPin, "=")),
		"pin url-safe alphabet":  directBootstrap([]string{"203.0.113.7:8443"}, strings.NewReplacer("+", "-", "/", "_").Replace(base64.StdEncoding.EncodeToString(bytesFB()))),
		"pin with newline":       directBootstrap([]string{"203.0.113.7:8443"}, testPin[:20]+"\n"+testPin[20:]),
		"pin hex":                directBootstrap([]string{"203.0.113.7:8443"}, strings.Repeat("ab", 32)),
		"short pin no addrs":     directBootstrap(nil, "short"),
	}
	for name, b := range bad {
		if _, _, err := ValidateBootstrap(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The second gateway is the bad one: every gateway is checked.
	two := directBootstrap([]string{"203.0.113.7:8443"}, testPin)
	two.Gateways = append(two.Gateways, proto.GatewayInfo{ID: "eu", URL: "wss://gw-eu.cloud.me/v1/ws", Region: "eu",
		Addrs: []string{"nope"}, CertPin: testPin})
	if _, _, err := ValidateBootstrap(two); err == nil {
		t.Error("a bad address on the second gateway was accepted")
	}
}

// bytesFB is a 32-byte value whose standard base64 has '+' and '/', so the
// url-safe spelling differs from the standard one.
func bytesFB() []byte {
	b := make([]byte, 32)
	for i := range b {
		b[i] = 0xfb
		if i%2 == 1 {
			b[i] = 0xff
		}
	}
	return b
}

func TestBootstrapRejectsBadDirectFields(t *testing.T) {
	var body string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
	defer srv.Close()
	c := client(srv)
	q := BootstrapQuery{Platform: proto.PlatformLinux, Arch: proto.ArchAMD64, Version: "v1.0.0", Channel: "stable"}
	gw := func(extra string) string {
		return `{"gateways":[{"id":"hk","url":"wss://gw-hk.cloud.me/v1/ws","region":"hk"` + extra + `}],"fallback_url":"wss://agent.cloud.me/v1/ws"}`
	}
	body = gw(`,"addrs":["203.0.113.7:8443","[2001:db8::1]:8443"],"cert_pin":"` + testPin + `"`)
	b, err := c.Bootstrap(context.Background(), q)
	if err != nil || len(b.Gateways[0].Addrs) != 2 || b.Gateways[0].CertPin != testPin {
		t.Fatalf("good direct fields: %+v %v", b, err)
	}
	for name, doc := range map[string]string{
		"bad addr": gw(`,"addrs":["bogus"],"cert_pin":"` + testPin + `"`),
		"bad pin":  gw(`,"addrs":["203.0.113.7:8443"],"cert_pin":"abc"`),
	} {
		body = doc
		if _, err := c.Bootstrap(context.Background(), q); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCacheKeepsDirectAddrsAndPin(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bootstrap.json")
	in := directBootstrap([]string{"203.0.113.7:8443", "[2001:db8::1]:8443"}, testPin)
	if err := SaveCache(p, in); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	if !strings.Contains(string(raw), `"addrs":["203.0.113.7:8443","[2001:db8::1]:8443"]`) || !strings.Contains(string(raw), `"cert_pin":"`+testPin+`"`) {
		t.Fatalf("cache file lacks addrs or cert_pin: %s", raw)
	}
	out, err := LoadCache(p)
	if err != nil {
		t.Fatal(err)
	}
	g := out.Gateways[0]
	if len(g.Addrs) != 2 || g.Addrs[0] != "203.0.113.7:8443" || g.Addrs[1] != "[2001:db8::1]:8443" || g.CertPin != testPin {
		t.Fatalf("cache lost the IP-direct fields: %+v", g)
	}
}

func TestLoadCacheRejectsBadDirectFields(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"bad addr": `{"gateways":[{"id":"hk","url":"wss://gw/v1/ws","region":"hk","addrs":["bogus"],"cert_pin":"` + testPin + `"}],"fallback_url":"wss://a/v1/ws"}`,
		"bad pin":  `{"gateways":[{"id":"hk","url":"wss://gw/v1/ws","region":"hk","addrs":["203.0.113.7:8443"],"cert_pin":"abc"}],"fallback_url":"wss://a/v1/ws"}`,
	} {
		p := filepath.Join(dir, name+".json")
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		b, err := LoadCache(p)
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
		if len(b.Gateways) != 0 {
			t.Errorf("%s: invalid cache content leaked to the caller: %+v", name, b)
		}
	}
}

func asError(err error, target **Error) bool {
	e, ok := err.(*Error)
	if ok {
		*target = e
	}
	return ok
}

// CheckClock reads the center's Date over verified HTTPS and confirms only a local clock
// within MaxClockSkew of it, at both ends of the request; any status of the answer will do.
func TestCheckClock(t *testing.T) {
	var date atomic.Value  // the Date the server sends ("" for none)
	var extra atomic.Value // one more header "Name: value", or ""
	var path atomic.Value
	extra.Store("")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path.Store(r.URL.Path + "?" + r.URL.RawQuery)
		if e := extra.Load().(string); e != "" {
			k, v, _ := strings.Cut(e, ": ")
			w.Header().Set(k, v)
		}
		if d := date.Load().(string); d != "" {
			w.Header()["Date"] = []string{d}
		} else {
			w.Header()["Date"] = nil // net/http adds none then
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client(), UserAgent: "t"}
	q := BootstrapQuery{Platform: proto.PlatformOpenWrt, Arch: proto.ArchARM64, Version: "v1.1.0", Channel: "stable"}
	center := time.Date(2026, 12, 7, 3, 0, 0, 0, time.UTC)
	date.Store(center.Format(http.TimeFormat))
	at := func(t0, t1 time.Time) func() time.Time {
		n := 0
		return func() time.Time {
			n++
			if n == 1 {
				return t0
			}
			return t1
		}
	}
	for _, c2 := range []struct {
		name   string
		t0, t1 time.Time
		ok     bool
	}{
		{"same second", center.Add(200 * time.Millisecond), center.Add(400 * time.Millisecond), true},
		{"9 s behind (at most 10 s off)", center.Add(-9 * time.Second), center.Add(-8 * time.Second), true},
		{"just over 9 s behind", center.Add(-9*time.Second - time.Millisecond), center.Add(-8 * time.Second), false},
		{"10 s ahead (at most 10 s off)", center.Add(9 * time.Second), center.Add(10 * time.Second), true},
		{"just over 10 s ahead", center.Add(9 * time.Second), center.Add(10*time.Second + time.Millisecond), false},
		{"11 s behind", center.Add(-11 * time.Second), center.Add(-10 * time.Second), false},
		{"12 s ahead", center.Add(12 * time.Second), center.Add(12 * time.Second), false},
		{"an hour ahead", center.Add(time.Hour), center.Add(time.Hour), false},
		{"a slow round trip", center.Add(-9 * time.Second), center.Add(12 * time.Second), false},
		{"the clock went back", center.Add(time.Second), center, false},
	} {
		err := c.CheckClock(context.Background(), q, at(c2.t0, c2.t1))
		if (err == nil) != c2.ok {
			t.Errorf("%s: err %v, want ok %v", c2.name, err, c2.ok)
		}
	}
	if p := path.Load().(string); !strings.HasPrefix(p, proto.BootstrapPath+"?") || !strings.Contains(p, "platform=openwrt") {
		t.Errorf("request %s, want the bootstrap request", p)
	}
	// no Date, or one that does not parse
	now := func() time.Time { return center }
	for _, d := range []string{"", "yesterday"} {
		date.Store(d)
		if err := c.CheckClock(context.Background(), q, now); err == nil {
			t.Errorf("Date %q confirmed the clock", d)
		}
	}
	// an answer from a cache may carry an old Date: not used; a cache miss is fine
	date.Store(center.Format(http.TimeFormat))
	for e, ok := range map[string]bool{"Age: 0": false, "Age: 30": false, "Cf-Cache-Status: HIT": false,
		"Cf-Cache-Status: stale": false, "Cf-Cache-Status: MISS": true, "Cf-Cache-Status: DYNAMIC": true} {
		extra.Store(e)
		if err := c.CheckClock(context.Background(), q, now); (err == nil) != ok {
			t.Errorf("%s: err %v, want ok %v", e, err, ok)
		}
	}
	extra.Store("")
	// a client that does not verify the certificate: the answer is not believed
	insecure := &Client{BaseURL: srv.URL, UserAgent: "t",
		HTTP: &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}}
	if err := insecure.CheckClock(context.Background(), q, now); err == nil || !strings.Contains(err.Error(), "verified") {
		t.Errorf("an unverified connection: %v", err)
	}
	// a server whose certificate is not verified (another CA): no answer is believed
	other := &Client{BaseURL: srv.URL, HTTP: &http.Client{}, UserAgent: "t"}
	if err := other.CheckClock(context.Background(), q, now); err == nil {
		t.Error("an unverified server confirmed the clock")
	}
	// plain http is never asked
	plain := &Client{BaseURL: strings.Replace(srv.URL, "https://", "http://", 1), HTTP: srv.Client(), UserAgent: "t"}
	if err := plain.CheckClock(context.Background(), q, now); err == nil {
		t.Error("plain http confirmed the clock")
	}
}

// What the center names as a gateway is asked for /v1/ws and nothing else. An entry
// with another path or a query is left out, and the rest of the list counts.
func TestGatewaysHaveTheirPath(t *testing.T) {
	list := func(urls ...string) proto.Bootstrap {
		b := proto.Bootstrap{FallbackURL: "wss://agent.example.com/v1/ws"}
		for i, u := range urls {
			b.Gateways = append(b.Gateways, proto.GatewayInfo{ID: fmt.Sprintf("gw%d", i), URL: u})
		}
		return b
	}
	in := list("wss://gw0.example.com/v1/ws", "wss://gw1.example.com/admin/reboot", "wss://gw2.example.com/v1/ws?do=reboot",
		"wss://gw3.example.com:8443/center/v1/ws", "wss://gw4.example.com/x/../v1/ws", "wss://gw5.example.com/v1/ws#x", "wss://gw6.example.com",
		"wss://gw7.example.com/a%2f..%2fv1/ws", "wss://gw8.example.com/v1/ws?")
	got, warnings, err := ValidateBootstrap(in)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, g := range got.Gateways {
		ids = append(ids, g.ID)
	}
	if !slices.Equal(ids, []string{"gw0", "gw3"}) || len(warnings) != 7 || got.FallbackURL != in.FallbackURL {
		t.Errorf("kept %v, fallback %q, warnings %q", ids, got.FallbackURL, warnings)
	}
	if len(in.Gateways) != 9 {
		t.Error("the list that was given is changed")
	}
	in = list("wss://gw0.example.com/v1/ws")
	in.FallbackURL = "wss://agent.example.com/api/delete"
	if got, warnings, err = ValidateBootstrap(in); err != nil || got.FallbackURL != "" || len(warnings) != 1 || len(got.Gateways) != 1 {
		t.Errorf("another fallback: %+v, %q, %v", got, warnings, err)
	}
}
