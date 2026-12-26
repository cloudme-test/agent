package proto

import (
	"net/netip"
	"net/url"
	"slices"
)

// CheckResolveIP refuses a resolve_ip of the other address family than
// ipVersion (4 or 6; 0 takes either): the request asks for a measurement over
// IPv6 at an IPv4 address or the other way round, and its result would say the
// one and be the other. The error is a *ParamError of resolve_ip.
func CheckResolveIP(p Params, ipVersion int) error {
	var ip string
	switch v := p.(type) {
	case *HTTPParams:
		ip = v.ResolveIP
	case *DoHParams:
		ip = v.ResolveIP
	case *APIParams:
		ip = v.ResolveIP
	}
	a, err := netip.ParseAddr(ip)
	if err != nil || (ipVersion != 4 && ipVersion != 6) || a.Is4() == (ipVersion == 4) {
		return nil
	}
	return perr("resolve_ip", "not an IPv%d address, and ip_version is %d", ipVersion, ipVersion)
}

// RequiredCapabilities lists the capabilities a node must report in hello to
// run a task of kind k with Task.IPVersion ipVersion (0 = any, 4 or 6) and the
// normalized params p (as returned by ParamsFor; nil means defaults). The result
// is sorted and never nil. It is the only kind → capability table of the
// project: the scheduler picks only nodes whose hello.capabilities contain all
// of them, and the agent's executor (probe.Runner.Check) refuses the task
// otherwise with code unsupported.
//
// The address family is ipVersion when it is 4 or 6, otherwise the family of an
// IP literal written in the params (target host, http resolve_ip or URL host,
// dns resolver, pollution probe_ip). With neither (ipVersion 0 and a domain
// name) no family capability is required: the node uses a family it has. The
// rules are symmetric for IPv4 and IPv6:
//
//	ping, ping_stream      family f known: ipv<f> + icmp<f>
//	tcping, tcping_stream  family f known: ipv<f>
//	http                   family f known: ipv<f>; http_version "3" adds http3
//	dns                    family of the resolver; transport tcp adds dns_tcp
//	trace, mtr             raw_socket always (ICMP answers are read from a raw
//	                       socket for every probe protocol); family f known:
//	                       ipv<f> + icmp<f>
//	pollution_probe        family of probe_ip
//	doh                    doh always; family of resolve_ip or of the URL host;
//	                       http_version "3" adds http3
//	dot                    dot always; family of the host
//	doq                    doq always; family of the host
//	tls                    tls always; family of the host
//	api                    api always; family of resolve_ip or of the URL host;
//	                       http_version "3" adds http3
func RequiredCapabilities(k Kind, ipVersion int, p Params) []Capability {
	fam := 0
	if ipVersion == 4 || ipVersion == 6 {
		fam = ipVersion
	}
	famOf := func(host string) {
		if fam != 0 || host == "" {
			return
		}
		if a, err := netip.ParseAddr(host); err == nil {
			fam = 6
			if a.Is4() {
				fam = 4
			}
		}
	}
	set := map[Capability]bool{}
	icmp := false
	switch k {
	case KindPing, KindPingStream:
		icmp = true
	case KindTrace, KindMTR:
		icmp = true
		set[CapRawSocket] = true
	case KindDoH:
		set[CapDoH] = true // also with nil params: the kind needs the code
	case KindDoT:
		set[CapDoT] = true
	case KindDoQ:
		set[CapDoQ] = true
	case KindTLS:
		set[CapTLS] = true
	case KindAPI:
		set[CapAPI] = true
	}
	switch v := p.(type) {
	case *PingParams:
		famOf(v.Host)
	case *PingStreamParams:
		famOf(v.Host)
	case *TCPingParams:
		famOf(v.Host)
	case *TCPingStreamParams:
		famOf(v.Host)
	case *TraceParams:
		famOf(v.Host)
	case *MTRParams:
		famOf(v.Host)
	case *HTTPParams:
		if v.ResolveIP != "" {
			famOf(v.ResolveIP)
		} else if u, err := url.Parse(v.URL); err == nil {
			famOf(u.Hostname())
		}
		if v.HTTPVersion == "3" {
			set[CapHTTP3] = true
		}
	case *DNSParams:
		if ap, err := netip.ParseAddrPort(v.Resolver); err == nil {
			famOf(ap.Addr().String())
		} else {
			famOf(v.Resolver)
		}
		if v.Transport == "tcp" {
			set[CapDNSTCP] = true
		}
	case *PollutionParams:
		famOf(v.ProbeIP)
	case *DoHParams:
		if v.ResolveIP != "" {
			famOf(v.ResolveIP)
		} else if u, err := url.Parse(v.URL); err == nil {
			famOf(u.Hostname())
		}
		if v.HTTPVersion == "3" {
			set[CapHTTP3] = true
		}
	case *DoTParams:
		famOf(v.Host)
	case *TLSParams:
		famOf(v.Host)
	case *APIParams:
		if v.ResolveIP != "" {
			famOf(v.ResolveIP)
		} else if u, err := url.Parse(v.URL); err == nil {
			famOf(u.Hostname())
		}
		if v.HTTPVersion == "3" {
			set[CapHTTP3] = true
		}
	}
	switch fam {
	case 4:
		set[CapIPv4] = true
		if icmp {
			set[CapICMP4] = true
		}
	case 6:
		set[CapIPv6] = true
		if icmp {
			set[CapICMP6] = true
		}
	}
	out := make([]Capability, 0, len(set))
	for c := range set {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}
