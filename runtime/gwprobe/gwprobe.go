// Package gwprobe makes the short signed RTT probe connection an agent opens to
// each gateway of its list (the one of its session included), so that the
// gateway can measure the round trip to this node. The gateway measures and
// records; the agent measures and reports nothing, and it sends nothing but the
// handshake.
//
// # Wire protocol
//
// URL: proto.RTTProbePath on the gateway's listeners. For the IP-direct path it
// is wss://<addr>/v1/rtt-probe for each of the gateway's usable addresses, with
// the certificate pinned to cert_pin, no SNI and TLS 1.3, as for a session. For
// the domain path it is the gateway's url (GatewayInfo.URL) with its trailing
// /v1/ws replaced by /v1/rtt-probe, for example
// wss://gw-sg.cloud.me/v1/rtt-probe (a url that does not end in /v1/ws gets the
// path /v1/rtt-probe). The fallback (agent.cloud.me, Bootstrap.FallbackURL)
// serves no probes and is never probed. A gateway that its registry entry marks
// draining still takes probes.
//
// The transport rules are those of a session: HTTP/1.1 only, no compression,
// read limit proto.MaxFrameBytes, the agent's User-Agent. Redirects are not
// followed.
//
// Frames, with the normal proto framing and Seq numbering:
//
//  1. agent to gateway: hello, Seq 1. The content is the session hello (protocol
//     version, node ID, agent version, platform, OS, architecture, channel, CPU
//     model, memory, capabilities) EXCEPT that buffered_tasks and last_upgrade are
//     omitted.
//  2. gateway to agent: challenge (Seq 0). The gateway's measurement runs from
//     writing the challenge to reading the auth frame.
//  3. agent to gateway: auth, Seq 2: node_id, the challenge nonce and an Ed25519
//     signature over proto.ProbeAuthMessage ("cmt-rtt-probe-v1\n" + node ID +
//     "\n" + nonce), NOT over the session's proto.AuthMessage. A session
//     signature answers no probe and a probe signature logs no session in.
//
// The agent sends nothing else. After the auth it waits for the gateway's answer
// for at most 5 seconds and then closes itself. The endings:
//
//   - accepted: the gateway closes with 1000 (normal closure) and the reason
//     "probe". Any 1000 counts as success; its reason is logged at debug level.
//   - rate limited: the gateway closes with 1008 and the reason "probe rate
//     limited", without an error frame. A failure.
//   - refused: an error frame (auth_failed, node_disabled, protocol_version or
//     internal) and a close. A failure.
//
// Every failure is returned to the caller, which ignores it (debug log only, no
// retry, no backoff).
//
// # Paths
//
// The probe goes over the gateway's IP-direct listener first: every usable
// address (one that gwselect.ParseDirectAddr accepts, and only when
// GatewayInfo.CertPin is a well-formed pin) in GatewayInfo.Addrs order, and then,
// as the last resort, over the domain URL. The IP-direct listener is the gateway
// process itself, so a probe never depends on a proxy in front of the domain,
// for example a shared host's OpenResty site that does not route
// /v1/rtt-probe; the domain is for a node that cannot reach the IP-direct port.
//
// The next path is tried only when the previous attempt got no HTTP response at
// all (DNS or dial failure, a TLS failure, a pin mismatch included, or its share
// of the time ran out before any response). Any HTTP response, an established
// WebSocket or a refusal of the upgrade (503, 404, 429, a redirect), is the
// gateway's answer and is final: over IP-direct the pinned TLS proves that the
// answer came from the gateway process itself, and another path would reach the
// same gateway.
//
// A probe is NOT a session. The gateway does not register it as a session of the
// node, does not send duplicate_session to the node's live session because of
// it, and does not count it as a connection of the node. A node probes every
// gateway of its list, the one of its session included, about every 6 hours.
package gwprobe

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/gwselect"
	"go.cloud.me/test-agent/runtime/identity"
)

// DefaultTimeout bounds a whole probe when Config.Timeout is not set.
const DefaultTimeout = 10 * time.Second

// maxHelloBytes is what a gateway reads of the first frame; a hello must stay
// below it (the same limit as for a session hello).
const maxHelloBytes = 16 << 10

// sessionPath is the path of a session URL whose tail the probe path replaces.
const sessionPath = "/v1/ws"

// rateLimitedReason is the close reason (with 1008, no error frame) of a probe
// over the node's allowance.
const rateLimitedReason = "probe rate limited"

// closeWait is how long the agent waits for the gateway's close after the auth.
// A variable only so that tests need not wait five seconds.
var closeWait = 5 * time.Second

// Config describes the probes of one agent.
type Config struct {
	Identity identity.Identity
	Control  egress.ControlFunc // as session.Config.Control
	// Hello is the hello the agent would use for a session. Probe sends a copy
	// without BufferedTasks and LastUpgrade, with ProtocolVersion set, Channel
	// defaulted to stable and Capabilities nil turned into [] (the same
	// normalisation as a session's), and does not modify it.
	Hello proto.Hello
	// TLS is the base config for the connection, as for a session: the system
	// roots and the host name check for the domain URL; gwselect.TLSFor derives
	// the pinned config of the IP-direct path from it. Nil means the defaults.
	TLS       *tls.Config
	UserAgent string
	// Timeout bounds the whole probe, every attempt included; default 10 s.
	Timeout time.Duration
	Log     *slog.Logger
}

