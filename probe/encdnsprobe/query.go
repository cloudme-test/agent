package encdnsprobe

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/dnsprobe"
	"go.cloud.me/test-agent/proto"
)

const (
	ednsSize      = 1232 // the EDNS buffer size of DNS flag day 2020, as the DNS probe sends
	padBlock      = 128  // RFC 8467: queries padded to a multiple of 128 bytes
	maxEDE        = 8
	maxEDETextLen = 256
	maxNSIDLen    = 128
)

// malformed is the failure of an answer that is not a DNS answer to the query
// sent: dns_failed / dns_malformed. Made per call (Because changes it).
func malformed(format string, args ...any) error {
	return core.Failf(proto.StatusFailed, proto.CodeDNSFailed, format, args...).Because(proto.ReasonDNSMalformed)
}

// qname is the name the query asks for: q.Name rooted, or for PTR the reverse
// name of the IP literal q.Name.
func qname(q proto.EncQuery) (string, error) {
	if q.Type == "PTR" {
		if a, err := netip.ParseAddr(q.Name); err == nil {
			return dns.ReverseAddr(a.String())
		}
	}
	return dns.Fqdn(q.Name), nil
}

// newQuery builds the query for q with message ID id (0 for DoH, RFC 8484
// 4.1: cache friendly; random for DoT): RD set, CD as asked, an EDNS0 OPT
// record with a 1232-byte buffer, the DO bit, the NSID option and the padding
// option (RFC 7830) as asked. Padding fills the message up to a multiple of
// 128 bytes (RFC 8467, the block length strategy for queries).
func newQuery(q proto.EncQuery, id uint16) (*dns.Msg, []byte, error) {
	name, err := qname(q)
	if err != nil {
		return nil, nil, core.Fail(proto.StatusFailed, proto.CodeInvalidParams, err)
	}
	qtype, ok := dns.StringToType[q.Type]
	if !ok {
		return nil, nil, core.Failf(proto.StatusFailed, proto.CodeInvalidParams, "record type %q", q.Type)
	}
	m := new(dns.Msg)
	m.SetQuestion(name, qtype)
	m.Id = id
	m.RecursionDesired = true
	m.CheckingDisabled = q.CD
	opt := &dns.OPT{Hdr: dns.RR_Header{Name: ".", Rrtype: dns.TypeOPT}}
	opt.SetUDPSize(ednsSize)
	opt.SetDo(q.DO)
	if q.NSID {
		opt.Option = append(opt.Option, &dns.EDNS0_NSID{Code: dns.EDNS0NSID})
	}
	m.Extra = append(m.Extra, opt)
	wire, err := m.Pack()
	if err == nil && q.Padding {
		// The option adds 4 bytes of its own header before its content.
		n := (padBlock - (len(wire)+4)%padBlock) % padBlock
		opt.Option = append(opt.Option, &dns.EDNS0_PADDING{Padding: make([]byte, n)})
		wire, err = m.Pack()
	}
	if err != nil {
		return nil, nil, core.Fail(proto.StatusFailed, proto.CodeInternal, err)
	}
	return m, wire, nil
}

// answer checks that wire answers query — a response (QR set) to the same
// question, and with the same message ID when checkID is set (DoT; a DoH
// query has ID 0 and the HTTP exchange pairs it with its answer) — and
// converts it. Anything else fails dns_malformed. An error answer
// (FORMERR, NOTIMP, REFUSED, ...) may come without the question (QDCOUNT
// 0; a server that could not parse the query has none to echo): its rcode
// is the result. A NOERROR answer must carry the question.
func answer(wire []byte, query *dns.Msg, checkID bool) (*proto.EncDNSAnswer, error) {
	r := new(dns.Msg)
	if err := r.Unpack(wire); err != nil {
		return nil, malformed("unpack answer: %w", err)
	}
	if !r.Response {
		return nil, malformed("answer is not a response (QR not set)")
	}
	if checkID && r.Id != query.Id {
		return nil, malformed("answer ID %d, query ID %d", r.Id, query.Id)
	}
	bareError := len(r.Question) == 0 && r.Rcode != dns.RcodeSuccess
	if !bareError && (len(r.Question) != 1 || !sameQuestion(r.Question[0], query.Question[0])) {
		return nil, malformed("answer is for another question")
	}
	a := &proto.EncDNSAnswer{
		Rcode:   dnsprobe.Rcode(r),
		Flags:   flags(r.Authoritative, r.Truncated, r.RecursionDesired, r.RecursionAvailable, r.AuthenticatedData, r.CheckingDisabled),
		Answers: dnsprobe.Records(r.Answer),
		Bytes:   len(wire),
	}
	if opt := r.IsEdns0(); opt != nil {
		for _, o := range opt.Option {
			switch v := o.(type) {
			case *dns.EDNS0_EDE:
				if len(a.EDE) < maxEDE {
					a.EDE = append(a.EDE, proto.EDE{Code: int(v.InfoCode), Text: printable(v.ExtraText, maxEDETextLen)})
				}
			case *dns.EDNS0_NSID:
				a.NSID = nsid(v.Nsid)
			case *dns.EDNS0_PADDING:
				a.Padded = true
			}
		}
	}
	return a, nil
}

