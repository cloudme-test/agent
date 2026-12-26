// Package perf measures how much the agent's own processing adds to the times
// it reports (v1.2, node-perf): a short self-test at start and about hourly
// whose result travels in the next heartbeat (proto.Perf). The center turns it
// into a per-result estimate and marks a result only when the node's own share
// could change its time by a meaningful margin.
//
// Three things are measured, each the way a task meets it:
//
//   - the CPU work of the client side of a TLS 1.3 handshake as the agent's
//     HTTP client makes it (crypto/tls with the groups of tlsx.Groups: an
//     X25519MLKEM768 key exchange that the server accepts, plus the X25519
//     share sent with it; the key schedule; decrypting the server's flight;
//     parsing and checking a two-certificate RSA-2048 chain; checking the
//     server's ECDSA P-256 signature), the least of several runs, in the
//     thread's CPU time: a run that another process interrupted does not
//     count the interruption;
//   - the CPU work of reading an HTTP/1.1 response header, the same way;
//   - how late a parked goroutine notices that its file descriptor became
//     readable (Linux: a timerfd, macOS: a socket that a thread writes to;
//     through the same poller as every socket read): the median, p90 and,
//     since v1.3 (proto.PerfV2), the p99 and the share of the samples later
//     than 1 ms, the tail a busy node adds to the answers it still reads
//     through the poller (TCP connects, TLS, HTTP; the ICMP and UDP probes
//     read the kernel's receive stamps); and how late a 1 ms sleep ends; all
//     under the load of the moment.
//
// The CPU parts run on a thread of their own at nice 10 (Linux), so a busy
// node's real work goes first; afterwards the thread gets its priority back
// or ends (cpuWorker). On macOS they run at normal priority (perf_darwin.go).
// The wake-up part runs at normal priority, because tasks do.
package perf

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"errors"
	"fmt"
	"math"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"time"

	"go.cloud.me/test-agent/proto"
)

//go:generate go run gen_fixture.go

// The fixture chain (gen_fixture.go writes it): a self-signed RSA-2048 root, an
// RSA-2048 intermediate, an ECDSA P-256 leaf for fixtureHost, valid from 2026
// to 2046, and the leaf's signature over fixtureDigest. The private keys were
// thrown away; nothing trusts the root.
var (
	//go:embed fixture/root.der
	rootDER []byte
	//go:embed fixture/inter.der
	interDER []byte
	//go:embed fixture/leaf.der
	leafDER []byte
	//go:embed fixture/cv.sig
	cvSig []byte
)

const fixtureHost = "perf.cloudme-test.invalid"

// fixtureTime is when the chain is checked: inside its validity whatever the
// node's clock says.
var fixtureTime = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

// fixtureDigest is what the leaf signed, standing in for a transcript hash.
var fixtureDigest = sha256.Sum256([]byte("cloudme-test perf fixture: CertificateVerify"))

// serverFlightBytes is about the size of a TLS 1.3 server's encrypted flight
// (EncryptedExtensions, Certificate with two certificates, CertificateVerify,
// Finished).
const serverFlightBytes = 4096

// Options tune Measure. Zero values take the defaults.
type Options struct {
	// CPURuns is the number of measured runs of each CPU part after one
	// warm-up run; default 5. CPUBudget stops a part early once its runs have
	// used this much CPU time, after at least two measured runs (a MIPS router
	// needs tens of milliseconds a handshake); default 150 ms.
	CPURuns   int
	CPUBudget time.Duration
	// WakeSamples is the number of wake-up and sleep samples; default 100,
	// enough for a p99 that is not just the slowest sample (each sample waits
	// about 2 Gap: some 200 ms, mostly asleep). Gap is the timer each sample
	// waits for; default 1 ms.
	WakeSamples int
	Gap         time.Duration
	// Load1 reads the 1-minute load (sysinfo.Reader.Load1); nil reports 0.
	Load1 func() float64
}

func (o Options) withDefaults() Options {
	if o.CPURuns <= 0 {
		o.CPURuns = 5
	}
	if o.CPUBudget <= 0 {
		o.CPUBudget = 150 * time.Millisecond
	}
	if o.WakeSamples <= 0 {
		o.WakeSamples = 100
	}
	if o.Gap <= 0 {
		o.Gap = time.Millisecond
	}
	if o.Load1 == nil {
		o.Load1 = func() float64 { return 0 }
	}
	return o
}

