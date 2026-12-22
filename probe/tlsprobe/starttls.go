package tlsprobe

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// The plain-text session before STARTTLS: the agent says who it is in the SMTP
// EHLO (proto.StartTLSHelloName), never sends MAIL FROM, RCPT TO, a login or
// anything else, and says goodbye right after the TLS handshake.
//
//	smtp  greeting 220, EHLO, 250 listing STARTTLS, STARTTLS, 220   (RFC 3207)
//	imap  greeting * OK, a1 CAPABILITY listing STARTTLS, a2 STARTTLS,
//	      a2 OK                                                     (RFC 3501, 9051)
//	pop3  greeting +OK, CAPA listing STLS (a server without CAPA is
//	      asked anyway), STLS, +OK                                  (RFC 2595)
//
// A server that answers in its protocol but does not offer STARTTLS, refuses
// it or refuses the session is starttls_refused; anything else that ends the
// session before TLS (another protocol, a broken line, a reset, a close, no
// answer in time) is starttls_failed.

const (
	maxLineBytes  = 1024 // RFC 5321 allows 512 for a reply line; IMAP greetings with capabilities are longer
	maxReplyLines = 64
)

// session is a plain-text session that reached the go-ahead for TLS.
type session struct {
	proto string
}

// goodbye ends the session over the TLS connection w, without waiting for
// the answer (best effort: the connection is closed right after).
func (s *session) goodbye(w io.Writer) {
	switch s.proto {
	case proto.StartTLSSMTP, proto.StartTLSPOP3:
		io.WriteString(w, "QUIT\r\n")
	case proto.StartTLSIMAP:
		io.WriteString(w, "a3 LOGOUT\r\n")
	}
}

// refused and failed are the errors of the plain-text session.
func refused(format string, args ...any) error {
	return core.Failf(proto.StatusFailed, proto.CodeTLSFailed, "starttls: "+format, args...).Because(proto.ReasonStartTLSRefused)
}

func failed(err error) error {
	return core.Fail(proto.StatusFailed, proto.CodeTLSFailed, fmt.Errorf("starttls: %w", err)).Because(proto.ReasonStartTLSFailed)
}

var errProtocol = errors.New("not the expected protocol")

// startTLS runs the plain-text session of protocol p on c up to the server's
// go-ahead for TLS. Nothing is buffered past the go-ahead: the server sends
// nothing more before the client's TLS handshake.
func startTLS(c net.Conn, p string) (*session, error) {
	r := &reader{br: bufio.NewReaderSize(c, maxLineBytes)}
	var err error
	switch p {
	case proto.StartTLSSMTP:
		err = smtp(c, r)
	case proto.StartTLSIMAP:
		err = imap(c, r)
	case proto.StartTLSPOP3:
		err = pop3(c, r)
	default:
		return nil, core.Failf(proto.StatusFailed, proto.CodeInvalidParams, "starttls %q", p)
	}
	if err != nil {
		return nil, err
	}
	if r.br.Buffered() > 0 {
		// Bytes after the go-ahead would be read as the TLS handshake's
		// (and a server must not send any: RFC 3207 section 4).
		return nil, failed(errors.New("data after the go-ahead"))
	}
	return &session{proto: p}, nil
}

// reader reads CRLF (or LF) terminated lines of at most maxLineBytes.
type reader struct {
	br *bufio.Reader
}

func (r *reader) line() (string, error) {
	b, err := r.br.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return "", failed(errors.New("line too long"))
	}
	if err != nil {
		return "", failed(err)
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}

func send(c net.Conn, s string) error {
	if _, err := io.WriteString(c, s+"\r\n"); err != nil {
		return failed(err)
	}
	return nil
}

// smtpReply reads one SMTP reply: its code and the text of each line
// (RFC 5321 4.2: "250-..." continues, "250 ..." ends).
func smtpReply(r *reader) (int, []string, error) {
	var texts []string
	code := 0
	for i := 0; i < maxReplyLines; i++ {
		l, err := r.line()
		if err != nil {
			return 0, nil, err
		}
		if len(l) < 3 || l[0] < '2' || l[0] > '5' || l[1] < '0' || l[1] > '9' || l[2] < '0' || l[2] > '9' {
			return 0, nil, failed(errProtocol)
		}
		n := int(l[0]-'0')*100 + int(l[1]-'0')*10 + int(l[2]-'0')
		if code != 0 && n != code {
			return 0, nil, failed(errProtocol)
		}
		code = n
		if len(l) == 3 {
			return code, append(texts, ""), nil
		}
		texts = append(texts, l[4:])
		switch l[3] {
		case ' ':
			return code, texts, nil
		case '-':
		default:
			return 0, nil, failed(errProtocol)
		}
	}
	return 0, nil, failed(errors.New("reply too long"))
}

