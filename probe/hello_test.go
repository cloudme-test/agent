package probe

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/proto"
)

// What every probe that speaks TLS says about key exchange (tlsx.Groups): the
// groups it lists, and the ones it sends a key share for.
var (
	wantGroups = []tls.CurveID{tls.X25519MLKEM768, tls.X25519, tls.CurveP256, tls.CurveP384, tls.CurveP521}
	wantShares = []tls.CurveID{tls.X25519MLKEM768, tls.X25519}
)

// clientHello is what a ClientHello says about key exchange.
type clientHello struct {
	tls13          bool // it offers TLS 1.3, the only version with key shares
	groups, shares []tls.CurveID
}

// wire is a piece of a TLS message. Its methods take from the front and panic on
// one that is too short; parseHello turns that into an error.
type wire []byte

func (w *wire) take(n int) wire {
	b := (*w)[:n]
	*w = (*w)[n:]
	return b
}

func (w *wire) num(size int) (n int) {
	for _, b := range w.take(size) {
		n = n<<8 | int(b)
	}
	return n
}

// vec takes a vector whose length is in the size bytes before it.
func (w *wire) vec(size int) wire { return w.take(w.num(size)) }

// parseHello reads the first TLS record of a connection as a ClientHello (RFC
// 8446, sections 4.1.2, 4.2.1, 4.2.7 and 4.2.8).
func parseHello(r io.Reader) (h clientHello, err error) {
	head := make(wire, 5)
	if _, err := io.ReadFull(r, head); err != nil {
		return h, err
	}
	kind := head.num(1)
	head.take(2) // the record's version says nothing
	rec := make(wire, head.num(2))
	if _, err := io.ReadFull(r, rec); err != nil {
		return h, err
	}
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("not a whole ClientHello in one record: %v", p)
		}
	}()
	if kind != 22 || rec.num(1) != 1 {
		return h, errors.New("no ClientHello")
	}
	msg := rec.vec(3)
	msg.take(2 + 32) // version, random
	msg.vec(1)       // session
	msg.vec(2)       // cipher suites
	msg.vec(1)       // compression
	for exts := msg.vec(2); len(exts) > 0; {
		id, ext := exts.num(2), exts.vec(2)
		switch id {
		case 10: // supported_groups
			for list := ext.vec(2); len(list) > 0; {
				h.groups = append(h.groups, tls.CurveID(list.num(2)))
			}
		case 43: // supported_versions
			for list := ext.vec(1); len(list) > 0; {
				h.tls13 = list.num(2) == tls.VersionTLS13 || h.tls13
			}
		case 51: // key_share
			for list := ext.vec(2); len(list) > 0; {
				h.shares = append(h.shares, tls.CurveID(list.num(2)))
				if len(list.vec(2)) == 0 {
					return h, errors.New("an empty key share")
				}
			}
		}
	}
	return h, nil
}

// helloCase is a probe over TLS; params takes the port.
type helloCase struct {
	name   string
	kind   proto.Kind
	params string
	alpn   []string // for a server that answers
}

// buildCases are the probes that only some builds have.
var buildCases []helloCase

func helloCases() []helloCase {
	return append([]helloCase{
		{"http", proto.KindHTTP, `{"url":"https://127.0.0.1:%d/"}`, []string{"http/1.1"}},
		{"http 1.1", proto.KindHTTP, `{"url":"https://127.0.0.1:%d/","http_version":"1.1"}`, []string{"http/1.1"}},
		{"http 2", proto.KindHTTP, `{"url":"https://127.0.0.1:%d/","http_version":"2"}`, []string{"h2"}},
		{"doh", proto.KindDoH, `{"url":"https://127.0.0.1:%d/dns-query","name":"example.com","count":1}`, []string{"http/1.1"}},
		{"dot", proto.KindDoT, `{"host":"127.0.0.1","port":%d,"name":"example.com","count":1}`, []string{"dot"}},
		{"tls", proto.KindTLS, `{"host":"127.0.0.1","port":%d}`, nil},
	}, buildCases...)
}