// Measure runs the self-test once and returns a well-formed proto.Perf. It
// takes about 100 ms on a server and a few hundred on a slow router; ctx cuts
// it short with ctx's error.
func Measure(ctx context.Context, o Options) (proto.Perf, error) {
	o = o.withDefaults()
	p := proto.Perf{Version: proto.PerfVersion, CPUs: runtime.NumCPU(), Load1: o.Load1()}
	if math.IsNaN(p.Load1) || p.Load1 < 0 || p.Load1 > math.MaxFloat32 {
		p.Load1 = 0
	}
	p.CPUs = min(max(p.CPUs, 1), proto.MaxPerfCPUs)
	// The wake-up part first: the CPU part's garbage would otherwise be
	// collected in the middle of it.
	w, err := measureWake(ctx, o)
	if err != nil {
		return proto.Perf{}, err
	}
	p.WakeMicros, p.WakeP90Micros, p.WakeP99Micros, p.SleepP90Micros = w.wakeP50, w.wakeP90, w.wakeP99, w.sleepP90
	p.WakeOver1msShare = w.over1ms
	c, err := measureCPU(ctx, o)
	if err != nil {
		return proto.Perf{}, err
	}
	p.TLSMicros, p.ParseMicros = c.tls, c.parse
	clamp := func(v *int64) { *v = min(max(*v, 0), proto.MaxPerfMicros) }
	for _, v := range []*int64{&p.TLSMicros, &p.ParseMicros, &p.WakeMicros, &p.WakeP90Micros, &p.WakeP99Micros, &p.SleepP90Micros} {
		clamp(v)
	}
	p.WakeP90Micros = max(p.WakeP90Micros, p.WakeMicros)
	p.WakeP99Micros = max(p.WakeP99Micros, p.WakeP90Micros)
	if !(p.WakeOver1msShare >= 0 && p.WakeOver1msShare <= 1) { // NaN too
		p.WakeOver1msShare = 0
	}
	if !p.WellFormed() {
		return proto.Perf{}, fmt.Errorf("perf: measurement out of bounds: %+v", p)
	}
	return p, nil
}

type cpuResult struct {
	tls, parse int64 // microseconds
	err        error
}

// measureCPU runs the CPU parts on a thread of their own at a low priority
// (cpuWorker).
func measureCPU(ctx context.Context, o Options) (cpuResult, error) {
	fx, err := loadFixture()
	if err != nil {
		return cpuResult{}, err
	}
	done := make(chan cpuResult, 1)
	go cpuWorker(ctx, o, fx, done)
	r := <-done // best checks ctx between runs, so this returns soon after a cancel
	return r, r.err
}

// cpuWorker locks its goroutine to its thread, lowers the thread's priority,
// measures and sends the result to done. No other goroutine ever runs at the
// lowered priority:
//   - when the thread's priority can be put back (the agent may raise it
//     again: root, or CAP_SYS_NICE), it is, and the thread returns to the
//     runtime;
//   - otherwise the goroutine ends still locked, and the runtime ends the
//     thread with it;
//   - the main thread, which the runtime never ends (it would park it at the
//     lowered priority for good), is not lowered: the worker stays on it,
//     locked, and measures from a second worker, which that lock keeps off
//     the main thread.
func cpuWorker(ctx context.Context, o Options, fx *fixture, done chan<- cpuResult) {
	runtime.LockOSThread()
	if onMainThread() {
		inner := make(chan cpuResult, 1)
		go cpuWorker(ctx, o, fx, inner)
		r := <-inner
		runtime.UnlockOSThread()
		done <- r
		return
	}
	restore := lowerPriority()
	var r cpuResult
	r.tls, r.err = best(ctx, o, fx.handshake)
	if r.err == nil {
		r.parse, r.err = best(ctx, o, parseHeader)
	}
	if restore() {
		runtime.UnlockOSThread()
	}
	done <- r
}