// sameQuestion compares two questions; the name ignores case (a server may
// echo it in another case, RFC 4343). miekg writes every byte outside
// printable ASCII as an escape, so EqualFold folds ASCII only here.
func sameQuestion(a, b dns.Question) bool {
	return a.Qtype == b.Qtype && a.Qclass == b.Qclass && strings.EqualFold(a.Name, b.Name)
}

// flags lists the header bits that are set, in the order of
// proto.EncDNSAnswer.Flags: aa tc rd ra ad cd.
func flags(bits ...bool) []string {
	names := [...]string{"aa", "tc", "rd", "ra", "ad", "cd"}
	out := []string{}
	for i, set := range bits {
		if set {
			out = append(out, names[i])
		}
	}
	return out
}

// printable keeps the printable runes of s (strconv.IsPrint: no control or
// format characters, invalid UTF-8 dropped), cut to at most max bytes on a
// rune boundary.
func printable(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		if r == utf8.RuneError || !strconv.IsPrint(r) {
			continue
		}
		if b.Len()+len(string(r)) > max {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// escaped writes s as the DNS presentation format writes what is not
// printable: every byte of a rune that is not printable (strconv.IsPrint: no
// control, format or bidi characters), and every byte that is not valid
// UTF-8, as \DDD; a backslash stays as it is (a JSON API writes escapes of
// its own). Nothing is dropped, so two answers that differ stay different.
func escaped(s string) string {
	var b strings.Builder
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		if r != utf8.RuneError && strconv.IsPrint(r) {
			b.WriteString(s[:n])
		} else {
			for i := 0; i < n; i++ {
				fmt.Fprintf(&b, "\\%03d", s[i])
			}
		}
		s = s[n:]
	}
	return b.String()
}

// nsid renders a server identifier (miekg gives it hex encoded): printable
// ASCII as it is, otherwise hex, at most maxNSIDLen bytes either way.
func nsid(h string) string {
	raw, err := hex.DecodeString(h)
	if err != nil {
		return ""
	}
	for _, c := range raw {
		if c < 0x20 || c > 0x7e {
			return h[:min(len(h), maxNSIDLen)]
		}
	}
	return string(raw[:min(len(raw), maxNSIDLen)])
}

// jsonAnswer is the answer of the JSON API (application/dns-json), the
// fields the probe reports. Status is a pointer: a JSON document without it
// is not such an answer.
type jsonAnswer struct {
	Status             *int
	TC, RD, RA, AD, CD bool
	Answer             []struct {
		Name string `json:"name"`
		Type uint16 `json:"type"`
		TTL  uint32 `json:"TTL"`
		Data string `json:"data"`
	}
}

// answerJSON converts a JSON API answer. The API has no EDNS options (no
// EDE, NSID or padding) and no AA bit. Names and data are the server's own
// text: what is not printable in them is escaped (escaped), as miekg writes
// the records of a wire answer.
func answerJSON(body []byte) (*proto.EncDNSAnswer, error) {
	var j jsonAnswer
	if err := json.Unmarshal(body, &j); err != nil {
		return nil, malformed("decode JSON answer: %w", err)
	}
	if j.Status == nil {
		return nil, malformed("JSON answer without Status")
	}
	a := &proto.EncDNSAnswer{
		Rcode:   dnsprobe.Rcode(&dns.Msg{MsgHdr: dns.MsgHdr{Rcode: *j.Status}}),
		Flags:   flags(false, j.TC, j.RD, j.RA, j.AD, j.CD),
		Answers: []proto.DNSRecord{},
		Bytes:   len(body),
	}
	for _, rr := range j.Answer[:min(len(j.Answer), dnsprobe.MaxRecords)] {
		t, ok := dns.TypeToString[rr.Type]
		if !ok {
			t = fmt.Sprintf("TYPE%d", rr.Type)
		}
		a.Answers = append(a.Answers, proto.DNSRecord{Name: escaped(rr.Name), Type: t, TTL: rr.TTL, Data: escaped(rr.Data)})
	}
	return a, nil
}
