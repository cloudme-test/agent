//go:build http3

package probe

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/quic-go/quic-go"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/proto/schemacheck"
)

// startDoQServer serves DNS over QUIC (RFC 9250) on 127.0.0.1 (certificate
// for the address).
func startDoQServer(t *testing.T, ca *testcert.CA) uint16 {
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	tr := &quic.Transport{Conn: udp}
	ln, err := tr.Listen(&tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "127.0.0.1")}, NextProtos: []string{"doq"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); ln.Close(); tr.Close(); udp.Close() })
	go func() {
		for {
			c, err := ln.Accept(ctx)
			if err != nil {
				return
			}
			go func() {
				for {
					st, err := c.AcceptStream(ctx)
					if err != nil {
						return
					}
					var n [2]byte
					if _, err := io.ReadFull(st, n[:]); err != nil {
						return
					}
					wire := make([]byte, binary.BigEndian.Uint16(n[:]))
					if _, err := io.ReadFull(st, wire); err != nil {
						return
					}
					q := new(dns.Msg)
					if q.Unpack(wire) != nil {
						return
					}
					a := dnsReply(q)
					st.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(a))), a...))
					st.Close()
				}
			}()
		}
	}()
	return netip.MustParseAddrPort(udp.LocalAddr().String()).Port()
}

// TestDoQRun: a server build reports the doq capability, runs DoQ on the
// default kinds and returns the encrypted DNS result, traffic counted.
func TestDoQRun(t *testing.T) {
	ca := testcert.NewCA(t)
	e := New(Options{Caps: append(slices.Clone(allCaps), proto.CapDoQ), LocalNets: noLocal, WrapGuardForTest: allowLo, RootCAs: ca.Pool})
	port := startDoQServer(t, ca)
	tk := task(proto.KindDoQ, fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"name":"example.com","count":3}`, port))
	c := cfg
	c.AllowedKinds = proto.DefaultKinds()
	if code, msg := e.Check(tk, c); code != "" {
		t.Fatalf("Check = %s %s", code, msg)
	}
	res := e.Run(context.Background(), tk, c, nil)
	if res.Status != proto.StatusOK {
		t.Fatalf("%s/%s/%q %q", res.Status, res.Code, res.Reason, res.Message)
	}
	valid(t, "result.json", res)
	if err := schemacheck.ValidateFile(schemacheck.ResultSchemaFile(proto.KindDoQ), res.Data); err != nil {
		t.Fatal(err)
	}
	var v proto.EncDNSResult
	if json.Unmarshal(res.Data, &v) != nil || v.Server.IP != "127.0.0.1" || len(v.Queries) != 3 || v.DNS == nil || v.TLS == nil ||
		!v.TLS.Verified || v.TLS.ALPN != "doq" || v.HTTP != nil {
		t.Fatalf("data %s", res.Data)
	}
	if n := EstimateBytes(tk, res); n <= 0 {
		t.Errorf("traffic estimate %d", n)
	}
}
