package main

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxLine is the longest command line Run sends. The shell of an OpenWrt console
// reads a line with its line editor, which holds 1024 characters.
const maxLine = 900

// Console drives a shell on a serial console (or any reader/writer pair).
type Console struct {
	w      io.Writer
	log    io.Writer
	mu     sync.Mutex
	buf    []byte
	mark   int // searches start here
	closed bool
	notify chan struct{}
	seq    int
}

// NewConsole starts reading r in the background; log (may be nil) gets a copy.
func NewConsole(r io.Reader, w io.Writer, log io.Writer) *Console {
	c := &Console{w: w, log: log, notify: make(chan struct{}, 1)}
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := r.Read(b)
			if n > 0 {
				c.mu.Lock()
				c.buf = append(c.buf, b[:n]...)
				c.mu.Unlock()
				if log != nil {
					_, _ = log.Write(b[:n])
				}
				c.wake()
			}
			if err != nil {
				c.mu.Lock()
				c.closed = true
				c.mu.Unlock()
				c.wake()
				return
			}
		}
	}()
	return c
}

func (c *Console) wake() {
	select {
	case c.notify <- struct{}{}:
	default:
	}
}

// Send writes raw input.
func (c *Console) Send(s string) error {
	_, err := io.WriteString(c.w, s)
	return err
}

// Interrupt types Ctrl-C and a newline: the command that is still running (after a
// Run that timed out) is ended and the shell shows a prompt again, so that what is
// sent next does not queue behind it.
func (c *Console) Interrupt() error { return c.Send("\x03\n") }

// Tail returns the last n bytes of output (for error messages).
func (c *Console) Tail(n int) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.buf) > n {
		return string(c.buf[len(c.buf)-n:])
	}
	return string(c.buf)
}

// Closed reports whether the console has reached its end (the guest is gone).
func (c *Console) Closed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// match waits until re matches the output after the mark. It returns the text
// between the mark and the match, and the submatches; the mark moves past it.
func (c *Console) match(re *regexp.Regexp, timeout time.Duration) (string, []string, error) {
	deadline := time.Now().Add(timeout)
	for {
		c.mu.Lock()
		if loc := re.FindSubmatchIndex(c.buf[c.mark:]); loc != nil {
			before := string(c.buf[c.mark : c.mark+loc[0]])
			subs := make([]string, len(loc)/2)
			for i := range subs {
				if loc[2*i] >= 0 {
					subs[i] = string(c.buf[c.mark+loc[2*i] : c.mark+loc[2*i+1]])
				}
			}
			c.mark += loc[1]
			if c.mark > 1<<20 { // keep memory bounded on long runs
				c.buf = append([]byte(nil), c.buf[c.mark:]...)
				c.mark = 0
			}
			c.mu.Unlock()
			return before, subs, nil
		}
		closed := c.closed
		c.mu.Unlock()
		if closed {
			return "", nil, errors.New("console closed")
		}
		left := time.Until(deadline)
		if left <= 0 {
			return "", nil, fmt.Errorf("timeout waiting for %q", re)
		}
		if left > time.Second {
			left = time.Second
		}
		select {
		case <-c.notify:
		case <-time.After(left):
		}
	}
}

// WaitFor waits until re appears and returns its submatches.
func (c *Console) WaitFor(re *regexp.Regexp, timeout time.Duration) ([]string, error) {
	_, subs, err := c.match(re, timeout)
	return subs, err
}

// Run executes one single-line shell command and returns its output (CR and
// surrounding newlines removed) and exit code. The begin/end markers are
// printed with printf from split arguments, so the terminal's echo of the
// command line can never match them; the end marker starts on a line of its
// own even when the command's output does not end with a newline.
func (c *Console) Run(cmd string, timeout time.Duration) (string, int, error) {
	if strings.ContainsAny(cmd, "\r\n\t") {
		return "", -1, errors.New("console: Run takes one line without tabs (a tab would be completed by the shell)")
	}
	c.seq++
	n := c.seq
	line := fmt.Sprintf("printf '%%s%%s\\n' __CMT_B %d__; %s; printf '\\n%%s%%s:%%s\\n' __CMT_E %d__ \"$?\"\n", n, cmd, n)
	if len(line) > maxLine {
		return "", -1, fmt.Errorf("console: command line of %d bytes is longer than %d", len(line), maxLine)
	}
	if err := c.Send(line); err != nil {
		return "", -1, err
	}
	if _, err := c.WaitFor(regexp.MustCompile(fmt.Sprintf(`(?m)^__CMT_B%d__\r?$`, n)), timeout); err != nil {
		return "", -1, err
	}
	out, subs, err := c.match(regexp.MustCompile(fmt.Sprintf(`(?m)^__CMT_E%d__:(\d+)\r?$`, n)), timeout)
	if err != nil {
		return "", -1, err
	}
	code, _ := strconv.Atoi(subs[1])
	out = strings.Trim(strings.ReplaceAll(out, "\r", ""), "\n")
	return out, code, nil
}
