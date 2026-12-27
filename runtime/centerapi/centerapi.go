// Package centerapi talks to the center's agent endpoints over HTTPS: register
// with an install token and fetch the bootstrap (gateway list, upgrades).
package centerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/fsutil"
	"go.cloud.me/test-agent/runtime/gwselect"
	"go.cloud.me/test-agent/runtime/identity"
	"go.cloud.me/test-agent/version"
)

const maxBody = 256 << 10

// Client calls the center. BaseURL is e.g. "https://www.cloud.me". Log gets
// the warnings about the parts of a bootstrap that were dropped (see
// ValidateBootstrap); nil discards them.
type Client struct {
	BaseURL   string
	HTTP      *http.Client
	UserAgent string
	Log       *slog.Logger
}

// Error is a non-200 answer of the center. Code, MessageKey and Message are
// those of the body when it is JSON; a CDN or WAF page leaves them empty.
type Error struct {
	Status     int
	Code       string
	MessageKey string
	Message    string
}

func (e *Error) Error() string {
	return fmt.Sprintf("center: HTTP %d %s %s", e.Status, e.Code, e.Message)
}

// apiCodes is the allowlist of the codes in the center's API error body that
// this agent recognises as a refusal by the center itself (the register endpoint
// answers 400 invalid_request, 401 unauthorized, 409 conflict and 500
// internal). A body with any other code, or none, is not trusted to be the
// center's: see IsPermanent.
var apiCodes = map[string]bool{
	"token_invalid":   true,
	"unauthorized":    true,
	"forbidden":       true,
	"not_found":       true,
	"invalid_request": true,
	"conflict":        true,
}

// fromCenter reports whether e carries the center's API error body, the shape
// {"code","message_key","message"} with message_key == "errors." + code, and a
// code from apiCodes.
func (e *Error) fromCenter() bool {
	return apiCodes[e.Code] && e.MessageKey == "errors."+e.Code
}

// IsPermanent reports whether retrying cannot help (bad, expired or used token,
// unknown node). Network errors, 429 and 5xx are transient.
//
// 403 and 404 are permanent only when the body is the center's API error with a
// code we know: a CDN or WAF in front of the center answers 403 or 404 with a
// page of its own, which says nothing about the token and may pass, and a node
// that took it for a verdict would wait in token_rejected until its next
// restart. The other permanent statuses are not decided by the body.
func IsPermanent(err error) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	switch e.Status {
	case 400, 401, 409, 410, 422:
		return true
	case 403, 404:
		return e.fromCenter()
	}
	return false
}

// Register exchanges an install token for a node ID.
func (c *Client) Register(ctx context.Context, req proto.RegisterRequest) (proto.RegisterResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return proto.RegisterResponse{}, err
	}
	var out proto.RegisterResponse
	if err := c.do(ctx, http.MethodPost, proto.RegisterPath, body, &out); err != nil {
		return proto.RegisterResponse{}, err
	}
	if !identity.ValidNodeID(out.NodeID) {
		return proto.RegisterResponse{}, fmt.Errorf("center: invalid node ID %q", out.NodeID)
	}
	return out, nil
}

// BootstrapQuery identifies the caller to the bootstrap endpoint.
type BootstrapQuery struct {
	Platform proto.Platform
	Arch     proto.Arch
	Version  string
	Channel  string
}

// Bootstrap fetches and validates the gateway list (ValidateBootstrap); the
// warnings about dropped parts go to Log.
func (c *Client) Bootstrap(ctx context.Context, q BootstrapQuery) (proto.Bootstrap, error) {
	v := url.Values{}
	v.Set(proto.QueryPlatform, string(q.Platform))
	v.Set(proto.QueryArch, string(q.Arch))
	v.Set(proto.QueryVersion, q.Version)
	v.Set(proto.QueryChannel, q.Channel)
	var b proto.Bootstrap
	if err := c.do(ctx, http.MethodGet, proto.BootstrapPath+"?"+v.Encode(), nil, &b); err != nil {
		return proto.Bootstrap{}, err
	}
	b, warnings, err := ValidateBootstrap(b)
	if err != nil {
		return proto.Bootstrap{}, err
	}
	if c.Log != nil {
		for _, w := range warnings {
			c.Log.Warn(w)
		}
	}
	return b, nil
}

