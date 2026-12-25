//go:build http3

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/probe"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/settings"
	"go.cloud.me/test-agent/runtime/upgrade"
)

type syncLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *syncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *syncLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type oneName struct{}

func (oneName) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
}

// A write goes through the whole program: the center sends the task again and
// again, on one connection, after a reconnect and after a restart of the agent,
// and the server gets one request. The agent's log at its finest level and the
// files it leaves have nothing of the request.
func TestWriteReachesTheServerOnce(t *testing.T) {
	const secret = "cmtsecret-7f3a"
	ca := testcert.NewCA(t)
	var requests atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		requests.Add(1)
		w.Header().Set("Set-Cookie", secret)
		_, _ = w.Write(b)
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{ca.Leaf(t, time.Time{}, time.Time{}, "api.test")}, NextProtos: []string{"h2", "http/1.1"}}
	srv.StartTLS()
	defer srv.Close()

	log := &syncLog{}
	logger := slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	m := measurementFor([]proto.Capability{proto.CapAPI, proto.CapIPv4}, probe.Options{RootCAs: ca.Pool, Resolver: oneName{},
		LocalNets: func() (netguard.LocalNets, error) { return netguard.LocalNets{}, nil },
		WrapGuardForTest: func(c netguard.Checker) netguard.Checker {
			return netguardtest.Allow(c, netip.MustParseAddr("127.0.0.1"))
		}})
	// The center's clock is an hour off the node's.
	const skew = time.Hour
	c := fakegw.Start(t, fakegw.Options{ListFallback: true, ClockSkew: skew, Tokens: map[string]string{"tok": "nApi1"},
		Config: proto.NodeConfig{HeartbeatSec: 1, AllowedKinds: proto.AllKinds()}})
	root := t.TempDir()
	prof, _ := platform.For(proto.PlatformLinux)
	prof.ConfigDir, prof.StateDir = filepath.Join(root, "etc"), filepath.Join(root, "var")
	prof.RunDir, prof.BinDir = filepath.Join(root, "run"), filepath.Join(root, "bin")
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	wctx, wcancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer wcancel()
	start := func() (s *fakegw.Session, stop func()) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- agent.Run(ctx, agent.Config{Profile: prof,
				Settings: settings.Settings{Token: "tok", CenterURL: c.URL, FallbackURL: c.Gateway("fallback").URL,
					Channel: "stable", UpgradeHealth: time.Minute, ClockWait: time.Second},
				Runner: m.runner, Traffic: m.traffic, Caps: m.caps,
				Self: upgrade.Binary{Version: "v1.0.0", Path: filepath.Join(root, "self")}, Arch: proto.ArchAMD64,
				ReleaseKey: pub, TLS: &tls.Config{RootCAs: c.RootCAs}, Log: logger,
				UpgradeChecker: netguardtest.Loopback(t, netip.MustParseAddr("127.0.0.1")),
				BackoffMin:     10 * time.Millisecond, BackoffMax: 100 * time.Millisecond})
		}()
		s, err := c.NextSession(wctx)
		if err != nil {
			t.Fatal(err)
		}
		return s, func() {
			cancel()
			if err := <-done; err != nil {
				t.Errorf("Run = %v", err)
			}
		}
	}
	result := func(s *fakegw.Session, id string) proto.Result {
		t.Helper()
		f, err := s.WaitFor(wctx, proto.TypeResult, id)
		if err != nil {
			t.Fatal(err)
		}
		r, _ := proto.Payload[proto.Result](f)
		return r
	}

	s, stop := start()
	center := func() time.Time { return time.Now().Add(skew) }
	time.Sleep(2100 * time.Millisecond) // a task of the first two seconds is refused
	write := func(id string) proto.Task {
		now := center()
		return proto.Task{TaskID: id, TestID: "tApi", Kind: proto.KindAPI, DeadlineUnixMs: now.Add(time.Minute).UnixMilli(),
			Params: fmt.Appendf(nil, `{"url":"https://api.test:%d/v1?key=%s","method":"POST","headers":[{"name":"Authorization","value":"%s"}],
				"body":"{\"password\":\"%s\"}","checks":[{"type":"json","name":"password","op":"eq","want":"%s"}],"capture":true,"once":true,"issued_at_ms":%d}`,
				netip.MustParseAddrPort(srv.Listener.Addr().String()).Port(), secret, secret, secret, secret, now.UnixMilli())}
	}
	first := write("kWrite1")
	for range 3 {
		_ = s.SendTask(first)
	}
	r := result(s, "kWrite1")
	var data proto.APIResult
	if err := json.Unmarshal(r.Data, &data); err != nil || r.Status != proto.StatusOK || !data.Sent || !data.Checks[0].OK || data.Excerpt == "" {
		t.Fatalf("%s/%s %s: %+v, %v", r.Status, r.Code, r.Message, data, err)
	}
	_ = s.SendTask(first)
	stop()

	s, stop = start() // a new process: it has forgotten the task
	_ = s.SendTask(first)
	if r := result(s, "kWrite1"); r.Status != proto.StatusRejected || r.Code != proto.CodeStaleTask {
		t.Errorf("a copy after the restart: %s/%s", r.Status, r.Code)
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("the server got %d requests", n)
	}
	time.Sleep(2100 * time.Millisecond)
	_ = s.SendTask(write("kWrite2"))
	if r := result(s, "kWrite2"); r.Status != proto.StatusOK || requests.Load() != 2 {
		t.Errorf("another task: %s/%s, %d requests in all", r.Status, r.Code, requests.Load())
	}
	stop()

	if out := log.String(); strings.Contains(out, secret) || out == "" {
		t.Errorf("the log repeats the request:\n%s", out)
	}
	files := 0
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			files++
			if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(secret)) {
				t.Errorf("%s has a part of the request", p)
			}
		}
		return nil
	})
	if files == 0 {
		t.Error("the agent left no files: nothing was looked at")
	}
}
