//go:build http3

package probe

import (
	"context"
	"crypto/tls"
	"net"
	"net/netip"
	"testing"

	"github.com/quic-go/quic-go"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/proto"
)

func init() {
	buildCases = []helloCase{{"api", proto.KindAPI, `{"url":"https://127.0.0.1:%d/","method":"GET","timeout_ms":3000}`, []string{"http/1.1"}}}
}

// TestOneHelloOverQUIC is TestOneHelloForTheGroupsBrowsersShare for HTTP/3, DoH
// and the API check over it and DoQ, whose hello is encrypted on the wire.
func TestOneHelloOverQUIC(t *testing.T) {
	ca := testcert.NewCA(t)
	e := New(Options{Caps: append([]proto.Capability{proto.CapHTTP3, proto.CapDoQ}, allCaps...), LocalNets: noLocal, WrapGuardForTest: allowLo, RootCAs: ca.Pool})
	for _, c := range []helloCase{
		{"http 3", proto.KindHTTP, `{"url":"https://127.0.0.1:%d/","http_version":"3"}`, []string{"h3"}},
		{"doh 3", proto.KindDoH, `{"url":"https://127.0.0.1:%d/dns-query","http_version":"3","name":"example.com","count":1}`, []string{"h3"}},
		{"api 3", proto.KindAPI, `{"url":"https://127.0.0.1:%d/","method":"GET","timeout_ms":3000,"http_version":"3"}`, []string{"h3"}},
		{"doq", proto.KindDoQ, `{"host":"127.0.0.1","port":%d,"name":"example.com","count":1}`, []string{"doq"}},
	} {
		oneHelloEach(t, e, ca, c, func(t *testing.T, conf *tls.Config) uint16 {
			udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = udp.Close() })
			ln, err := quic.Listen(udp, conf, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ln.Close() })
			go func() {
				for {
					conn, err := ln.Accept(context.Background())
					if err != nil {
						return
					}
					_ = conn.CloseWithError(0, "")
				}
			}()
			return netip.MustParseAddrPort(udp.LocalAddr().String()).Port()
		})
	}
}
