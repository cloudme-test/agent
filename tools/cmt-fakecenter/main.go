// Command cmt-fakecenter is the test center used by the agent packaging tests.
// It is not part of any release.
//
//	cmt-fakecenter keygen -out DIR
//	cmt-fakecenter serve -listen ADDR -public-host HOST [-host NAME]... [-token TOKEN=NODEID]... \
//	    -dl DIR -release-key FILE -ca-out FILE -control ADDR [-control-any-address] [-heartbeat SEC]
//	cmt-fakecenter ctl URL [JSON]
//
// serve runs the fake center (register, bootstrap, /dl/ and the fallback
// gateway of agent/internal/fakegw) until SIGINT or SIGTERM and exposes the
// control API of agent/internal/fakectl on -control, plain HTTP without any
// authentication (anyone who reaches it can register tokens' nodes, push upgrades and
// tasks): serve refuses an address that is not a loopback one unless
// -control-any-address is given as well. It checks every frame and request against the protocol
// schemas, so CMT_SCHEMA_DIR must point at agent/proto/schema (tools built
// with -trimpath cannot find it themselves); without it serve exits with 2.
// The exit code is 1 when the center recorded a contract violation (printed
// to stderr), else 0.
//
// An agent started against this center must trust the CA written to -ca-out
// (CMT_EXTRA_CA). An agent built with the cmt_testkey tag also needs
// CMT_TEST_ALLOW_LOOPBACK_DOWNLOADS=1 in its environment to self-upgrade from
// a center on 127.0.0.1: the production download guard refuses loopback
// addresses. Release builds never accept that variable.
//
// ctl is a minimal HTTP client for the control API (GET without JSON, POST
// with it) so that test containers need neither curl nor jq: it prints the
// response body and exits 0 for a 2xx answer, else 1.
package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"go.cloud.me/test-agent/internal/fakectl"
	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: cmt-fakecenter keygen|serve|ctl ...")
		return 2
	}
	switch args[0] {
	case "keygen":
		return keygen(args[1:], stderr)
	case "serve":
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		return serve(ctx, args[1:], stderr)
	case "ctl":
		return ctl(args[1:], stdout, stderr)
	}
	fmt.Fprintln(stderr, "unknown command", args[0])
	return 2
}

func keygen(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", "output directory")
	if fs.Parse(args) != nil || *out == "" {
		return 2
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err == nil {
		err = os.MkdirAll(*out, 0o755)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(*out, "release.key"), []byte(base64.StdEncoding.EncodeToString(priv.Seed())+"\n"), 0o600)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(*out, "release.pub"), []byte(base64.StdEncoding.EncodeToString(pub)+"\n"), 0o644)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func loadKey(path string) (ed25519.PrivateKey, error) {
	if path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("invalid release key in %s", path)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// checkControlAddr refuses a control address whose host is not a loopback address (or
// localhost), unless anyAddr is set: the control API has no authentication.
func checkControlAddr(addr string, anyAddr bool) error {
	if anyAddr {
		return nil
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("-control %s: %v (a loopback address and a port, such as 127.0.0.1:8480)", addr, err)
	}
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("-control %s: the control API has no authentication and is bound to a loopback address only; "+
		"add -control-any-address to bind it to %q anyway", addr, host)
}

// serve runs the center until ctx is done and returns the exit code.
func serve(ctx context.Context, args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	listen := fs.String("listen", "127.0.0.1:8443", "center and fallback gateway address")
	host := fs.String("public-host", "127.0.0.1", "host written into URLs")
	dl := fs.String("dl", "", "directory served under /dl/")
	keyFile := fs.String("release-key", "", "release.key written by keygen")
	caOut := fs.String("ca-out", "", "write the test CA here")
	control := fs.String("control", "127.0.0.1:8480", "control API address (plain HTTP, no authentication: loopback only)")
	controlAny := fs.Bool("control-any-address", false, "allow a -control address that is not a loopback one")
	hb := fs.Int("heartbeat", 5, "NodeConfig.heartbeat_sec")
	var hosts, tokens multi
	fs.Var(&hosts, "host", "extra certificate name or IP (repeatable)")
	fs.Var(&tokens, "token", "TOKEN=NODEID (repeatable)")
	if fs.Parse(args) != nil {
		return 2
	}
	if err := checkControlAddr(*control, *controlAny); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if dir := os.Getenv("CMT_SCHEMA_DIR"); dir == "" {
		fmt.Fprintln(stderr, "set CMT_SCHEMA_DIR to agent/proto/schema: the fake center checks every frame against it")
		return 2
	} else if _, err := os.Stat(filepath.Join(dir, "frame.json")); err != nil {
		fmt.Fprintln(stderr, "CMT_SCHEMA_DIR:", err)
		return 2
	}
	key, err := loadKey(*keyFile)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	tok := map[string]string{}
	for _, t := range tokens {
		k, v, ok := strings.Cut(t, "=")
		if !ok {
			fmt.Fprintln(stderr, "bad -token", t)
			return 2
		}
		tok[k] = v
	}
	c, err := fakegw.New(fakegw.Options{Addr: *listen, PublicHost: *host, Hosts: hosts, Tokens: tok, DLDir: *dl, Gateways: []string{"hk"},
		Config: proto.NodeConfig{HeartbeatSec: *hb}})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer c.Close()
	// The fallback is served by the listed gateway hk (as agent.cloud.me is by
	// a listed gateway in production), whose own paths stay down: every session
	// goes through the fallback, and the agent signs its challenge only because
	// the nonce names a gateway of its list (session Fallback=true).
	if err := c.Gateway("hk").SetDown(true); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	c.SetFallbackGateway("hk")
	if *caOut != "" {
		if err := os.WriteFile(*caOut, c.CAPEM, 0o644); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	k := fakectl.New(c, key, *dl)
	go k.Run(ctx)
	if err := k.PublishManifests(); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ln, err := net.Listen("tcp", *control)
	if err != nil {
		fmt.Fprintln(stderr, "control:", err)
		return 1
	}
	srv := &http.Server{Handler: k.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(stderr, "control:", err)
			stop()
		}
	}()
	fmt.Fprintf(stderr, "cmt-fakecenter: center %s, control http://%s\n", c.URL, ln.Addr())
	<-ctx.Done()
	_ = srv.Close()
	if v := c.Violations(); len(v) > 0 {
		for _, s := range v {
			fmt.Fprintln(stderr, "VIOLATION:", s)
		}
		return 1
	}
	return 0
}

func ctl(args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 || len(args) > 2 {
		fmt.Fprintln(stderr, "usage: cmt-fakecenter ctl URL [JSON]")
		return 2
	}
	var resp *http.Response
	var err error
	client := &http.Client{Timeout: 10 * time.Minute}
	if len(args) == 2 {
		resp, err = client.Post(args[0], "application/json", bytes.NewBufferString(args[1]))
	} else {
		resp, err = client.Get(args[0])
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer resp.Body.Close()
	_, _ = io.Copy(stdout, resp.Body)
	if resp.StatusCode/100 != 2 {
		fmt.Fprintf(stderr, "HTTP %d\n", resp.StatusCode)
		return 1
	}
	return 0
}
