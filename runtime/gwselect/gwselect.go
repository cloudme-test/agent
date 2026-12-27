// Package gwselect orders gateways by measured latency and builds the TLS
// configuration of every connection path, including the IP-direct path with a
// pinned self-signed certificate.
package gwselect

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/proto"
)

// MaxDirectAddrs is how many IP-direct addresses one gateway may list.
const MaxDirectAddrs = 8

// rankTimeout bounds one Rank as a whole (a variable for tests). Up to 32
// gateways with 8 IP-direct addresses each, probed 16 at a time with two
// attempts of 5 s, could otherwise take minutes before the first connection
// attempt, longer than the 2-minute health window of an upgrade.
var rankTimeout = 30 * time.Second

// MaxParallelProbes is how many candidates Rank probes at the same time. With
// up to 32 gateways of MaxDirectAddrs addresses each, probing everything at once
// would be hundreds of simultaneous TLS handshakes, too many for a router.
const MaxParallelProbes = 16

// PinSize is the length in bytes of a certificate pin (SHA-256).
const PinSize = sha256.Size

// ErrPinMismatch is returned by the TLS handshake of an IP-direct connection
// whose certificate public key does not match the pinned fingerprint.
var ErrPinMismatch = errors.New("gwselect: certificate public key does not match the pinned fingerprint (pin mismatch)")

// Candidate is one place the agent may connect to.
type Candidate struct {
	ID  string
	URL string
	RTT time.Duration
	Err error // probe error; the candidate is still tried, after the good ones
	// Fallback marks agent.cloud.me behind Cloudflare; never probed.
	Fallback bool
	// Pin is the certificate pin (GatewayInfo.CertPin) of an IP-direct candidate:
	// URL is then wss://<addr>/v1/ws and the connection must be made with the
	// config from TLSFor. A domain or fallback candidate has no pin and is
	// verified normally.
	Pin string
}

// Prober measures the connection latency to a candidate.
type Prober func(ctx context.Context, c Candidate) (time.Duration, error)

// ParsePin decodes a certificate pin: standard base64 with padding, exactly
// 32 bytes (the SHA-256 of the certificate's SubjectPublicKeyInfo). Anything
// else, the empty string included, is an error.
func ParsePin(pin string) ([]byte, error) {
	if len(pin) != base64.StdEncoding.EncodedLen(PinSize) {
		return nil, fmt.Errorf("gwselect: cert pin must be %d characters of standard base64, got %d characters", base64.StdEncoding.EncodedLen(PinSize), len(pin))
	}
	b, err := base64.StdEncoding.Strict().DecodeString(pin)
	if err != nil {
		return nil, fmt.Errorf("gwselect: cert pin is not standard base64: %w", err)
	}
	if len(b) != PinSize {
		return nil, fmt.Errorf("gwselect: cert pin is %d bytes, want %d", len(b), PinSize)
	}
	return b, nil
}

// ParseDirectAddr checks one GatewayInfo.Addrs entry: "IP:port" with IPv6 in
// brackets, a non-zero port and no IPv6 zone. The result is safe to place
// between "wss://" and "/v1/ws".
func ParseDirectAddr(addr string) (netip.AddrPort, error) {
	ap, err := netip.ParseAddrPort(addr)
	if err != nil {
		return netip.AddrPort{}, fmt.Errorf("gwselect: invalid IP-direct address %q: %w", addr, err)
	}
	if ap.Port() == 0 {
		return netip.AddrPort{}, fmt.Errorf("gwselect: IP-direct address %q has port 0", addr)
	}
	if ap.Addr().Zone() != "" {
		return netip.AddrPort{}, fmt.Errorf("gwselect: IP-direct address %q has an IPv6 zone", addr)
	}
	return ap, nil
}

// TLSFor returns the TLS configuration for connecting to c. Both the latency
// prober and the session dial must use it, so there is exactly one place that
// checks pins.
//
// A domain or fallback candidate (no Pin) gets base, unchanged and not cloned
// (a nil base becomes an empty config): normal verification against the system
// roots and the host name. Callers that change the result must Clone it first.
//
// An IP-direct candidate (non-empty Pin) gets a clone of base that sends no SNI
// (ServerName empty; Go sends none for an IP literal anyway), requires TLS 1.3,
// skips chain and host name verification (the certificate is self-signed) and
// instead accepts only a leaf certificate whose SubjectPublicKeyInfo hashes to
// the pin. It also drops an ECH config list (an outer SNI would break "no SNI")
// and any client certificate. A malformed pin is an error and never yields a
// config; no path falls back to unverified TLS.
func TLSFor(base *tls.Config, c Candidate) (*tls.Config, error) {
	if c.Pin == "" {
		if base == nil {
			return &tls.Config{}, nil
		}
		return base, nil
	}
	want, err := ParsePin(c.Pin)
	if err != nil {
		return nil, err
	}
	cfg := &tls.Config{}
	if base != nil {
		cfg = base.Clone()
	}
	cfg.InsecureSkipVerify = true // replaced by the pin check in VerifyConnection below
	cfg.ServerName = ""
	cfg.MinVersion = tls.VersionTLS13
	cfg.VerifyPeerCertificate = nil // the pin is the only check; a caller hook must not depend on a CA chain
	cfg.VerifyConnection = pinCheck(want)
	// No SNI at all: an ECH config list would send an outer SNI. And the node does
	// not identify itself to a gateway it reaches by IP: no client certificate.
	cfg.EncryptedClientHelloConfigList = nil
	cfg.Certificates = nil
	cfg.GetClientCertificate = nil
	return cfg, nil
}

