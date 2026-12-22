package perf

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"runtime"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

func TestFixtureChain(t *testing.T) {
	fx, err := loadFixture()
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.handshake(); err != nil {
		t.Fatalf("handshake work on the fixture: %v", err)
	}
	leaf, err := x509.ParseCertificate(leafDER)
	if err != nil {
		t.Fatal(err)
	}
	inter, err := x509.ParseCertificate(interDER)
	if err != nil {
		t.Fatal(err)
	}
	root, err := x509.ParseCertificate(rootDER)
	if err != nil {
		t.Fatal(err)
	}
	// The chain is what the doc says: RSA-2048 root and intermediate, an ECDSA
	// P-256 leaf, valid over the whole check time.
	if root.PublicKeyAlgorithm != x509.RSA || inter.PublicKeyAlgorithm != x509.RSA || leaf.PublicKeyAlgorithm != x509.ECDSA ||
		leaf.SignatureAlgorithm != x509.SHA256WithRSA || inter.SignatureAlgorithm != x509.SHA256WithRSA {
		t.Fatalf("algorithms: root %v, intermediate %v (signed %v), leaf %v (signed %v)", root.PublicKeyAlgorithm,
			inter.PublicKeyAlgorithm, inter.SignatureAlgorithm, leaf.PublicKeyAlgorithm, leaf.SignatureAlgorithm)
	}
	if !fixtureTime.After(leaf.NotBefore) || !fixtureTime.Before(leaf.NotAfter) {
		t.Fatalf("fixture time %v outside the leaf's validity %v..%v", fixtureTime, leaf.NotBefore, leaf.NotAfter)
	}
	// A wrong host or a wrong digest fails: the work really checks.
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: "other.invalid", Roots: fx.roots, CurrentTime: fixtureTime}); err == nil {
		t.Fatal("the chain verified for another host")
	}
	saved := fixtureDigest
	fixtureDigest = sha256.Sum256([]byte("another transcript"))
	err = fx.handshake()
	fixtureDigest = saved
	if err == nil {
		t.Fatal("the handshake work accepted a signature over another digest")
	}
}

func TestParseHeader(t *testing.T) {
	if err := parseHeader(); err != nil {
		t.Fatal(err)
	}
}

func TestPercentile(t *testing.T) {
	ms := func(v ...int) []time.Duration {
		var out []time.Duration
		for _, x := range v {
			out = append(out, time.Duration(x)*time.Microsecond)
		}
		return out
	}
	for _, c := range []struct {
		in   []time.Duration
		q    float64
		want int64
	}{
		{nil, 0.5, 0},
		{ms(7), 0.9, 7},
		{ms(5, 1, 4, 2, 3), 0.5, 3},
		{ms(1, 2, 3, 4, 5, 6, 7, 8, 9, 10), 0.9, 9},
		{ms(1, 2, 3, 4, 5, 6, 7, 8, 9, 10), 0.5, 5},
		{[]time.Duration{1500 * time.Nanosecond}, 0.5, 2}, // rounded up
		{[]time.Duration{-3 * time.Microsecond}, 0.5, 0},  // a negative reading counts as 0
	} {
		if got := percentile(c.in, c.q); got != c.want {
			t.Errorf("percentile(%v, %v) = %d, want %d", c.in, c.q, got, c.want)
		}
	}
}

// TestMeasure is the microbenchmark the center relies on: it runs the whole
// self-test as the agent does and logs the numbers (go test -v shows them).
func TestMeasure(t *testing.T) {
	start := time.Now()
	p, err := Measure(context.Background(), Options{Load1: func() float64 { return 0.25 }})
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("self-test took %v: %+v", took, p)
	if !p.WellFormed() || p.Version != proto.PerfVersion || p.Load1 != 0.25 || p.CPUs < 1 {
		t.Fatalf("not a well-formed measurement: %+v", p)
	}
	if p.TLSMicros < 1 || p.ParseMicros < 1 || p.ParseMicros >= p.TLSMicros {
		t.Fatalf("CPU parts: handshake %d µs, header %d µs", p.TLSMicros, p.ParseMicros)
	}
	if hasWake() && (p.WakeMicros < 1 || p.WakeP90Micros < p.WakeMicros) {
		t.Fatalf("wake-up delay: median %d µs, p90 %d µs", p.WakeMicros, p.WakeP90Micros)
	}
	// "A few hundred milliseconds" on a router; a test host, even a busy one,
	// is far below the bound.
	if took > 5*time.Second {
		t.Fatalf("the self-test took %v", took)
	}
}

func TestMeasureBadLoad(t *testing.T) {
	p, err := Measure(context.Background(), Options{WakeSamples: 2, CPURuns: 1, Load1: func() float64 { return -1 }})
	if err != nil || p.Load1 != 0 || !p.WellFormed() {
		t.Fatalf("%+v, %v", p, err)
	}
}

func TestMeasureCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Measure(ctx, Options{}); err == nil {
		t.Fatal("a cancelled self-test returned a measurement")
	}
}

// TestBestStopsAtBudget: a part that is slow stops after two measured runs
// once the budget is spent, and best reports the least run.
func TestBestStopsAtBudget(t *testing.T) {
	runtime.LockOSThread() // threadCPU reads this thread's clock
	defer runtime.UnlockOSThread()
	runs := 0
	least, err := best(context.Background(), Options{CPURuns: 5, CPUBudget: time.Nanosecond}, func() error {
		runs++
		spin(time.Duration(runs) * time.Millisecond) // runs get slower
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if runs != 3 { // the warm-up and two measured runs
		t.Fatalf("%d runs", runs)
	}
	if least < 1000 || least > 3000 { // the first measured run: about 2 ms of CPU
		t.Fatalf("least run %d µs", least)
	}
}

// spin burns about d of CPU time on the calling thread.
func spin(d time.Duration) {
	for start := threadCPU(); threadCPU()-start < d; {
		sink++
	}
}

func BenchmarkHandshake(b *testing.B) {
	fx, err := loadFixture()
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if err := fx.handshake(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseHeader(b *testing.B) {
	for b.Loop() {
		if err := parseHeader(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMeasure(b *testing.B) {
	for b.Loop() {
		if _, err := Measure(context.Background(), Options{}); err != nil {
			b.Fatal(err)
		}
	}
}
