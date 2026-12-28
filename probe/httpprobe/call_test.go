package httpprobe

import (
	"bytes"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"golang.org/x/net/http2"

	"go.cloud.me/test-agent/proto"
)

// frames writes the client's side of an HTTP/2 connection.
func frames(t *testing.T, write func(fr *http2.Framer)) []byte {
	t.Helper()
	var b bytes.Buffer
	b.WriteString(http2.ClientPreface)
	fr := http2.NewFramer(&b, nil)
	if err := fr.WriteSettings(http2.Setting{ID: http2.SettingEnablePush, Val: 0}); err != nil {
		t.Fatal(err)
	}
	_ = fr.WriteWindowUpdate(0, 1<<20)
	write(fr)
	return b.Bytes()
}

// The end of the request is found at its last byte, however the bytes are cut
// into writes.
func TestFrameWatch(t *testing.T) {
	head := http2.HeadersFrameParam{StreamID: 1, BlockFragment: []byte("0123456789")}
	with := func(end, whole bool) http2.HeadersFrameParam {
		h := head
		h.EndStream, h.EndHeaders = end, whole
		return h
	}
	for _, c := range []struct {
		name  string
		write func(fr *http2.Framer)
		ends  bool
	}{
		{"no request", func(*http2.Framer) {}, false},
		{"headers only", func(fr *http2.Framer) { _ = fr.WriteHeaders(with(true, true)) }, true},
		{"headers, body to come", func(fr *http2.Framer) { _ = fr.WriteHeaders(with(false, true)); _ = fr.WriteSettingsAck() }, false},
		{"headers continued", func(fr *http2.Framer) {
			_ = fr.WriteHeaders(with(true, false))
			_ = fr.WriteContinuation(1, false, []byte("abc"))
			_ = fr.WriteContinuation(1, true, []byte("def"))
		}, true},
		{"headers not complete", func(fr *http2.Framer) {
			_ = fr.WriteHeaders(with(true, false))
			_ = fr.WriteContinuation(1, false, []byte("abc"))
		}, false},
		{"a body", func(fr *http2.Framer) {
			_ = fr.WriteHeaders(with(false, true))
			_ = fr.WriteData(1, false, make([]byte, 16384))
			_ = fr.WritePing(true, [8]byte{1})
			_ = fr.WriteData(1, true, []byte("end"))
		}, true},
		{"a body with an empty end", func(fr *http2.Framer) {
			_ = fr.WriteHeaders(with(false, true))
			_ = fr.WriteData(1, false, []byte("x"))
			_ = fr.WriteData(1, true, nil)
		}, true},
		{"half a body", func(fr *http2.Framer) {
			_ = fr.WriteHeaders(with(false, true))
			_ = fr.WriteData(1, false, []byte("x"))
			_ = fr.WriteRSTStream(1, http2.ErrCodeCancel)
		}, false},
	} {
		b := frames(t, c.write)
		for _, size := range []int{1, 2, 7, 9, 10, 1000, len(b)} {
			var f frameWatch
			at := -1
			for i := 0; i < len(b); i += size {
				if f.ended(b[i:min(i+size, len(b))]) {
					at = min(i+size, len(b))
					break
				}
			}
			if c.ends && at != len(b) || !c.ends && at != -1 {
				t.Errorf("%s in writes of %d: ended at %d of %d", c.name, size, at, len(b))
			}
		}
	}
}

