package encdnsprobe

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"time"

	"go.cloud.me/test-agent/nameservers"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/probe/tlsx"
	"go.cloud.me/test-agent/proto"
)

// bootstrap records the lookup of the resolver's host name with the node's
// own resolver: the answer and the error as the resolver gave them, before the
// guard looked at them. It wraps Env.Resolver for the one netguard.Resolve
// call of a task, which makes at most one lookup.
type bootstrap struct {
	r       netguard.Resolver
	guard   netguard.Checker
	looked  bool
	answers []netip.Addr
	err     error
	look    *nameservers.Look // what of its time was waiting
}

func (b *bootstrap) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	b.answers, b.err = b.r.LookupNetIP(ctx, network, host)
	b.looked = true
	return b.answers, b.err
}

// errServerMisbehaving is the text of the *net.DNSError Go's resolver returns
// for an answer with an error code other than NXDOMAIN (SERVFAIL, REFUSED,
// ...); the error itself is not exported.
const errServerMisbehaving = "server misbehaving"

// failed sets the class of a bootstrap that ended the task (err is
// netguard.Resolve's) on res and reports whether it did:
//
//   - the lookup failed: nxdomain (the name does not exist, or has no
//     address at all), servfail (an error code), timeout; any other error (the
//     node could not ask its resolver, a local name refused before the
//     lookup) has no class;
//   - the guard refused an address of the answer: refused_fakeip when one of
//     the refused addresses is a fake-IP answer (198.18.0.0/15, a local NAT64
//     prefix: a proxy such as Clash answers so), else refused_private when one
//     is an address no public server has (private, loopback, unspecified,
//     link-local, ..., also inside an address of the node's NAT64;
//     netguard.AnswerClassOf). A public address refused
//     for any other reason than lying in the node's own networks (a policy
//     entry of the center's blocklist; the node cannot read its networks)
//     has no class. Otherwise the refused addresses are all in the node's own
//     networks (netguard.OwnNetworker: an on-link network, which holds its
//     IPv6 /64, a gateway): netguard.Resolve left them out and none of the
//     family was left (since agent 1.3.1): refused_local.
//
// The addresses of a private or fake answer are not reported: the node's own
// network may answer the name with its own (LAN) addresses. Those of a
// refused_local answer are (BootstrapIPs, at most proto.MaxBootstrapIPs):
// every one of them is public, the resolver's as its resolver gave them.
func (b *bootstrap) failed(res *proto.EncDNSResult, err error) bool {
	if b == nil || !b.looked || err == nil {
		return false
	}
	class := ""
	if b.err != nil {
		class = lookupClass(b.err)
	} else if netguard.IsBlocked(err) {
		private, fake, other, local := false, false, false, false
		own, _ := b.guard.(netguard.OwnNetworker)
		for _, a := range b.answers {
			a = a.Unmap()
			if b.guard.Check(a) == nil {
				continue // not what the guard refused
			}
			switch netguard.AnswerClassOf(b.guard, a) {
			case netguard.AnswerFakeIP:
				fake = true
			case netguard.AnswerNotGlobal:
				private = true
			default:
				if own != nil && own.OwnNetwork(a) {
					local = true
				} else {
					other = true
				}
			}
		}
		switch {
		case fake:
			class = proto.BootstrapRefusedFakeIP
		case private:
			class = proto.BootstrapRefusedPrivate
		case other:
		case local:
			class = proto.BootstrapRefusedLocal
			res.BootstrapIPs = answerIPs(b.answers)
		}
	}
	res.BootstrapClass = class
	return class != ""
}

// answerIPs is the answer as BootstrapIPs: unmapped, at most
// proto.MaxBootstrapIPs, in its order.
func answerIPs(answers []netip.Addr) []string {
	var out []string
	for _, a := range answers[:min(len(answers), proto.MaxBootstrapIPs)] {
		out = append(out, a.Unmap().String())
	}
	return out
}

// lookupClass is the class of a failed lookup, "" for an error that does not
// say what the resolver answered.
func lookupClass(err error) string {
	var de *net.DNSError
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded):
		return proto.BootstrapTimeout
	case !errors.As(err, &de):
		return ""
	case de.IsTimeout:
		return proto.BootstrapTimeout
	case de.IsNotFound:
		return proto.BootstrapNXDomain
	case de.Err == errServerMisbehaving:
		return proto.BootstrapServFail
	}
	return ""
}

// connected sets the class of a bootstrap whose answer passed the guard, once
// the first connection was tried (err is how that ended, nil when the first
// query was answered): expected when a TLS session with the address verified
// for the resolver's name (whatever failed after it), unexpected_public with
// the answer's addresses (at most proto.MaxBootstrapIPs, the order of the
// answer) when connecting or the TLS handshake failed, its certificate check
// included: the address may not be the resolver's. Only the address the
// probe chose (resolve) was tried; the others are reported for the center to
// check against the resolver's network.
//
// No class without a lookup (an IP literal, resolve_ip), for a task that was
// cancelled meanwhile, for an address the dialer's re-check refused, and for
// a server that refused the HTTP version by a TLS alert (http_version 2, a
// server without h2): it speaks TLS, which says nothing of whose it is.
func (b *bootstrap) connected(ctx context.Context, res *proto.EncDNSResult, verified bool, err error) {
	if b == nil || !b.looked {
		return
	}
	switch {
	case verified:
		res.BootstrapClass = proto.BootstrapExpected
	case err == nil, errors.Is(ctx.Err(), context.Canceled), netguard.IsBlocked(err), errors.Is(err, errNoH2),
		tlsx.IsNoApplicationProtocol(err):
	default:
		res.BootstrapClass = proto.BootstrapUnexpectedPublic
		res.BootstrapIPs = answerIPs(b.answers)
	}
}

// settle takes the waiting for the node's own name servers out of t.
func (b *bootstrap) settle(t *proto.EncDNSTiming) {
	if b != nil {
		b.look.Settle().Into(&t.DNSMs, &t.TotalMs, &t.DNSWaitMs, &t.DNSClock)
	}
}

// bootstrapFailed is the result of a task whose bootstrap ended it with a
// class (bootstrap.failed): the server without an address, the lookup's
// time, and the class.
func bootstrapFailed(res *proto.EncDNSResult, start time.Time, b *bootstrap) *proto.EncDNSResult {
	now := time.Now()
	res.Server.IP, res.Server.SNI = "", ""
	res.Timing = proto.EncDNSTiming{DNSMs: span(start, now), TotalMs: span(start, now)}
	b.settle(&res.Timing)
	return res
}