// MaxClockSkew is how far the local wall clock may be from the center's for
// CheckClock to call it right.
const MaxClockSkew = 10 * time.Second

// CheckClock compares the local wall clock (now) with the center's. It sends the
// bootstrap request of q over the client's HTTPS connection, whose certificate
// and name were verified (so nobody but the center can have written the answer),
// and reads the Date header of the answer, whatever its status. The answer
// itself is discarded. Date has whole seconds: the center's clock showed
// [Date, Date+1s) at some instant between sending the request (t0, local) and
// receiving the headers (t1, local). The local clock is right when it was off by
// no more than MaxClockSkew whatever that instant was: t0 >= Date+1s-MaxClockSkew
// and t1 <= Date+MaxClockSkew. A slow round trip can therefore only fail the
// check, never make a wrong clock look right, and so can a step of the clock
// during the request (its wall and monotonic readings then disagree). An answer
// from a cache (Age, or a cache hit of Cloudflare) may carry an old Date and is
// not used; nor is one that, after redirects, did not come from the center's
// host. A local clock far off fails already in TLS (the certificate is not valid
// at that time). The error says why the clock was not confirmed.
func (c *Client) CheckClock(ctx context.Context, q BootstrapQuery, now func() time.Time) error {
	v := url.Values{}
	v.Set(proto.QueryPlatform, string(q.Platform))
	v.Set(proto.QueryArch, string(q.Arch))
	v.Set(proto.QueryVersion, q.Version)
	v.Set(proto.QueryChannel, q.Channel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+proto.BootstrapPath+"?"+v.Encode(), nil)
	if err != nil {
		return err
	}
	if req.URL.Scheme != "https" {
		return errors.New("center: the clock is only checked over https")
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Cache-Control", "no-cache")
	t0 := now()
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	t1 := now()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
	resp.Body.Close()
	if resp.TLS == nil || len(resp.TLS.VerifiedChains) == 0 {
		return errors.New("center: the answer did not come over a verified TLS connection")
	}
	if resp.Request == nil || resp.Request.URL.Scheme != "https" || !strings.EqualFold(resp.Request.URL.Host, req.URL.Host) {
		return errors.New("center: the answer did not come from the center's host")
	}
	if resp.Header.Get("Age") != "" {
		return errors.New("center: the answer came from a cache (Age)")
	}
	switch strings.ToUpper(resp.Header.Get("Cf-Cache-Status")) {
	case "HIT", "STALE", "UPDATING", "REVALIDATED":
		return errors.New("center: the answer came from a cache (Cf-Cache-Status)")
	}
	d := resp.Header.Get("Date")
	if d == "" {
		return errors.New("center: the answer has no Date")
	}
	date, err := http.ParseTime(d)
	if err != nil {
		return fmt.Errorf("center: bad Date %q", d)
	}
	// The wall clock must have run like the monotonic one during the request (no
	// step), and forward.
	wall, mono := t1.Round(0).Sub(t0.Round(0)), t1.Sub(t0)
	if wall < 0 || wall-mono > time.Second || mono-wall > time.Second {
		return errors.New("center: the local clock was set during the request")
	}
	if t0.Before(date.Add(time.Second-MaxClockSkew)) || t1.After(date.Add(MaxClockSkew)) {
		return fmt.Errorf("center: the local clock is off: the center's Date is %s, the local clock read %s to %s",
			date.UTC().Format(time.RFC3339), t0.UTC().Format(time.RFC3339Nano), t1.UTC().Format(time.RFC3339Nano))
	}
	return nil
}

// wssURL reports whether s is an absolute wss:// URL with a hostname (a bare
// port such as "wss://:443/" has none) and no credentials.
func wssURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "wss" && u.Hostname() != "" && u.User == nil
}