// FuzzKeptBody: however a body arrives, its beginning is kept as it is, and the
// rest of what is reported about it does not change.
func FuzzKeptBody(f *testing.F) {
	f.Add([]byte("<title>x</title> and more"), 10, uint8(3), 1)
	f.Add(bytes.Repeat([]byte("0123456789"), 5000), 40000, uint8(255), 200)
	f.Add([]byte{}, 0, uint8(0), 0)
	f.Fuzz(func(t *testing.T, body []byte, keep int, size uint8, times int) {
		keep = max(0, min(keep, proto.MaxBodyBytes))
		body = bytes.Repeat(body, max(1, min(times, 300))) // some of them beyond MaxBodyBytes
		if len(body) > 3<<20 {
			body = body[:3<<20]
		}
		c := &Call{Keep: keep}
		r := io.ReadCloser(io.NopCloser(&pieces{left: body, size: int(size)*97 + 1}))
		kept, whole := c.keep(r), bytes.NewReader(body)
		got, err := readBody(kept, []string{"title"}, func() bool { return oneMore(kept) })
		plain, err2 := readBody(whole, []string{"title"}, func() bool { return oneMore(whole) })
		if err != nil || err2 != nil || got.n != plain.n || got.truncated != plain.truncated || !bytes.Equal(got.sha.Sum(nil), plain.sha.Sum(nil)) ||
			len(got.matched) != len(plain.matched) {
			t.Fatalf("%d bytes: %+v, %v; %+v, %v", len(body), got.n, err, plain.n, err2)
		}
		if want := body[:min(keep, len(body))]; !bytes.Equal(c.body, want) {
			t.Fatalf("kept %d bytes of %d, want the first %d", len(c.body), len(body), len(want))
		}
	})
}

func oneMore(r io.Reader) bool {
	n, _ := io.ReadFull(r, make([]byte, 1))
	return n == 1
}

// pieces is a reader that gives size bytes at a time.
type pieces struct {
	left []byte
	size int
}

func (p *pieces) Read(b []byte) (int, error) {
	if len(p.left) == 0 {
		return 0, io.EOF
	}
	n := copy(b[:min(len(b), p.size)], p.left)
	p.left = p.left[n:]
	return n, nil
}

// failing is a connection that takes n writes and then none.
type failing struct {
	net.Conn
	n int
}

func (f *failing) Write(b []byte) (int, error) {
	if f.n--; f.n < 0 {
		return len(b) / 2, errors.New("broken")
	}
	return len(b), nil
}

// Over HTTP/1.1 a request is sent when the write that has its last byte
// succeeded.
func TestSentOverHTTP1(t *testing.T) {
	for _, c := range []struct {
		name   string
		writes int
		want   bool
	}{{"nothing written", 0, false}, {"the head only", 1, false}, {"all of it", 2, true}} {
		h := &hop{}
		conn := &onceConn{Conn: &failing{n: c.writes}, wire: &h.wire}
		body := &onceBody{left: "body", wire: &h.wire}
		_, _ = conn.Write([]byte("POST / HTTP/1.1\r\n"))
		if h.wire.sent.Load() {
			t.Errorf("%s: sent before the body was read", c.name)
		}
		b, _ := io.ReadAll(body)
		if h.wire.sent.Load() {
			t.Errorf("%s: sent before the body was written", c.name)
		}
		_, _ = conn.Write(b)
		if got := h.wire.sent.Load(); got != c.want {
			t.Errorf("%s: sent %v", c.name, got)
		}
		if n, err := body.Read(make([]byte, 1)); n != 0 || err != io.EOF {
			t.Errorf("the body can be read again: %d, %v", n, err)
		}
	}
}

// Close ends a write that a server which reads nothing holds up, and after it
// nothing is written any more.
func TestCloseEndsWriting(t *testing.T) {
	near, far := net.Pipe()
	defer far.Close()
	h := &hop{}
	h.wire.whole.Store(true)
	conn := &onceConn{Conn: near, raw: near, wire: &h.wire}
	done := make(chan error)
	go func() { _, err := conn.Write([]byte("request")); done <- err }()
	time.Sleep(20 * time.Millisecond)
	_ = conn.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Error("the write succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the write goes on")
	}
	if _, err := conn.Write([]byte("more")); !errors.Is(err, net.ErrClosed) {
		t.Errorf("a write after Close: %v", err)
	}
	if h.wire.sent.Load() {
		t.Error("sent")
	}
}
