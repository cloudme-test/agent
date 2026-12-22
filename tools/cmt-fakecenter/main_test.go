package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"go.cloud.me/test-agent/internal/fakectl"
)

func TestKeygen(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"keygen", "-out", dir}, &bytes.Buffer{}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("keygen exit %d", code)
	}
	seed, _ := os.ReadFile(filepath.Join(dir, "release.key"))
	pub, _ := os.ReadFile(filepath.Join(dir, "release.pub"))
	s, err1 := base64.StdEncoding.DecodeString(strings.TrimSpace(string(seed)))
	p, err2 := base64.StdEncoding.DecodeString(strings.TrimSpace(string(pub)))
	if err1 != nil || err2 != nil || len(s) != ed25519.SeedSize || !ed25519.NewKeyFromSeed(s).Public().(ed25519.PublicKey).Equal(ed25519.PublicKey(p)) {
		t.Fatalf("keys do not match: %q %q", seed, pub)
	}
	st, _ := os.Stat(filepath.Join(dir, "release.key"))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("release.key mode %v", st.Mode().Perm())
	}
}

func TestKeygenNeedsOut(t *testing.T) {
	if code := run([]string{"keygen"}, &bytes.Buffer{}, &bytes.Buffer{}); code != 2 {
		t.Fatalf("keygen without -out: exit %d, want 2", code)
	}
}

func TestUsage(t *testing.T) {
	var errb bytes.Buffer
	if code := run(nil, &bytes.Buffer{}, &errb); code != 2 || !strings.Contains(errb.String(), "usage") {
		t.Fatalf("no command: %d %q", code, errb.String())
	}
	if code := run([]string{"frobnicate"}, &bytes.Buffer{}, &bytes.Buffer{}); code != 2 {
		t.Fatalf("unknown command: exit %d, want 2", code)
	}
}

func TestCtl(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.Error(w, "nope", http.StatusNotFound)
			return
		}
		if r.Method == http.MethodPost {
			w.Write([]byte(`{"posted":true}`))
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	var out bytes.Buffer
	if code := run([]string{"ctl", srv.URL + "/x"}, &out, &bytes.Buffer{}); code != 0 || !strings.Contains(out.String(), `"ok":true`) {
		t.Fatalf("GET: %d %q", code, out.String())
	}
	out.Reset()
	if code := run([]string{"ctl", srv.URL + "/x", `{"a":1}`}, &out, &bytes.Buffer{}); code != 0 || !strings.Contains(out.String(), "posted") {
		t.Fatalf("POST: %d %q", code, out.String())
	}
	if code := run([]string{"ctl", srv.URL + "/missing"}, &bytes.Buffer{}, &bytes.Buffer{}); code != 1 {
		t.Fatalf("404 exit %d, want 1", code)
	}
	if code := run([]string{"ctl"}, &bytes.Buffer{}, &bytes.Buffer{}); code != 2 {
		t.Fatalf("ctl without a URL: exit %d, want 2", code)
	}
	if code := run([]string{"ctl", "http://127.0.0.1:1/x"}, &bytes.Buffer{}, &bytes.Buffer{}); code != 1 {
		t.Fatalf("unreachable server: exit %d, want 1", code)
	}
}

// safeBuf is a bytes.Buffer that serve may write while the test reads it.
type safeBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func schemaDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "proto", "schema"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "frame.json")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestServeRefusesToStartWithoutTheSchemaDir(t *testing.T) {
	for name, dir := range map[string]string{"unset": "", "no frame.json": t.TempDir(), "missing": filepath.Join(t.TempDir(), "x")} {
		t.Setenv("CMT_SCHEMA_DIR", dir)
		var errb bytes.Buffer
		if code := run([]string{"serve", "-control", "127.0.0.1:0"}, &bytes.Buffer{}, &errb); code != 2 || !strings.Contains(errb.String(), "CMT_SCHEMA_DIR") {
			t.Fatalf("%s: exit %d %q, want 2 and a hint about CMT_SCHEMA_DIR", name, code, errb.String())
		}
	}
}

func TestServeRejectsBadArguments(t *testing.T) {
	t.Setenv("CMT_SCHEMA_DIR", schemaDir(t))
	for name, args := range map[string][]string{
		"bad token":           {"serve", "-token", "no-equals-sign"},
		"missing key file":    {"serve", "-release-key", filepath.Join(t.TempDir(), "nope")},
		"unknown flag":        {"serve", "-frobnicate"},
		"invalid key in file": {"serve", "-release-key", writeFile(t, "release.key", "not base64!")},
	} {
		if code := run(args, &bytes.Buffer{}, &bytes.Buffer{}); code != 2 {
			t.Fatalf("%s: exit %d, want 2", name, code)
		}
	}
}