// gatewayPath reports whether s, a wssURL, is an address gateways have: its path ends
// in /v1/ws and nothing follows. The agent sends its request there; what the center
// names must not be a request of the center's choice to somebody else's server.
func gatewayPath(s string) bool {
	u, err := url.Parse(s)
	return err == nil && strings.HasSuffix(u.EscapedPath(), "/v1/ws") && path.Clean(u.Path) == u.Path &&
		u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

// gatewayID reports whether s is usable as a gateway ID: 1-32 bytes of
// [0-9A-Za-z_-]. IDs end up as map keys, log fields and file names.
func gatewayID(s string) bool {
	if len(s) < 1 || len(s) > 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// validateDirect checks the IP-direct fields of one gateway: at most
// gwselect.MaxDirectAddrs addresses, each "IP:port" with a non-zero port (IPv6
// in brackets), and, when present, a CertPin that is standard base64 of exactly
// 32 bytes. Addrs without a CertPin are valid; the agent never uses them.
func validateDirect(g proto.GatewayInfo) error {
	if len(g.Addrs) > gwselect.MaxDirectAddrs {
		return fmt.Errorf("center: gateway %q lists %d IP-direct addresses, at most %d are allowed", g.ID, len(g.Addrs), gwselect.MaxDirectAddrs)
	}
	for _, a := range g.Addrs {
		if _, err := gwselect.ParseDirectAddr(a); err != nil {
			return fmt.Errorf("center: gateway %q: %w", g.ID, err)
		}
	}
	if g.CertPin != "" {
		if _, err := gwselect.ParsePin(g.CertPin); err != nil {
			return fmt.Errorf("center: gateway %q: %w", g.ID, err)
		}
	}
	return nil
}

// ValidateBootstrap checks a bootstrap and returns the one the agent acts on.
//
// The gateway list decides as a whole: more than 32 gateways, an entry with a
// bad ID, URL or IP-direct field (validateDirect), a duplicate ID or a bad
// fallback URL rejects the whole bootstrap (err). The center validates its
// entries by the same rules, so it never sends one the agents refuse.
//
// An invalid upgrade offer (a rollback, or one proto.ValidateUpgrade refuses)
// or an unparsable min_agent_version is only dropped: the returned bootstrap
// has Upgrade nil or MinAgentVersion "" and warnings says what was dropped. So is a
// gateway, or a fallback, whose path is not that of a gateway (gatewayPath).
// One bad release record must not take the gateway list (and the following of
// the registry) with it. b itself is not modified.
func ValidateBootstrap(b proto.Bootstrap) (_ proto.Bootstrap, warnings []string, _ error) {
	if len(b.Gateways) > 32 {
		return proto.Bootstrap{}, nil, errors.New("center: too many gateways in bootstrap")
	}
	seen := make(map[string]bool, len(b.Gateways))
	kept := make([]proto.GatewayInfo, 0, len(b.Gateways))
	for _, g := range b.Gateways {
		if !gatewayID(g.ID) || !wssURL(g.URL) {
			return proto.Bootstrap{}, nil, fmt.Errorf("center: invalid gateway %+v", g)
		}
		if seen[g.ID] {
			return proto.Bootstrap{}, nil, fmt.Errorf("center: duplicate gateway ID %q in bootstrap", g.ID)
		}
		seen[g.ID] = true
		if err := validateDirect(g); err != nil {
			return proto.Bootstrap{}, nil, err
		}
		if !gatewayPath(g.URL) {
			warnings = append(warnings, fmt.Sprintf("center: ignoring gateway %q: %s is not the address of a gateway", g.ID, g.URL))
			continue
		}
		kept = append(kept, g)
	}
	b.Gateways = kept
	if b.FallbackURL != "" && !wssURL(b.FallbackURL) {
		return proto.Bootstrap{}, nil, fmt.Errorf("center: invalid fallback URL %q", b.FallbackURL)
	}
	if b.FallbackURL != "" && !gatewayPath(b.FallbackURL) {
		warnings = append(warnings, fmt.Sprintf("center: ignoring the fallback %s: it is not the address of a gateway", b.FallbackURL))
		b.FallbackURL = ""
	}
	if b.MinAgentVersion != "" {
		if _, err := version.Parse(b.MinAgentVersion); err != nil {
			warnings = append(warnings, fmt.Sprintf("center: ignoring the bootstrap's invalid min_agent_version: %v", err))
			b.MinAgentVersion = ""
		}
	}
	if b.Upgrade != nil {
		var err error
		if b.Upgrade.Rollback {
			err = errors.New("it is a rollback")
		} else {
			err = proto.ValidateUpgrade(*b.Upgrade)
		}
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("center: ignoring the bootstrap's invalid upgrade offer: %v", err))
			b.Upgrade = nil
		}
	}
	return b, warnings, nil
}