// Probe makes one probe of gateway g (see the package documentation for the
// order of the paths): over each usable IP-direct address of the gateway in
// list order, then, as the last resort, over its domain URL. The next path is
// tried only when the previous attempt got no HTTP response at all (DNS or dial
// failure, TLS failure including a pin mismatch, or its share of the time ran
// out before any response); any HTTP response, a refusal of the upgrade
// included, is the gateway's answer and ends the probe. It returns nil when the
// gateway closed the connection with a normal closure after the auth, and
// otherwise the errors of the attempts, joined. There are no other retries.
//
// The whole probe never takes longer than Timeout. Every attempt but the last
// gets an equal share of it, Timeout divided by the number of paths, so that a
// path whose packets are dropped does not use up the budget of the others; the
// last attempt gets what is left. Nothing is ever sent over an unverified
// connection: an IP-direct address is used only with a well-formed pin
// (gwselect.ParsePin), and its certificate must match it.
func Probe(ctx context.Context, c Config, g proto.GatewayInfo) error {
	if len(c.Identity.Key) != ed25519.PrivateKeySize {
		// Signing would panic after the connection is open.
		return errors.New("gwprobe: identity has no valid private key")
	}
	if c.Timeout <= 0 {
		c.Timeout = DefaultTimeout
	}
	if c.Log == nil {
		c.Log = slog.New(slog.DiscardHandler)
	}
	helloFrame, err := encodeHello(c.Hello)
	if err != nil {
		return err
	}
	domainURL, err := probeURL(g.URL)
	if err != nil {
		return err
	}
	paths := append(directCandidates(g), gwselect.Candidate{ID: g.ID, URL: domainURL})

	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	share := c.Timeout / time.Duration(len(paths))
	var errs []error
	for i, p := range paths {
		last := i == len(paths)-1
		tlsCfg, err := gwselect.TLSFor(c.TLS, p)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		actx, acancel := ctx, context.CancelFunc(func() {})
		if !last {
			actx, acancel = context.WithTimeout(ctx, share)
		}
		answered, err := run(actx, c, g.ID, p.URL, tlsCfg, helloFrame)
		acancel()
		if err == nil {
			return nil
		}
		errs = append(errs, err)
		if answered || ctx.Err() != nil {
			break
		}
		if !last {
			c.Log.Debug("probe path got no HTTP response, trying the next one", "gateway", g.ID, "err", err)
		}
	}
	return errors.Join(errs...)
}

// probeURL is the probe URL of the gateway's WebSocket URL raw: its trailing
// /v1/ws replaced by proto.RTTProbePath, or, for a path that does not end in
// /v1/ws, the path proto.RTTProbePath. Query, fragment and user information are
// dropped.
func probeURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("gwprobe: invalid gateway URL: %w", err)
	}
	if (u.Scheme != "wss" && u.Scheme != "ws") || u.Hostname() == "" {
		return "", fmt.Errorf("gwprobe: gateway URL %q is not a ws:// or wss:// URL with a host", raw)
	}
	p := proto.RTTProbePath
	if prefix, ok := strings.CutSuffix(u.Path, sessionPath); ok {
		p = prefix + proto.RTTProbePath
	}
	u.Path, u.RawPath, u.RawQuery, u.ForceQuery, u.Fragment, u.User, u.Opaque = p, "", "", false, "", nil, ""
	return u.String(), nil
}

// directCandidates lists the gateway's usable IP-direct endpoints in
// GatewayInfo.Addrs order: every address that parses (an unparsable one is
// skipped), and none at all without a well-formed pin.
func directCandidates(g proto.GatewayInfo) []gwselect.Candidate {
	if _, err := gwselect.ParsePin(g.CertPin); err != nil {
		return nil
	}
	var out []gwselect.Candidate
	for _, a := range g.Addrs {
		if _, err := gwselect.ParseDirectAddr(a); err == nil {
			out = append(out, gwselect.Candidate{ID: g.ID, URL: "wss://" + a + proto.RTTProbePath, Pin: g.CertPin})
		}
	}
	return out
}

// encodeHello builds the hello frame of a probe (Seq 1) from the session hello h.
func encodeHello(h proto.Hello) ([]byte, error) {
	h.ProtocolVersion = proto.Version
	if h.Channel == "" {
		h.Channel = proto.ChannelStable
	}
	if h.Capabilities == nil {
		h.Capabilities = []proto.Capability{}
	}
	h.BufferedTasks, h.LastUpgrade = nil, nil
	b, err := proto.Encode(proto.TypeHello, 1, h)
	if err != nil {
		return nil, fmt.Errorf("gwprobe: %w", err)
	}
	if len(b) >= maxHelloBytes {
		return nil, fmt.Errorf("gwprobe: hello is %d bytes, it must stay below %d", len(b), maxHelloBytes)
	}
	return b, nil
}