// best runs f once to warm up, then up to o.CPURuns times, and returns the
// least CPU time of a run in microseconds (at least 1).
func best(ctx context.Context, o Options, f func() error) (int64, error) {
	if err := f(); err != nil {
		return 0, err
	}
	least, spent := time.Duration(math.MaxInt64), time.Duration(0)
	for i := 0; i < o.CPURuns; i++ {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if i >= 2 && spent >= o.CPUBudget {
			break
		}
		start := threadCPU()
		if err := f(); err != nil {
			return 0, err
		}
		d := threadCPU() - start
		least, spent = min(least, d), spent+d
	}
	return max(least.Microseconds(), 1), nil
}

// fixture is the parsed material of one Measure.
type fixture struct {
	roots     *x509.CertPool
	server    *ecdh.PublicKey // the server's X25519 key share
	kemCT     []byte          // an ML-KEM-768 ciphertext, the server's half of the hybrid share
	flight    []byte          // the sealed server flight
	flightKey []byte
	nonce     [12]byte
}

func loadFixture() (*fixture, error) {
	root, err := x509.ParseCertificate(rootDER)
	if err != nil {
		return nil, fmt.Errorf("perf: fixture root: %w", err)
	}
	fx := &fixture{roots: x509.NewCertPool(), flightKey: make([]byte, 16)}
	fx.roots.AddCert(root)
	srv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	fx.server = srv.PublicKey()
	// Decapsulation does the same work for any well-formed ciphertext (a
	// foreign one gives the implicit-rejection key), so one made for another
	// key stands in for the server's answer to each handshake's fresh key.
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		return nil, err
	}
	_, fx.kemCT = dk.EncapsulationKey().Encapsulate()
	gcm, err := newGCM(fx.flightKey)
	if err != nil {
		return nil, err
	}
	fx.flight = gcm.Seal(nil, fx.nonce[:], make([]byte, serverFlightBytes), nil)
	return fx, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// sink keeps the results of the handshake's key derivations alive.
var sink byte

// handshake does the CPU work of the client side of one TLS 1.3 handshake
// with an X25519MLKEM768 key exchange and an ECDSA P-256 server certificate
// issued under an RSA-2048 chain (RFC 8446, sections 4.4 and 7.1).
func (fx *fixture) handshake() error {
	// Key exchange: crypto/tls sends an X25519MLKEM768 share and an X25519
	// share (one X25519 key serves both); the server answers the hybrid one:
	// the client decapsulates and computes the X25519 secret.
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		return err
	}
	sink ^= dk.EncapsulationKey().Bytes()[0] // the key share is encoded into the ClientHello
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	kemShared, err := dk.Decapsulate(fx.kemCT)
	if err != nil {
		return err
	}
	ecdhShared, err := priv.ECDH(fx.server)
	if err != nil {
		return err
	}
	shared := append(kemShared, ecdhShared...)
	// Key schedule (RFC 8446, 7.1): the early, handshake and master secrets,
	// the four traffic secrets with their keys and IVs, the finished keys.
	zero := make([]byte, sha256.Size)
	early, err := hkdf.Extract(sha256.New, zero, nil)
	if err != nil {
		return err
	}
	derived, err := hkdf.Expand(sha256.New, early, "tls13 derived", sha256.Size)
	if err != nil {
		return err
	}
	hs, err := hkdf.Extract(sha256.New, shared, derived)
	if err != nil {
		return err
	}
	if derived, err = hkdf.Expand(sha256.New, hs, "tls13 derived", sha256.Size); err != nil {
		return err
	}
	master, err := hkdf.Extract(sha256.New, zero, derived)
	if err != nil {
		return err
	}
	var finished []byte
	for _, s := range []struct {
		secret []byte
		label  string
	}{{hs, "c hs traffic"}, {hs, "s hs traffic"}, {master, "c ap traffic"}, {master, "s ap traffic"}} {
		traffic, err := hkdf.Expand(sha256.New, s.secret, "tls13 "+s.label, sha256.Size)
		if err != nil {
			return err
		}
		for _, k := range []struct {
			label string
			n     int
		}{{"tls13 key", 16}, {"tls13 iv", 12}, {"tls13 finished", sha256.Size}} {
			b, err := hkdf.Expand(sha256.New, traffic, k.label, k.n)
			if err != nil {
				return err
			}
			sink ^= b[0]
			if k.n == sha256.Size {
				finished = b
			}
		}
	}
	// The server's encrypted flight.
	gcm, err := newGCM(fx.flightKey)
	if err != nil {
		return err
	}
	if _, err := gcm.Open(nil, fx.nonce[:], fx.flight, nil); err != nil {
		return err
	}
	// Certificate: parse the chain and check it up to the root.
	leaf, err := x509.ParseCertificate(leafDER)
	if err != nil {
		return err
	}
	inter, err := x509.ParseCertificate(interDER)
	if err != nil {
		return err
	}
	inters := x509.NewCertPool() // per handshake, as crypto/tls builds it
	inters.AddCert(inter)
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: fixtureHost, Roots: fx.roots, Intermediates: inters,
		CurrentTime: fixtureTime}); err != nil {
		return err
	}
	// CertificateVerify: the server's signature over the transcript.
	pub, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	if !ok || !ecdsa.VerifyASN1(pub, fixtureDigest[:], cvSig) {
		return errors.New("perf: fixture signature does not verify")
	}
	// Finished: the server's and the client's MACs over the transcript.
	for range 2 {
		m := hmac.New(sha256.New, finished)
		m.Write(fixtureDigest[:])
		sink ^= m.Sum(nil)[0]
	}
	return nil
}