func (c *Client) do(ctx context.Context, method, path string, body []byte, out any) error {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return err
	}
	if len(data) > maxBody {
		return errors.New("center: response too large")
	}
	if resp.StatusCode != http.StatusOK {
		e := &Error{Status: resp.StatusCode}
		var eb struct {
			Code       string `json:"code"`
			MessageKey string `json:"message_key"`
			Message    string `json:"message"`
		}
		if json.Unmarshal(data, &eb) == nil {
			e.Code, e.MessageKey, e.Message = eb.Code, eb.MessageKey, eb.Message
		}
		return e
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("center: decode %s: %w", path, err)
	}
	return nil
}

// SaveCache stores the last good bootstrap so the agent can start while
// www.cloud.me is unreachable.
func SaveCache(path string, b proto.Bootstrap) error { return SaveCacheFrom(path, b, false) }

// centerKey is a key of the cache beside those of a Bootstrap: the center that sent it
// is in a private network (SaveCacheFrom). An older agent ignores it.
const centerKey = "center_inside"

// SaveCacheFrom is SaveCache and keeps with the list whether the center that sent it
// is in a private network: the agent then connects to gateways there, also after a
// restart while the center cannot be reached.
func SaveCacheFrom(path string, b proto.Bootstrap, inside bool) error {
	data, err := json.Marshal(b.Normalized())
	if err != nil {
		return err
	}
	if inside {
		data = append(bytes.TrimSuffix(data, []byte("}")), `,"`+centerKey+`":true}`...)
	}
	return fsutil.WriteFileAtomic(path, data, 0o600)
}

// LoadCache reads and validates a cached bootstrap (ValidateBootstrap). On any
// error the returned Bootstrap is the zero value, so an invalid cache cannot be
// used by mistake. Parts that ValidateBootstrap drops are dropped silently: the
// agent never takes an upgrade offer from the cache.
func LoadCache(path string) (proto.Bootstrap, error) {
	b, _, err := LoadCacheFrom(path)
	return b, err
}

// LoadCacheFrom is LoadCache and returns what SaveCacheFrom kept with the list.
func LoadCacheFrom(path string) (b proto.Bootstrap, inside bool, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return proto.Bootstrap{}, false, err
	}
	if err := json.Unmarshal(data, &b); err != nil {
		return proto.Bootstrap{}, false, err
	}
	var more map[string]json.RawMessage
	if err := json.Unmarshal(data, &more); err != nil {
		return proto.Bootstrap{}, false, err
	}
	b, _, err = ValidateBootstrap(b)
	if err != nil {
		return proto.Bootstrap{}, false, err
	}
	return b, string(more[centerKey]) == "true", nil
}