// run makes one connection to target and runs the probe on it. answered
// reports whether an HTTP response came back (the WebSocket was established, or
// the upgrade was refused): only an error without one is a reason to try the
// next path.
func run(ctx context.Context, c Config, gatewayID, target string, tlsCfg *tls.Config, helloFrame []byte) (answered bool, err error) {
	// The same transport rules as a session: the WebSocket upgrade needs HTTP/1.1,
	// and a non-nil TLS config with an empty TLSNextProto keeps net/http from
	// enabling HTTP/2. The caller's config is used as it is.
	tr := &http.Transport{TLSClientConfig: tlsCfg, DialContext: egress.DialContext(c.Control),
		TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}}
	defer tr.CloseIdleConnections() // a refused upgrade (HTTP 503) leaves a keep-alive connection behind
	header := http.Header{}
	if c.UserAgent != "" {
		header.Set("User-Agent", c.UserAgent)
	}
	// A redirect is an answer like any other refusal: it is not followed.
	client := &http.Client{Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	conn, resp, err := websocket.Dial(ctx, target, &websocket.DialOptions{
		HTTPClient:      client,
		HTTPHeader:      header,
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		if resp != nil {
			return true, fmt.Errorf("gwprobe: %s answered HTTP %d: %w", target, resp.StatusCode, err)
		}
		return false, fmt.Errorf("gwprobe: dial %s: %w", target, err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(proto.MaxFrameBytes)

	if err := conn.Write(ctx, websocket.MessageText, helloFrame); err != nil {
		return true, fmt.Errorf("gwprobe: sending hello: %w", err)
	}
	f, err := read(ctx, conn)
	if err != nil {
		return true, fmt.Errorf("gwprobe: waiting for the challenge: %w", err)
	}
	switch f.Type {
	case proto.TypeChallenge:
	case proto.TypeError:
		return true, remoteError(f)
	default:
		return true, fmt.Errorf("gwprobe: got %q, want challenge", f.Type)
	}
	ch, err := proto.Payload[proto.Challenge](f)
	if err != nil || !proto.ValidNonce(ch.Nonce) {
		return true, errors.New("gwprobe: invalid challenge") // nothing is signed for it
	}
	// Only a challenge of the gateway probed is signed: the nonce names its
	// issuer (proto.ParseNonce), and a compromised gateway must not get the
	// node's signature for another gateway's challenge.
	if _, issuer, ok := proto.ParseNonce(ch.Nonce); !ok || issuer != gatewayID {
		return true, fmt.Errorf("gwprobe: challenge of gateway %q, not of %q; not signing", issuer, gatewayID)
	}
	id := c.Identity
	// The probe's own signature, never the session's.
	auth, err := proto.Encode(proto.TypeAuth, 2, proto.Auth{NodeID: id.NodeID, Nonce: ch.Nonce,
		Signature: proto.SignProbeAuth(id.Key, id.NodeID, ch.Nonce)})
	if err != nil {
		return true, fmt.Errorf("gwprobe: %w", err)
	}
	if err := conn.Write(ctx, websocket.MessageText, auth); err != nil {
		return true, fmt.Errorf("gwprobe: sending auth: %w", err)
	}

	// Nothing more is sent. The gateway's close is the answer.
	wctx, wcancel := context.WithTimeout(ctx, closeWait)
	defer wcancel()
	_, b, err := conn.Read(wctx)
	if err == nil {
		f, derr := proto.Decode(b)
		if derr == nil && f.Type == proto.TypeError {
			return true, remoteError(f)
		}
		return true, fmt.Errorf("gwprobe: got %q after the auth, want the gateway's close", f.Type)
	}
	var ce websocket.CloseError
	switch status := websocket.CloseStatus(err); {
	case status == websocket.StatusNormalClosure:
		if errors.As(err, &ce) {
			c.Log.Debug("probe accepted", "gateway", gatewayID, "reason", ce.Reason)
		}
		return true, nil
	case status == websocket.StatusPolicyViolation && errors.As(err, &ce) && ce.Reason == rateLimitedReason:
		return true, errors.New("gwprobe: the gateway rate-limited this node's probes")
	case status != -1:
		reason := ""
		if errors.As(err, &ce) {
			reason = ce.Reason
		}
		return true, fmt.Errorf("gwprobe: gateway closed the connection with status %d (%q)", int(status), reason)
	case ctx.Err() != nil:
		return true, fmt.Errorf("gwprobe: %w", ctx.Err())
	case wctx.Err() != nil:
		return true, fmt.Errorf("gwprobe: no close from the gateway within %v after the auth", closeWait)
	}
	return true, fmt.Errorf("gwprobe: waiting for the gateway's close: %w", err)
}

func read(ctx context.Context, conn *websocket.Conn) (proto.Frame, error) {
	_, b, err := conn.Read(ctx)
	if err != nil {
		return proto.Frame{}, err
	}
	return proto.Decode(b)
}

func remoteError(f proto.Frame) error {
	e, _ := proto.Payload[proto.ErrorFrame](f)
	return fmt.Errorf("gwprobe: gateway error %s: %s", e.Code, e.Message)
}
