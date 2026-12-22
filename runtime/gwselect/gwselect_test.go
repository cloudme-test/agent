package gwselect

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

func TestRankOrder(t *testing.T) {
	b := proto.Bootstrap{
		Gateways: []proto.GatewayInfo{
			{ID: "hk", URL: "wss://gw-hk.cloud.me/v1/ws", Region: "hk"}, {ID: "eu", URL: "wss://gw-eu.cloud.me/v1/ws", Region: "eu"},
			{ID: "us", URL: "wss://gw-us.cloud.me/v1/ws", Region: "us"}, {ID: "sg", URL: "wss://gw-sg.cloud.me/v1/ws", Region: "sg"},
			{ID: "la", URL: "wss://gw-la.cloud.me/v1/ws", Region: "la"},
		},
		FallbackURL: "wss://agent.cloud.me/v1/ws",
	}
	rtt := map[string]time.Duration{"wss://gw-hk.cloud.me/v1/ws": 80 * time.Millisecond,
		"wss://gw-sg.cloud.me/v1/ws": 20 * time.Millisecond, "wss://gw-la.cloud.me/v1/ws": 50 * time.Millisecond}
	probe := func(ctx context.Context, c Candidate) (time.Duration, error) {
		if d, ok := rtt[c.URL]; ok {
			return d, nil
		}
		return 0, errors.New("unreachable")
	}
	got := Rank(context.Background(), b, probe)
	ids := []string{}
	for _, c := range got {
		ids = append(ids, c.ID)
	}
	if strings.Join(ids, ",") != "sg,la,hk,eu,us,fallback" {
		t.Fatalf("order = %v", ids)
	}
	if got[3].Err == nil || got[4].Err == nil || !got[5].Fallback || got[5].URL != b.FallbackURL {
		t.Fatalf("candidates = %+v", got)
	}
	none := Rank(context.Background(), proto.Bootstrap{FallbackURL: "wss://agent.cloud.me/v1/ws"}, probe)
	if len(none) != 1 || !none[0].Fallback {
		t.Fatalf("no gateways: %+v", none)
	}
}

