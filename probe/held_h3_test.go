//go:build http3

package probe

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/proto"
)

// The same over QUIC: HTTP/3, DoH over HTTP/3 and DoQ.
func TestQUICTasksEndWhileTheServerHoldsTheLine(t *testing.T) {
	ca := testcert.NewCA(t)
	leaf := ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")
	e := New(Options{Caps: append([]proto.Capability{proto.CapHTTP3, proto.CapDoQ}, allCaps...), LocalNets: noLocal, WrapGuardForTest: allowLo, RootCAs: ca.Pool})
	listen := func(t *testing.T) (*net.UDPConn, uint16) {
		udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = udp.Close() })
		return udp, netip.MustParseAddrPort(udp.LocalAddr().String()).Port()
	}
	hold := func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	for _, h := range []struct {
		name string
		h    http.HandlerFunc
	}{
		{"nothing", hold},
		{"headers only", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/dns-message")
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			hold(w, r)
		}},
		{"103 and nothing", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(103); w.(http.Flusher).Flush(); hold(w, r) }},
		{"a slow body", func(w http.ResponseWriter, r *http.Request) {
			for r.Context().Err() == nil {
				_, _ = w.Write([]byte("x"))
				w.(http.Flusher).Flush()
				time.Sleep(20 * time.Millisecond)
			}
		}},
	} {
		for _, k := range []struct {
			kind   proto.Kind
			params string
		}{{proto.KindHTTP, `{"url":"https://127.0.0.1:%d/","http_version":"3"}`},
			{proto.KindDoH, `{"url":"https://127.0.0.1:%d/dns-query","http_version":"3","name":"example.com","count":1}`}} {
			t.Run(string(k.kind)+", "+h.name, func(t *testing.T) {
				t.Parallel()
				udp, port := listen(t)
				srv := &http3.Server{Handler: h.h, TLSConfig: http3.ConfigureTLSConfig(&tls.Config{Certificates: []tls.Certificate{leaf}})}
				go func() { _ = srv.Serve(udp) }()
				t.Cleanup(func() { _ = srv.Close() })
				endsInTime(t, e, task(k.kind, fmt.Sprintf(k.params, port)))
			})
		}
	}
	for _, say := range []string{"", "\x00\x40half"} {
		t.Run(fmt.Sprintf("doq, %d bytes", len(say)), func(t *testing.T) {
			t.Parallel()
			udp, port := listen(t)
			ln, err := quic.Listen(udp, &tls.Config{Certificates: []tls.Certificate{leaf}, NextProtos: []string{"doq"}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				for {
					c, err := ln.Accept(context.Background())
					if err != nil {
						return
					}
					go func() {
						if st, err := c.AcceptStream(context.Background()); err == nil {
							_, _ = st.Write([]byte(say))
							<-c.Context().Done()
						}
					}()
				}
			}()
			t.Cleanup(func() { _ = ln.Close() })
			endsInTime(t, e, task(proto.KindDoQ, fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"name":"example.com","count":1}`, port)))
		})
	}
}

// Over HTTP/3 too a refused request is repeated once at most, and never over
// another protocol.
func TestARefusedHTTP3RequestIsRepeatedOnceAtMost(t *testing.T) {
	ca := testcert.NewCA(t)
	e := New(Options{Caps: append([]proto.Capability{proto.CapHTTP3}, allCaps...), LocalNets: noLocal, WrapGuardForTest: allowLo, RootCAs: ca.Pool})
	for _, code := range []http3.ErrCode{http3.ErrCodeRequestRejected, http3.ErrCodeVersionFallback} {
		for _, k := range []struct {
			kind   proto.Kind
			params string
		}{{proto.KindHTTP, `{"url":"https://127.0.0.1:%d/","http_version":"3","timeout_ms":5000}`},
			{proto.KindDoH, `{"url":"https://127.0.0.1:%d/dns-query","http_version":"3","name":"example.com","count":1,"timeout_ms":5000}`}} {
			tcp, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			other := trapOn(t, tcp)
			port := netip.MustParseAddrPort(tcp.Addr().String()).Port()
			udp, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(lo, port)))
			if err != nil {
				t.Skipf("UDP port %d is taken: %v", port, err)
			}
			var requests atomic.Int32
			var from sync.Map // the addresses the requests came from
			begin := time.Now()
			srv := &http3.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				from.Store(r.RemoteAddr, true)
				str := w.(http3.HTTPStreamer).HTTPStream()
				str.CancelRead(quic.StreamErrorCode(code))
				str.CancelWrite(quic.StreamErrorCode(code))
			}), TLSConfig: http3.ConfigureTLSConfig(&tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")}})}
			go func() { _ = srv.Serve(udp) }()
			res := e.Run(context.Background(), task(k.kind, fmt.Sprintf(k.params, port)), cfg, nil)
			took := time.Since(begin)
			time.Sleep(200 * time.Millisecond)
			want := int32(1)
			if code == http3.ErrCodeRequestRejected {
				want = 2
			}
			if n := requests.Load(); n != want || other.Load() != 0 || res.Status != proto.StatusFailed || res.Code != proto.CodeHTTPFailed {
				t.Errorf("%s, %v: %d requests in %v, want %d; %d connections over TCP, %s/%s", k.kind, code, n, took, want, other.Load(), res.Status, res.Code)
			}
			// Each connection has a socket of its own: on a shared one they would take
			// each other's datagrams, and which of them does so is chance.
			addrs := int32(0)
			from.Range(func(any, any) bool { addrs++; return true })
			if addrs != requests.Load() {
				t.Errorf("%s, %v: %d requests from %d addresses", k.kind, code, requests.Load(), addrs)
			}
			_ = srv.Close()
			_ = udp.Close()
		}
	}
}
