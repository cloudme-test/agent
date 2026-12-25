package probe

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/hpack"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/proto"
)

// h2Server is an HTTP/2 server made of frames. It counts connections and whole
// requests and lets act answer each; act returns whether to read on.
type h2Server struct {
	port            uint16
	conns, requests atomic.Int32
}

type h2Request struct {
	fr   *http2.Framer
	conn int32 // which connection, from 1
	id   uint32
	body []byte
}

// answer sends a response with status and, when there are any, headers and body.
func (r h2Request) answer(status, contentType, location string, body []byte) {
	var b bytes.Buffer
	enc := hpack.NewEncoder(&b)
	_ = enc.WriteField(hpack.HeaderField{Name: ":status", Value: status})
	for name, v := range map[string]string{"content-type": contentType, "location": location} {
		if v != "" {
			_ = enc.WriteField(hpack.HeaderField{Name: name, Value: v})
		}
	}
	_ = r.fr.WriteHeaders(http2.HeadersFrameParam{StreamID: r.id, BlockFragment: b.Bytes(), EndHeaders: true})
	_ = r.fr.WriteData(r.id, true, body)
}

func newH2Server(t *testing.T, ca *testcert.CA, act func(r h2Request) bool) *h2Server {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	s := &h2Server{port: netip.MustParseAddrPort(ln.Addr().String()).Port()}
	conf := &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")}, NextProtos: []string{"h2"}}
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			n := s.conns.Add(1)
			go func() {
				defer func() { _ = raw.Close() }()
				c := tls.Server(raw, conf)
				if _, err := io.ReadFull(c, make([]byte, len(http2.ClientPreface))); err != nil {
					return
				}
				fr := http2.NewFramer(c, c)
				_ = fr.WriteSettings()
				body := map[uint32][]byte{}
				for {
					f, err := fr.ReadFrame()
					if err != nil {
						return
					}
					id, end := f.Header().StreamID, false
					switch f := f.(type) {
					case *http2.SettingsFrame:
						if !f.IsAck() {
							_ = fr.WriteSettingsAck()
						}
					case *http2.HeadersFrame:
						end = f.StreamEnded()
					case *http2.DataFrame:
						body[id] = append(body[id], f.Data()...)
						end = f.StreamEnded()
					}
					if end {
						s.requests.Add(1)
						if !act(h2Request{fr: fr, conn: n, id: id, body: body[id]}) {
							_ = c.Close()
							return
						}
					}
				}
			}()
		}
	}()
	return s
}

// A server that refuses a request gets it once more at most; one that refuses
// it once, or says that a connection has had its last request, takes nothing
// from the result.
func TestARefusedRequestIsRepeatedOnceAtMost(t *testing.T) {
	ca := testcert.NewCA(t)
	e := encExec(ca)
	good := func(r h2Request) {
		q := new(dns.Msg)
		if q.Unpack(r.body) == nil && len(q.Question) == 1 {
			r.answer("200", "application/dns-message", "", dnsReply(q))
			return
		}
		r.answer("200", "text/plain", "", []byte("ok"))
	}
	refuse := func(r h2Request) { _ = r.fr.WriteRSTStream(r.id, http2.ErrCodeRefusedStream) }
	goAway := func(r h2Request, last uint32) { _ = r.fr.WriteGoAway(last, http2.ErrCodeNo, nil) }
	for _, c := range []struct {
		name string
		act  func(r h2Request, nth int32)
		// requests and connections: of the http kind, which opens a connection for
		// each, and of DoH, which stays on one that is still good.
		requests, conns, dohConns int32
		ok                        bool
	}{
		{"healthy", func(r h2Request, _ int32) { good(r) }, 1, 1, 1, true},
		{"refuses the stream", func(r h2Request, _ int32) { refuse(r) }, 2, 2, 1, false},
		{"goes away without the stream", func(r h2Request, _ int32) { goAway(r, 0) }, 2, 2, 2, false},
		{"refuses the stream once", func(r h2Request, nth int32) {
			if nth == 1 {
				refuse(r)
				return
			}
			good(r)
		}, 2, 2, 1, true},
		{"goes away without the stream once", func(r h2Request, nth int32) {
			if nth == 1 {
				goAway(r, 0)
				return
			}
			good(r)
		}, 2, 2, 2, true},
		{"goes away after the stream, then answers", func(r h2Request, _ int32) { goAway(r, r.id); time.Sleep(20 * time.Millisecond); good(r) }, 1, 1, 1, true},
		{"answers and goes away", func(r h2Request, _ int32) { good(r); goAway(r, r.id) }, 1, 1, 1, true},
	} {
		for _, k := range []struct {
			name string
			doh  bool
			kind proto.Kind
			// params takes the port.
			params string
		}{
			{"http", false, proto.KindHTTP, `{"url":"https://127.0.0.1:%d/","timeout_ms":8000}`},
			{"http, HEAD over 2", false, proto.KindHTTP, `{"url":"https://127.0.0.1:%d/","method":"HEAD","http_version":"2","timeout_ms":8000}`},
			{"doh", true, proto.KindDoH, `{"url":"https://127.0.0.1:%d/dns-query","name":"example.com","count":1,"timeout_ms":8000}`},
		} {
			t.Run(k.name+", "+c.name, func(t *testing.T) {
				t.Parallel()
				var nth atomic.Int32
				s := newH2Server(t, ca, func(r h2Request) bool { c.act(r, nth.Add(1)); return true })
				begin := time.Now()
				res := e.Run(context.Background(), task(k.kind, fmt.Sprintf(k.params, s.port)), cfg, nil)
				took := time.Since(begin)
				time.Sleep(200 * time.Millisecond)
				conns := c.conns
				if k.doh {
					conns = c.dohConns
				}
				if n, m := s.requests.Load(), s.conns.Load(); n != c.requests || m != conns {
					t.Errorf("%d requests on %d connections, want %d on %d", n, m, c.requests, conns)
				}
				if c.ok {
					if res.Status != proto.StatusOK {
						t.Errorf("%s/%s %s, want ok", res.Status, res.Code, res.Message)
					}
					return
				}
				if res.Status != proto.StatusFailed || res.Code != proto.CodeHTTPFailed || res.Reason != "" || res.Message != "the server refused the request" || len(res.Data) == 0 {
					t.Errorf("%s/%s/%s %q, data %s", res.Status, res.Code, res.Reason, res.Message, res.Data)
				}
				if took > 5*time.Second {
					t.Errorf("it took %v", took)
				}
			})
		}
	}
}