func TestTLSProber(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	probe := TLSProber(&tls.Config{RootCAs: pool}, 2*time.Second, 2)
	wsURL := "wss://" + strings.TrimPrefix(srv.URL, "https://") + "/v1/ws"
	d, err := probe(context.Background(), Candidate{ID: "x", URL: wsURL})
	if err != nil || d <= 0 {
		t.Fatalf("live server: %v %v", d, err)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	if _, err := probe(context.Background(), Candidate{ID: "x", URL: "wss://" + addr + "/v1/ws"}); err == nil {
		t.Fatal("closed port probed fine")
	}
	untrusted := TLSProber(&tls.Config{RootCAs: x509.NewCertPool()}, 2*time.Second, 1)
	if _, err := untrusted(context.Background(), Candidate{ID: "x", URL: wsURL}); err == nil {
		t.Fatal("untrusted certificate accepted")
	}
}

// A nil config asks for the defaults (system roots). The httptest certificate
// is not in the system roots, so the probe must fail with an error, not panic.
func TestTLSProberNilConfig(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	wsURL := "wss://" + strings.TrimPrefix(srv.URL, "https://") + "/v1/ws"
	probe := TLSProber(nil, 2*time.Second, 1)
	if _, err := probe(context.Background(), Candidate{ID: "x", URL: wsURL}); err == nil {
		t.Fatal("nil config accepted a certificate outside the system roots")
	}
}

// Rank probes in parallel, but never more than MaxParallelProbes at once: with
// 32 gateways of 8 addresses each that would be hundreds of TLS handshakes from
// a router.
func TestRankCapsParallelProbes(t *testing.T) {
	pin := strings.Repeat("A", 43) + "="
	var gws []proto.GatewayInfo
	for i := 0; i < 32; i++ {
		id := "g" + string(rune('a'+i/26)) + string(rune('a'+i%26))
		gws = append(gws, proto.GatewayInfo{ID: id, URL: "wss://gw-" + id + ".cloud.me/v1/ws", Region: "hk",
			Addrs: []string{"192.0.2.1:8443", "192.0.2.2:8443", "192.0.2.3:8443", "192.0.2.4:8443"}, CertPin: pin})
	}
	b := proto.Bootstrap{Gateways: gws, FallbackURL: "wss://agent.cloud.me/v1/ws"}
	var cur, peak, calls atomic.Int32
	var mu sync.Mutex
	probe := func(ctx context.Context, c Candidate) (time.Duration, error) {
		n := cur.Add(1)
		mu.Lock()
		if n > peak.Load() {
			peak.Store(n)
		}
		mu.Unlock()
		calls.Add(1)
		time.Sleep(5 * time.Millisecond)
		cur.Add(-1)
		return time.Millisecond, nil
	}
	got := Rank(context.Background(), b, probe)
	if want := 32 + 32*4 + 1; len(got) != want || int(calls.Load()) != want-1 {
		t.Fatalf("%d candidates, %d probes, want %d and %d", len(got), calls.Load(), want, want-1)
	}
	if p := peak.Load(); p > MaxParallelProbes || p < 2 {
		t.Fatalf("peak concurrency %d, want 2..%d", p, MaxParallelProbes)
	}
	if MaxParallelProbes != 16 {
		t.Fatalf("MaxParallelProbes = %d, want 16", MaxParallelProbes)
	}
}

// A cancelled context ends the ranking without waiting for every queued probe.
func TestRankStopsWhenContextIsCancelled(t *testing.T) {
	var gws []proto.GatewayInfo
	for i := 0; i < 32; i++ {
		id := "g" + string(rune('a'+i))
		gws = append(gws, proto.GatewayInfo{ID: id, URL: "wss://gw-" + id + ".cloud.me/v1/ws", Region: "hk"})
	}
	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int32
	probe := func(ctx context.Context, c Candidate) (time.Duration, error) {
		if calls.Add(1) == 1 {
			cancel()
		}
		<-ctx.Done()
		return 0, ctx.Err()
	}
	done := make(chan []Candidate, 1)
	go func() {
		done <- Rank(ctx, proto.Bootstrap{Gateways: gws, FallbackURL: "wss://agent.cloud.me/v1/ws"}, probe)
	}()
	select {
	case got := <-done:
		if len(got) != 33 || !got[32].Fallback {
			t.Fatalf("candidates = %d, last %+v", len(got), got[len(got)-1])
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Rank did not return after the context was cancelled")
	}
}

// With more candidates than MaxParallelProbes, the probe slots go to the domain
// candidates first: every domain probe starts before the first IP-direct probe,
// so slow IP-direct addresses never delay the measurement of a domain. The
// probes are released one at a time, so the order in which they start is exact.
func TestRankProbesDomainsFirst(t *testing.T) {
	pin := strings.Repeat("A", 43) + "="
	var gws []proto.GatewayInfo
	for i := 0; i < 24; i++ {
		id := "g" + string(rune('a'+i))
		gws = append(gws, proto.GatewayInfo{ID: id, URL: "wss://gw-" + id + ".cloud.me/v1/ws", Region: "hk",
			Addrs: []string{"192.0.2.1:8443", "192.0.2.2:8443"}, CertPin: pin})
	}
	b := proto.Bootstrap{Gateways: gws, FallbackURL: "wss://agent.cloud.me/v1/ws"}
	const domains, total = 24, 24 + 48
	started := make(chan Candidate, total)
	step := make(chan struct{})
	probe := func(ctx context.Context, c Candidate) (time.Duration, error) {
		started <- c
		<-step
		return time.Millisecond, nil
	}
	done := make(chan []Candidate, 1)
	go func() { done <- Rank(context.Background(), b, probe) }()
	next := func() Candidate {
		t.Helper()
		select {
		case c := <-started:
			return c
		case <-time.After(5 * time.Second):
			t.Fatal("no probe started")
			return Candidate{}
		}
	}
	var order []Candidate
	for len(order) < MaxParallelProbes {
		order = append(order, next())
	}
	for len(order) < total {
		step <- struct{}{} // one probe ends; its slot goes to the next candidate
		order = append(order, next())
	}
	for i := 0; i < MaxParallelProbes; i++ {
		step <- struct{}{}
	}
	got := <-done
	if len(got) != total+1 {
		t.Fatalf("%d candidates, want %d", len(got), total+1)
	}
	for i, c := range order {
		if (c.Pin != "") != (i >= domains) {
			t.Fatalf("probe #%d is %s (pin %v); want the %d domain probes first, then the IP-direct ones", i, c.URL, c.Pin != "", domains)
		}
	}
}

// Rank has an overall time limit. With many gateways and addresses that never
// answer, waiting for every probe could take minutes, longer than the 2-minute
// health window of an upgrade. When the limit is reached the probes still
// running are cut short and the candidates are returned, the unmeasured ones
// after the measured ones.
func TestRankHasAnOverallTimeLimit(t *testing.T) {
	old := rankTimeout
	rankTimeout = 300 * time.Millisecond
	t.Cleanup(func() { rankTimeout = old })
	gws := []proto.GatewayInfo{{ID: "fast", URL: "wss://gw-fast.cloud.me/v1/ws", Region: "hk"}}
	for i := 0; i < 40; i++ {
		id := fmt.Sprintf("g%d", i)
		gws = append(gws, proto.GatewayInfo{ID: id, URL: "wss://gw-" + id + ".cloud.me/v1/ws", Region: "hk"})
	}
	probe := func(ctx context.Context, c Candidate) (time.Duration, error) {
		if c.ID == "fast" {
			return time.Millisecond, nil
		}
		<-ctx.Done() // a blackholed gateway: only the deadline ends the probe
		return 0, ctx.Err()
	}
	done := make(chan []Candidate, 1)
	start := time.Now()
	go func() { done <- Rank(context.Background(), proto.Bootstrap{Gateways: gws}, probe) }()
	select {
	case got := <-done:
		if d := time.Since(start); d > 3*time.Second {
			t.Fatalf("Rank took %v", d)
		}
		if len(got) != len(gws) || got[0].ID != "fast" || got[0].Err != nil || got[1].Err == nil {
			t.Fatalf("candidates: %d, first %+v, second %+v", len(got), got[0], got[1])
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Rank did not return: it has no overall time limit")
	}
}