// pinCheck accepts a connection whose leaf certificate has the pinned public
// key. VerifyConnection runs after every handshake, resumed ones included, also
// with InsecureSkipVerify set.
func pinCheck(want []byte) func(tls.ConnectionState) error {
	return func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 || cs.PeerCertificates[0] == nil {
			return fmt.Errorf("%w: the server presented no certificate", ErrPinMismatch)
		}
		sum := sha256.Sum256(cs.PeerCertificates[0].RawSubjectPublicKeyInfo)
		if subtle.ConstantTimeCompare(sum[:], want) != 1 {
			return fmt.Errorf("%w: server key is %s", ErrPinMismatch, base64.StdEncoding.EncodeToString(sum[:]))
		}
		return nil
	}
}

// TLSProber times TCP connect plus TLS handshake to the candidate's host and
// port (443 by default) and returns the fastest of attempts tries. The TLS
// config comes from TLSFor(cfg, candidate): a nil cfg means the defaults
// (verify against the system roots) for domain candidates, and an IP-direct
// candidate is probed with the pinned config. A malformed pin fails the probe
// before any connection is made.
func TLSProber(cfg *tls.Config, timeout time.Duration, attempts int) Prober {
	return GuardedTLSProber(cfg, timeout, attempts, nil)
}

// GuardedTLSProber is TLSProber whose connections control checks before they are
// made (nil: none does).
func GuardedTLSProber(cfg *tls.Config, timeout time.Duration, attempts int, control egress.ControlFunc) Prober {
	if attempts < 1 {
		attempts = 1
	}
	return func(ctx context.Context, cand Candidate) (time.Duration, error) {
		u, err := url.Parse(cand.URL)
		if err != nil {
			return 0, err
		}
		host, port := u.Hostname(), u.Port()
		if port == "" {
			port = "443"
		}
		tc, err := TLSFor(cfg, cand)
		if err != nil {
			return 0, err
		}
		if cand.Pin == "" {
			tc = tc.Clone()
			tc.ServerName = host
		}
		best := time.Duration(-1)
		var lastErr error
		for i := 0; i < attempts; i++ {
			d, err := handshake(ctx, net.JoinHostPort(host, port), tc, timeout, control)
			if err != nil {
				lastErr = err
				continue
			}
			if best < 0 || d < best {
				best = d
			}
		}
		if best < 0 {
			return 0, lastErr
		}
		return best, nil
	}
}

func handshake(ctx context.Context, addr string, cfg *tls.Config, timeout time.Duration, control egress.ControlFunc) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	conn, err := egress.Dialer(control).DialContext(ctx, "tcp", addr)
	if err != nil {
		return 0, err
	}
	tc := tls.Client(conn, cfg)
	defer tc.Close()
	if err := tc.HandshakeContext(ctx); err != nil {
		return 0, err
	}
	return time.Since(start), nil
}

// Rank probes every candidate, at most MaxParallelProbes at a time and every
// domain before any IP-direct address, and returns them in the order the agent
// tries them. When ctx is done the probes not yet started fail with ctx's error
// and Rank returns promptly. Rank as a whole takes at most rankTimeout (30 s):
// the probes still running then are cut short like those of a cancelled ctx,
// and fail.
//
//  1. the domain URL of every gateway that answered, fastest first;
//  2. the domain URLs that did not answer, in bootstrap order;
//  3. the IP-direct addresses that answered, fastest first;
//  4. the IP-direct addresses that did not answer, in bootstrap order;
//  5. the fallback, never probed.
//
// A gateway contributes one IP-direct candidate per address only when it has a
// usable CertPin; without one (or with a malformed one) its Addrs are never
// used. Entries of Addrs that do not parse (see ParseDirectAddr) are skipped.
// An IP-direct candidate has the gateway's ID, the URL wss://<addr>/v1/ws and
// the gateway's pin in Pin.
func Rank(ctx context.Context, b proto.Bootstrap, probe Prober) []Candidate {
	ctx, cancel := context.WithTimeout(ctx, rankTimeout)
	defer cancel()
	domain := make([]Candidate, 0, len(b.Gateways))
	var direct []Candidate
	for _, g := range b.Gateways {
		domain = append(domain, Candidate{ID: g.ID, URL: g.URL})
		if _, err := ParsePin(g.CertPin); err != nil {
			continue
		}
		for _, a := range g.Addrs {
			if _, err := ParseDirectAddr(a); err != nil {
				continue
			}
			direct = append(direct, Candidate{ID: g.ID, URL: "wss://" + a + "/v1/ws", Pin: g.CertPin})
		}
	}
	// A pool of at most MaxParallelProbes workers takes the candidates in the
	// order they will be tried, domains before IP-direct addresses: a free slot
	// always goes to the next domain first, so slow IP-direct probes never delay
	// the measurement of a domain.
	queue := make([]*Candidate, 0, len(domain)+len(direct))
	for i := range domain {
		queue = append(queue, &domain[i])
	}
	for i := range direct {
		queue = append(queue, &direct[i])
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(MaxParallelProbes, len(queue)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= len(queue) {
					return
				}
				c := queue[i]
				if err := ctx.Err(); err != nil {
					c.Err = err
					continue
				}
				c.RTT, c.Err = probe(ctx, *c)
			}
		}()
	}
	wg.Wait()
	byLatency := func(list []Candidate) {
		sort.SliceStable(list, func(i, j int) bool {
			x, y := list[i], list[j]
			if (x.Err == nil) != (y.Err == nil) {
				return x.Err == nil
			}
			return x.Err == nil && x.RTT < y.RTT
		})
	}
	byLatency(domain)
	byLatency(direct)
	out := append(domain, direct...)
	if b.FallbackURL != "" {
		out = append(out, Candidate{ID: "fallback", URL: b.FallbackURL, Fallback: true})
	}
	return out
}