func smtp(c net.Conn, r *reader) error {
	code, _, err := smtpReply(r)
	if err != nil {
		return err
	}
	if code != 220 {
		return refused("greeting %d", code)
	}
	if err := send(c, "EHLO "+proto.StartTLSHelloName); err != nil {
		return err
	}
	code, lines, err := smtpReply(r)
	if err != nil {
		return err
	}
	if code != 250 {
		return refused("EHLO answered %d", code)
	}
	offered := false
	for _, l := range lines[1:] { // the first line is the server's name
		if f := strings.Fields(l); len(f) > 0 && strings.EqualFold(f[0], "STARTTLS") {
			offered = true
		}
	}
	if !offered {
		return refused("STARTTLS not offered")
	}
	if err := send(c, "STARTTLS"); err != nil {
		return err
	}
	if code, _, err = smtpReply(r); err != nil {
		return err
	}
	if code != 220 {
		return refused("STARTTLS answered %d", code)
	}
	return nil
}

// imapTagged reads lines up to the tagged response of tag and returns its
// status (OK, NO, BAD) and whether an untagged CAPABILITY listed STARTTLS.
func imapTagged(r *reader, tag string) (string, bool, error) {
	starttls := false
	for i := 0; i < maxReplyLines; i++ {
		l, err := r.line()
		if err != nil {
			return "", false, err
		}
		f := strings.Fields(l)
		switch {
		case len(f) >= 2 && f[0] == tag:
			return strings.ToUpper(f[1]), starttls, nil
		case len(f) >= 2 && f[0] == "*":
			starttls = starttls || imapCapStartTLS(f[1:])
		case len(f) >= 1 && f[0] == "+":
		default:
			return "", false, failed(errProtocol)
		}
	}
	return "", false, failed(errors.New("reply too long"))
}

// imapCapStartTLS reports whether the words of an untagged response (or a
// [CAPABILITY ...] response code) are a capability list with STARTTLS.
func imapCapStartTLS(words []string) bool {
	if len(words) == 0 {
		return false
	}
	first := strings.ToUpper(strings.TrimPrefix(words[0], "["))
	if first != "CAPABILITY" {
		return false
	}
	for _, w := range words[1:] {
		if strings.EqualFold(strings.TrimSuffix(w, "]"), "STARTTLS") {
			return true
		}
	}
	return false
}

func imap(c net.Conn, r *reader) error {
	l, err := r.line()
	if err != nil {
		return err
	}
	f := strings.Fields(l)
	switch {
	case len(f) >= 2 && f[0] == "*" && strings.EqualFold(f[1], "OK"):
	case len(f) >= 2 && f[0] == "*" && (strings.EqualFold(f[1], "BYE") || strings.EqualFold(f[1], "PREAUTH")):
		// BYE: the server refuses the session; PREAUTH: already
		// authenticated, where STARTTLS is not allowed (RFC 3501 6.2.1).
		return refused("greeting %s", strings.ToUpper(f[1]))
	default:
		return failed(errProtocol)
	}
	if err := send(c, "a1 CAPABILITY"); err != nil {
		return err
	}
	status, offered, err := imapTagged(r, "a1")
	if err != nil {
		return err
	}
	if status != "OK" || !offered {
		return refused("STARTTLS not offered")
	}
	if err := send(c, "a2 STARTTLS"); err != nil {
		return err
	}
	if status, _, err = imapTagged(r, "a2"); err != nil {
		return err
	}
	if status != "OK" {
		return refused("STARTTLS answered %s", status)
	}
	return nil
}

// pop3Status reads a status line: true for +OK, false for -ERR.
func pop3Status(r *reader) (bool, error) {
	l, err := r.line()
	if err != nil {
		return false, err
	}
	switch {
	case strings.HasPrefix(l, "+OK"):
		return true, nil
	case strings.HasPrefix(l, "-ERR"):
		return false, nil
	}
	return false, failed(errProtocol)
}

func pop3(c net.Conn, r *reader) error {
	ok, err := pop3Status(r)
	if err != nil {
		return err
	}
	if !ok {
		return refused("greeting -ERR")
	}
	if err := send(c, "CAPA"); err != nil {
		return err
	}
	if ok, err = pop3Status(r); err != nil {
		return err
	}
	if ok {
		offered, done := false, false
		for i := 0; i < maxReplyLines && !done; i++ {
			l, err := r.line()
			if err != nil {
				return err
			}
			if l == "." {
				done = true
			} else if f := strings.Fields(l); len(f) > 0 && strings.EqualFold(f[0], "STLS") {
				offered = true
			}
		}
		if !done {
			return failed(errors.New("reply too long"))
		}
		if !offered {
			return refused("STLS not offered")
		}
	}
	// A server without CAPA (-ERR) is asked anyway.
	if err := send(c, "STLS"); err != nil {
		return err
	}
	if ok, err = pop3Status(r); err != nil {
		return err
	}
	if !ok {
		return refused("STLS answered -ERR")
	}
	return nil
}