// Every hop of a redirect chain is a request of its own, and each query of a DoH
// task too: a refusal of one does not count against the next.
func TestEveryRequestHasItsOwnRepeat(t *testing.T) {
	ca := testcert.NewCA(t)
	e := encExec(ca)
	var nth atomic.Int32
	last := newH2Server(t, ca, func(r h2Request) bool {
		if nth.Add(1) == 1 {
			_ = r.fr.WriteGoAway(0, http2.ErrCodeNo, nil)
			return true
		}
		r.answer("200", "text/plain", "", []byte("ok"))
		return true
	})
	var first atomic.Int32
	hop := newH2Server(t, ca, func(r h2Request) bool {
		if first.Add(1) == 1 {
			_ = r.fr.WriteRSTStream(r.id, http2.ErrCodeRefusedStream)
			return true
		}
		r.answer("302", "", fmt.Sprintf("https://127.0.0.1:%d/", last.port), nil)
		return true
	})
	res := e.Run(context.Background(), task(proto.KindHTTP, fmt.Sprintf(`{"url":"https://127.0.0.1:%d/","max_redirects":3}`, hop.port)), cfg, nil)
	var h proto.HTTPResult
	if err := json.Unmarshal(res.Data, &h); err != nil || res.Status != proto.StatusOK || h.Status != 200 || len(h.Hops) != 1 {
		t.Errorf("redirect: %s/%s %s, %+v", res.Status, res.Code, res.Message, h)
	}
	if hop.requests.Load() != 2 || last.requests.Load() != 2 {
		t.Errorf("%d and %d requests, want 2 and 2", hop.requests.Load(), last.requests.Load())
	}

	var n atomic.Int32
	doh := newH2Server(t, ca, func(r h2Request) bool {
		if n.Add(1)%2 == 1 { // the first try of each query
			_ = r.fr.WriteGoAway(0, http2.ErrCodeNo, nil)
			return true
		}
		q := new(dns.Msg)
		_ = q.Unpack(r.body)
		r.answer("200", "application/dns-message", "", dnsReply(q))
		return true
	})
	res = e.Run(context.Background(), task(proto.KindDoH, fmt.Sprintf(`{"url":"https://127.0.0.1:%d/dns-query","name":"example.com","count":3}`, doh.port)), cfg, nil)
	var d proto.EncDNSResult
	if err := json.Unmarshal(res.Data, &d); err != nil || res.Status != proto.StatusOK || len(d.Queries) != 3 || d.Queries[2].Rcode != "NOERROR" {
		t.Errorf("doh: %s/%s %s, %+v", res.Status, res.Code, res.Message, d.Queries)
	}
	if doh.requests.Load() != 6 {
		t.Errorf("doh: %d requests, want 6", doh.requests.Load())
	}
}