// The control API has no authentication: serve binds it to a loopback address only,
// unless -control-any-address says that the caller means it.
func TestServeRefusesANonLoopbackControlAddress(t *testing.T) {
	t.Setenv("CMT_SCHEMA_DIR", schemaDir(t))
	for _, addr := range []string{"0.0.0.0:0", ":0", "[::]:0", "192.0.2.1:8480", "example.com:8480", "localhost.example.com:1", "bad"} {
		var errb bytes.Buffer
		if code := run([]string{"serve", "-control", addr}, &bytes.Buffer{}, &errb); code != 2 || !strings.Contains(errb.String(), "loopback") {
			t.Fatalf("-control %s: exit %d %q, want 2 and a word about loopback", addr, code, errb.String())
		}
	}
	for _, addr := range []string{"127.0.0.1:0", "127.0.0.2:0", "[::1]:0", "localhost:0"} {
		if err := checkControlAddr(addr, false); err != nil {
			t.Fatalf("-control %s refused: %v", addr, err)
		}
	}
	if err := checkControlAddr("0.0.0.0:0", true); err != nil {
		t.Fatalf("-control 0.0.0.0:0 with -control-any-address refused: %v", err)
	}
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

type server struct {
	center, control string
	caFile          string
	stderr          *safeBuf
	stop            context.CancelFunc
	done            chan int
	client          *http.Client
}

var startedRE = regexp.MustCompile(`center (https://\S+), control (http://\S+)`)

// startServe runs `serve` in the background on free ports and waits until it
// has printed where it listens.
func startServe(t *testing.T, dl string, extra ...string) *server {
	t.Helper()
	t.Setenv("CMT_SCHEMA_DIR", schemaDir(t))
	keys := t.TempDir()
	if code := run([]string{"keygen", "-out", keys}, &bytes.Buffer{}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("keygen exit %d", code)
	}
	s := &server{stderr: &safeBuf{}, done: make(chan int, 1), caFile: filepath.Join(t.TempDir(), "ca.pem")}
	args := append([]string{"-listen", "127.0.0.1:0", "-public-host", "127.0.0.1", "-token", "tok=nSrv1", "-dl", dl,
		"-release-key", filepath.Join(keys, "release.key"), "-ca-out", s.caFile, "-control", "127.0.0.1:0", "-heartbeat", "1"}, extra...)
	ctx, cancel := context.WithCancel(context.Background())
	s.stop = cancel
	go func() { s.done <- serve(ctx, args, s.stderr) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-s.done:
		case <-time.After(10 * time.Second):
			t.Error("serve did not return")
		}
	})
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if m := startedRE.FindStringSubmatch(s.stderr.String()); m != nil {
			s.center, s.control = m[1], m[2]
			break
		}
		if time.Now().After(end) {
			t.Fatalf("serve did not start; stderr: %q", s.stderr.String())
		}
	}
	ca, err := os.ReadFile(s.caFile)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		t.Fatalf("bad ca file %q", ca)
	}
	s.client = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	return s
}

func (s *server) exit(t *testing.T) int {
	t.Helper()
	s.stop()
	select {
	case code := <-s.done:
		s.done <- code // the cleanup reads it again
		return code
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not return after the stop")
		return -1
	}
}

func TestServe(t *testing.T) {
	dl := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dl, "agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "version v1.0.0\nlinux amd64 " + strings.Repeat("a", 64) + " 4 " + fakectl.DefaultDLPrefix + "agent/v1.0.0/x\n"
	if err := os.WriteFile(filepath.Join(dl, "agent", "stable.txt"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	s := startServe(t, dl)

	// The control API is up (also through the ctl command) and hands out the CA.
	var out bytes.Buffer
	if code := run([]string{"ctl", s.control + "/violations"}, &out, &bytes.Buffer{}); code != 0 || strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("ctl violations: %d %q", code, out.String())
	}
	out.Reset()
	if code := run([]string{"ctl", s.control + "/ca.pem"}, &out, &bytes.Buffer{}); code != 0 {
		t.Fatalf("ctl ca.pem: %d", code)
	}
	if ca, _ := os.ReadFile(s.caFile); !bytes.Equal(ca, out.Bytes()) {
		t.Fatal("/ca.pem differs from the -ca-out file")
	}
	// The manifest is published with the center's own prefix.
	resp, err := s.client.Get(s.center + "/dl/agent/stable.txt")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if want := strings.Replace(manifest, fakectl.DefaultDLPrefix, s.center+"/dl/", 1); string(body) != want {
		t.Fatalf("manifest served as %q, want %q", body, want)
	}
	// A clean stop exits 0.
	if code := s.exit(t); code != 0 {
		t.Fatalf("serve exit %d, want 0; stderr: %q", code, s.stderr.String())
	}
}

func TestServeExitsWithOneOnAViolation(t *testing.T) {
	s := startServe(t, t.TempDir())
	// A first frame that is not a hello is a protocol violation.
	wsURL := "wss" + strings.TrimPrefix(s.center, "https") + "/v1/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: s.client})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"heartbeat","seq":1,"data":{}}`)); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		resp, err := http.Get(s.control + "/violations")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if strings.TrimSpace(string(b)) != "[]" {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the center did not record a violation")
		}
	}
	if code := s.exit(t); code != 1 || !strings.Contains(s.stderr.String(), "VIOLATION:") {
		t.Fatalf("serve exit %d, want 1 with a VIOLATION line; stderr: %q", code, s.stderr.String())
	}
}