// TestTheHelloOfEveryProbe reads the hellos off the wire. Without a list of its
// own a probe would follow whatever the next Go release sends by default.
func TestTheHelloOfEveryProbe(t *testing.T) {
	e := encExec(testcert.NewCA(t))
	for _, c := range helloCases() {
		t.Run(c.name, func(t *testing.T) {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			var mu sync.Mutex
			var hellos []clientHello
			go func() {
				for {
					conn, err := ln.Accept()
					if err != nil {
						return
					}
					_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
					h, err := parseHello(conn)
					if err != nil {
						t.Errorf("%s: %v", c.name, err)
					}
					mu.Lock()
					hellos = append(hellos, h)
					mu.Unlock()
					_ = conn.Close() // the task fails, the hello is all that is asked for
				}
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			e.Run(ctx, task(c.kind, fmt.Sprintf(c.params, netip.MustParseAddrPort(ln.Addr().String()).Port())), cfg, nil)
			mu.Lock()
			defer mu.Unlock()
			with13 := 0
			for _, h := range hellos {
				want := wantGroups
				if h.tls13 {
					with13++
					if !slices.Equal(h.shares, wantShares) {
						t.Errorf("key shares %v, want %v", h.shares, wantShares)
					}
				} else { // a hello for older versions only has no hybrid group
					want = wantGroups[1:]
				}
				if got := slices.Sorted(slices.Values(h.groups)); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
					t.Errorf("groups %v, want %v in any order", h.groups, want)
				}
			}
			if with13 == 0 {
				t.Errorf("no hello with TLS 1.3 among %d", len(hellos))
			}
		})
	}
}

// oneGroup is a server configuration that takes the group g alone. said returns,
// for every handshake that got that far, whether the client was asked for
// another hello.
func oneGroup(t *testing.T, ca *testcert.CA, g tls.CurveID, alpn []string) (conf *tls.Config, said func() []bool) {
	var mu sync.Mutex
	var again []bool
	conf = &tls.Config{
		Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")},
		NextProtos:   alpn, MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{g},
		VerifyConnection: func(cs tls.ConnectionState) error {
			mu.Lock()
			defer mu.Unlock()
			again = append(again, cs.HelloRetryRequest)
			return nil
		},
	}
	return conf, func() []bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(again)
	}
}

// oneHelloEach runs the task against a server for each group of the list and
// checks that only the groups without a key share cost another hello.
func oneHelloEach(t *testing.T, e *Executor, ca *testcert.CA, c helloCase, serve func(t *testing.T, conf *tls.Config) (port uint16)) {
	for _, g := range wantGroups {
		t.Run(c.name+", "+g.String(), func(t *testing.T) {
			conf, said := oneGroup(t, ca, g, c.alpn)
			port := serve(t, conf)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			e.Run(ctx, task(c.kind, fmt.Sprintf(c.params, port)), cfg, nil)
			got := said()
			if len(got) == 0 {
				t.Fatal("no handshake")
			}
			if again := !slices.Contains(wantShares, g); got[0] != again {
				t.Errorf("asked for another hello: %v, want %v", got[0], again)
			}
		})
	}
}

// TestOneHelloForTheGroupsBrowsersShare: the same seen from servers that take
// one group each.
func TestOneHelloForTheGroupsBrowsersShare(t *testing.T) {
	ca := testcert.NewCA(t)
	e := encExec(ca)
	for _, c := range helloCases() {
		oneHelloEach(t, e, ca, c, func(t *testing.T, conf *tls.Config) uint16 {
			ln, err := tls.Listen("tcp4", "127.0.0.1:0", conf)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ln.Close() })
			go func() {
				for {
					conn, err := ln.Accept()
					if err != nil {
						return
					}
					go func() {
						_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
						_ = conn.(*tls.Conn).Handshake()
						_ = conn.Close()
					}()
				}
			}()
			return netip.MustParseAddrPort(ln.Addr().String()).Port()
		})
	}
}