// responseHeader is a typical response header of a web server behind a CDN:
// 16 lines.
var responseHeader = strings.Join([]string{
	"HTTP/1.1 200 OK",
	"Date: Mon, 07 Dec 2026 08:00:00 GMT",
	"Content-Type: text/html; charset=utf-8",
	"Content-Length: 0",
	"Connection: keep-alive",
	"Cache-Control: max-age=0, private, must-revalidate",
	"ETag: \"5f2b8c1e-3a4d\"",
	"Last-Modified: Sun, 06 Dec 2026 23:15:42 GMT",
	"Vary: Accept-Encoding",
	"Server: cloudflare",
	"CF-RAY: 8f00aa11bb22cc33-HKG",
	"Strict-Transport-Security: max-age=31536000; includeSubDomains",
	"X-Content-Type-Options: nosniff",
	"X-Frame-Options: SAMEORIGIN",
	"Set-Cookie: session=abcdef0123456789; Path=/; Secure; HttpOnly; SameSite=Lax",
	"Alt-Svc: h3=\":443\"; ma=86400",
}, "\r\n") + "\r\n\r\n"

// parseHeader reads responseHeader with net/http, as the agent's HTTP client
// reads every response.
func parseHeader() error {
	resp, err := http.ReadResponse(bufio.NewReader(strings.NewReader(responseHeader)), nil)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK || len(resp.Header) < 10 {
		return fmt.Errorf("perf: parsed status %d with %d header fields", resp.StatusCode, len(resp.Header))
	}
	return resp.Body.Close()
}

// wakeResult is the wake-up part, in microseconds, and the share of the
// wake-up samples later than 1 ms (0 to 1).
type wakeResult struct {
	wakeP50, wakeP90, wakeP99, sleepP90 int64
	over1ms                             float64
}

// wakeTail fills the tail of w from the wake-up samples ds: the p99 and the
// share of the samples later than 1 ms, rounded to 4 decimals (proto.PerfV2).
// ds is sorted in place.
func (w *wakeResult) wakeTail(ds []time.Duration) {
	w.wakeP99 = percentile(ds, 0.99)
	if len(ds) == 0 {
		return
	}
	late := 0
	for _, d := range ds {
		if d > time.Millisecond {
			late++
		}
	}
	w.over1ms = math.Round(float64(late)/float64(len(ds))*1e4) / 1e4
}

// percentile returns the nearest-rank q-quantile (0 < q ≤ 1) of ds in
// microseconds, rounded up; 0 for none. ds is sorted in place.
func percentile(ds []time.Duration, q float64) int64 {
	if len(ds) == 0 {
		return 0
	}
	slices.Sort(ds)
	i := min(max(int(math.Ceil(q*float64(len(ds))))-1, 0), len(ds)-1)
	d := max(ds[i], 0)
	return int64((d + time.Microsecond - 1) / time.Microsecond)
}

// sleepOvershoot returns how much later than gap a sleep of gap ended.
func sleepOvershoot(gap time.Duration) time.Duration {
	start := time.Now()
	time.Sleep(gap)
	return time.Since(start) - gap
}
