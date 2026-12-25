// Package apiprobe implements the API check (proto.KindAPI): one HTTP request
// with a method, headers and a body of the caller's, and checks of the answer.
// The connection, the guard, the phases and the redirect rules are the HTTP
// probe's (httpprobe.Do), which makes every request exactly once.
//
// A request and its answer may hold passwords and personal data. Nothing of
// them leaves this package but in the result: errors keep their class for the
// status and code, and their text is one of a fixed list (Message).
package apiprobe

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/probe/httpprobe"
	"go.cloud.me/test-agent/proto"
)

// Env is what the probe needs from the executor.
type Env struct {
	httpprobe.Env
	TestID string // Task.TestID, which a request with a write method names
}

// errPanic stands for a panic, whose value may hold anything.
var errPanic = errors.New("internal error")

// Run executes KindAPI with valid parameters. There is a result also when the
// request failed: it says whether the request was sent.
func Run(ctx context.Context, env Env, p proto.APIParams) (res *proto.APIResult, err error) {
	res = &proto.APIResult{Checks: evaluate(ctx, p.Checks, response{})}
	var reply *httpprobe.Reply
	defer func() {
		if recover() != nil {
			// How far the request got is not known: it may have been sent.
			res.Sent = res.Sent || reply == nil
			err = core.Fail(proto.StatusFailed, proto.CodeInternal, errPanic)
		}
	}()
	q := expand(p, newUUID(), time.Now().Unix())
	call := httpprobe.Call{
		Params: proto.HTTPParams{URL: q.URL, Method: q.Method, HTTPVersion: q.HTTPVersion, ResolveIP: q.ResolveIP,
			Headers: q.Headers, MaxRedirects: q.MaxRedirects},
		Body: q.Body, Write: proto.APIWriteMethod(q.Method), TestID: env.TestID, Keep: keep(p),
		RedirectWithin: q.RedirectWithin, RedirectExcept: q.RedirectExcept,
	}
	reply, err = httpprobe.Do(ctx, env.Env, call)
	res.Sent, res.RedirectOutside = reply.Sent, reply.Outside
	if reply.HTTP == nil {
		return res, err
	}
	res.HTTP = *reply.HTTP
	res.HTTP.Title, res.HTTP.MatchedKeywords = "", nil
	res.HTTP.URL = bare(res.HTTP.URL)
	total := res.HTTP.Timing.TotalMs
	for i := range res.HTTP.Hops {
		h := &res.HTTP.Hops[i]
		h.URL = bare(h.URL)
		total += h.Timing.TotalMs
	}
	// When the time is up the connection is closed under the reader: what it has
	// is not the whole body, however the reading ended.
	// A redirect that leads nowhere was answered, but is not reported as the answer.
	r := response{got: reply.Answered && res.HTTP.Status != 0, complete: err == nil && ctx.Err() == nil, status: res.HTTP.Status, header: res.HTTP.Headers, totalMs: total,
		body: reply.Body, truncated: res.HTTP.Truncated, encoded: encoded(res.HTTP.Headers)}
	res.Checks = evaluate(ctx, p.Checks, r)
	if p.Capture && r.got && !r.encoded && !reply.Moved {
		res.Excerpt = excerpt(r.body)
	}
	return res, err
}

// keep is how much of the body the task needs.
func keep(p proto.APIParams) int {
	for _, c := range p.Checks {
		if c.Type == proto.APICheckBody || c.Type == proto.APICheckJSON {
			return proto.MaxBodyBytes
		}
	}
	if p.Capture {
		return proto.MaxAPIExcerptBytes + utf8.UTFMax // a little more, to see where the last character ends
	}
	return 0
}

// bare is a URL without what may hold a secret: its query, its fragment and
// credentials. One that cannot be read is left out whole.
func bare(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
	return u.String()
}

// encoded reports whether the body is in a coding (Content-Encoding) other than
// none at all. The agent asks for none, but the caller may have asked for one,
// and a server may choose one on its own.
func encoded(h map[string][]string) bool {
	for _, v := range h["Content-Encoding"] {
		if v = strings.TrimSpace(v); v != "" && !strings.EqualFold(v, "identity") {
			return true
		}
	}
	return false
}

// excerpt is the beginning of a body that is text, "" of one that is not.
func excerpt(body []byte) string {
	n := len(body)
	if n > proto.MaxAPIExcerptBytes {
		for n = proto.MaxAPIExcerptBytes; n > 0 && !utf8.RuneStart(body[n]); n-- {
		}
	}
	s := string(body[:n])
	if !utf8.ValidString(s) || strings.IndexByte(s, 0) >= 0 {
		return ""
	}
	return s
}

// Message is the Result.Message of a task that failed with err: one fixed text
// for each code and reason, because err itself may repeat the request or the
// answer.
func Message(err error, code proto.ErrorCode, reason proto.FailReason) string {
	if s := httpprobe.FixedText(err); s != "" && code == proto.CodeHTTPFailed {
		return s
	}
	switch reason {
	case proto.ReasonTLSCertInvalid:
		return "the certificate is not valid for the host"
	case proto.ReasonConnReset:
		return "the connection was reset"
	case proto.ReasonConnClosed:
		return "the connection was closed before the response was complete"
	case proto.ReasonHTTPTimeout:
		return "no complete response in time"
	}
	switch code {
	case "":
		return "" // cancelled
	case proto.CodeTimeout:
		return "timeout"
	case proto.CodeDNSFailed:
		return "the name could not be resolved"
	case proto.CodeConnectRefused:
		return "the connection was refused"
	case proto.CodeConnectFailed:
		return "could not connect"
	case proto.CodeTLSFailed:
		return "the TLS handshake failed"
	case proto.CodeHTTPFailed:
		return "the HTTP exchange failed"
	}
	return errPanic.Error()
}
