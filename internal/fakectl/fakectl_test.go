package fakectl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/netguard/netguardtest"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/settings"
	"go.cloud.me/test-agent/runtime/tasks/taskstest"
	"go.cloud.me/test-agent/runtime/upgrade"
)

func TestControllerDrivesAnAgent(t *testing.T) {
	dl := t.TempDir()
	c := fakegw.Start(t, fakegw.Options{Tokens: map[string]string{"tok": "nCtl1"}, DLDir: dl,
		Config: proto.NodeConfig{HeartbeatSec: 1}, ListFallback: true})
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	k := New(c, priv, dl)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go k.Run(ctx)

	root := t.TempDir()
	prof, _ := platform.For(proto.PlatformLinux)
	prof.ConfigDir, prof.StateDir, prof.RunDir, prof.BinDir = root+"/etc", root+"/var", root+"/run", root+"/bin"
	self := filepath.Join(root, "pkg-agent")
	_ = os.WriteFile(self, []byte("#!/bin/sh\necho v1.0.0\n"), 0o755)
	done := make(chan error, 1)
	yes := true
	go func() {
		done <- agent.Run(ctx, agent.Config{Profile: prof,
			Settings: settings.Settings{Token: "tok", CenterURL: c.URL, FallbackURL: c.Gateway("fallback").URL,
				Channel: "stable", UpgradeHealth: time.Minute},
			Runner: &taskstest.Fake{}, Caps: []proto.Capability{proto.CapDNSTCP, proto.CapICMP4},
			Self: upgrade.Binary{Version: "v1.0.0", Path: self}, Arch: proto.ArchAMD64,
			ReleaseKey: pub, TLS: &tls.Config{RootCAs: c.RootCAs},
			// The fake center listens on 127.0.0.1, which the production guard
			// refuses as an upgrade download address.
			UpgradeChecker: netguardtest.Loopback(t, netip.MustParseAddr("127.0.0.1")),
			// v1.5 hello facts and the container facts (container_engine, container_rootless), shown by the sessions of the control API.
			NetType: func() string { return proto.NetCellular }, Emulator: &yes, PackageVersion: "1.5.0-1",
			ContainerEngine: proto.ContainerPodman, ContainerRootless: &yes,
			BackoffMin: 10 * time.Millisecond, BackoffMax: 100 * time.Millisecond})
	}()

	srv := httptest.NewServer(k.Handler())
	defer srv.Close()
	get := func(path string) (int, []byte) {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var b json.RawMessage
		_ = json.NewDecoder(resp.Body).Decode(&b)
		return resp.StatusCode, b
	}
	code, body := get("/wait?node=nCtl1&version=v1.0.0&arch=amd64&platform=linux&cap=dns_tcp&timeout=20")
	if code != 200 {
		t.Fatalf("wait: %d %s", code, body)
	}
	for _, want := range []string{`"net_type":"cellular"`, `"emulator":true`, `"package_version":"1.5.0-1"`,
		`"container_engine":"podman"`, `"container_rootless":true`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("session %s lacks %s", body, want)
		}
	}
	if code, _ := get("/wait?node=nCtl1&version=v9.9.9&timeout=1"); code != http.StatusRequestTimeout {
		t.Fatalf("wait for a version that never comes: %d", code)
	}
	if err := k.Task("nCtl1", "kCtl1", proto.KindDNS, json.RawMessage(`{"name":"example.com"}`)); err != nil {
		t.Fatal(err)
	}
	if code, body := get("/result?task=kCtl1&timeout=20"); code != 200 || !strings.Contains(string(body), `"acks":1,"count":1,`) {
		t.Fatalf("result: %d %s (want one result and one result_ack)", code, body)
	}

	_ = os.WriteFile(filepath.Join(dl, "agent-v2"), []byte("#!/bin/sh\necho v2.0.0\n"), 0o755)
	up, err := k.Offer("nCtl1", "agent-v2", proto.PlatformLinux, proto.ArchAMD64)
	if err != nil || up.Version != "v2.0.0" || !proto.VerifyUpgrade(pub, up, proto.PlatformLinux, proto.ArchAMD64) {
		t.Fatalf("offer: %+v %v", up, err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, agent.ErrRestart) {
			t.Fatalf("agent returned %v, want ErrRestart", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("agent did not restart after the offer")
	}
	if _, err := k.Offer("nobody", "agent-v2", proto.PlatformLinux, proto.ArchAMD64); err == nil {
		t.Fatal("offer to an unknown node succeeded")
	}
}

func TestPublishManifestsRewritesThePrefix(t *testing.T) {
	dl := t.TempDir()
	c := fakegw.Start(t, fakegw.Options{DLDir: dl})
	k := New(c, nil, dl)
	if err := k.PublishManifests(); err != nil { // no manifests yet: nothing to do
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(dl, "agent"), 0o755)
	in := "version v1.0.0\nlinux amd64 " + strings.Repeat("a", 64) + " 4 " + DefaultDLPrefix + "agent/v1.0.0/x\n"
	_ = os.WriteFile(filepath.Join(dl, "agent", "stable.txt"), []byte(in), 0o644)
	if err := k.PublishManifests(); err != nil {
		t.Fatal(err)
	}
	resp, err := c.Client.Get(c.URL + "/dl/agent/stable.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if want := strings.Replace(in, DefaultDLPrefix, c.URL+"/dl/", 1); string(b) != want {
		t.Fatalf("served %q, want %q", b, want)
	}
}

// The pointer of the macOS installer is served the same way, also where there is no stable.txt.
func TestPublishManifestsServesTheMacPointer(t *testing.T) {
	dl := t.TempDir()
	c := fakegw.Start(t, fakegw.Options{DLDir: dl})
	_ = os.MkdirAll(filepath.Join(dl, "agent"), 0o755)
	in := "version v1.0.0\nmacos arm64 " + strings.Repeat("a", 64) + " 4 " + DefaultDLPrefix + "agent/v1.0.0/x\n"
	_ = os.WriteFile(filepath.Join(dl, "agent", "stable-macos.txt"), []byte(in), 0o644)
	if err := New(c, nil, dl).PublishManifests(); err != nil {
		t.Fatal(err)
	}
	resp, err := c.Client.Get(c.URL + "/dl/agent/stable-macos.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if want := strings.Replace(in, DefaultDLPrefix, c.URL+"/dl/", 1); string(b) != want {
		t.Fatalf("served %q, want %q", b, want)
	}
}

// With a release key the controller also serves what the RAM variant's fetch.sh reads: the
// signed manifest of each channel (agent/<channel>.json) and of each version
// (agent/<version>/manifest-stable.json), with the URLs on this center and a release
// signature (proto.SignUpgrade) on every artifact.
func TestPublishManifestsSignsJSONManifests(t *testing.T) {
	dl := t.TempDir()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c := fakegw.Start(t, fakegw.Options{DLDir: dl})
	k := New(c, priv, dl)
	sumA, sumB := strings.Repeat("a", 64), strings.Repeat("b", 64)
	_ = os.MkdirAll(filepath.Join(dl, "agent", "v1.2.0"), 0o755)
	_ = os.WriteFile(filepath.Join(dl, "agent", "stable.txt"), []byte("version v1.0.0\nopenwrt mipsle_softfloat "+sumA+" 4 "+
		DefaultDLPrefix+"agent/v1.0.0/cloudme-test-agent-v1.0.0-router-mipsle_softfloat\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dl, "agent", "v1.2.0", "cloudme-test-agent-v1.2.0-router-mipsle_softfloat"), []byte("abcdef"), 0o644)
	_ = os.WriteFile(filepath.Join(dl, "agent", "v1.2.0", "SHA256SUMS"),
		[]byte(sumB+"  cloudme-test-agent-v1.2.0-router-mipsle_softfloat\n"), 0o644)
	if err := k.PublishManifests(); err != nil {
		t.Fatal(err)
	}
	type artifact struct {
		Platform  proto.Platform `json:"platform"`
		Arch      proto.Arch     `json:"arch"`
		URL       string         `json:"url"`
		SHA256    string         `json:"sha256"`
		Size      int64          `json:"size"`
		Signature string         `json:"signature"`
	}
	get := func(name string) (m struct {
		Version, Channel string
		Artifacts        []artifact
	}) {
		resp, err := c.Client.Get(c.URL + "/dl/" + name)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %s", name, resp.Status)
		}
		if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return m
	}
	for _, tc := range []struct {
		name, version, sum, file string
		size                     int64
		platform                 proto.Platform
	}{
		{"agent/stable.json", "v1.0.0", sumA, "agent/v1.0.0/cloudme-test-agent-v1.0.0-router-mipsle_softfloat", 4, proto.PlatformOpenWrt},
		{"agent/v1.2.0/manifest-stable.json", "v1.2.0", sumB, "agent/v1.2.0/cloudme-test-agent-v1.2.0-router-mipsle_softfloat", 6, proto.PlatformOpenWrt},
	} {
		m := get(tc.name)
		if m.Version != tc.version || m.Channel != "stable" {
			t.Fatalf("%s: version %q channel %q", tc.name, m.Version, m.Channel)
		}
		var found bool
		for _, a := range m.Artifacts {
			if a.Platform != tc.platform || a.Arch != "mipsle_softfloat" {
				continue
			}
			found = true
			u := proto.Upgrade{Version: m.Version, Channel: m.Channel, URL: a.URL, SHA256: a.SHA256, Size: a.Size, Signature: a.Signature}
			if a.URL != c.URL+"/dl/"+tc.file || a.SHA256 != tc.sum || a.Size != tc.size {
				t.Fatalf("%s: artifact %+v", tc.name, a)
			}
			if !proto.VerifyUpgrade(pub, u, a.Platform, a.Arch) {
				t.Fatalf("%s: the signature does not verify", tc.name)
			}
		}
		if !found {
			t.Fatalf("%s: no openwrt mipsle_softfloat artifact: %+v", tc.name, m.Artifacts)
		}
	}
	// Another version becomes the stable one; one without builds does not.
	if err := k.PublishStable("v1.2.0"); err != nil {
		t.Fatal(err)
	}
	if err := k.PublishStable("v9.9.9"); err == nil {
		t.Fatal("a version without builds became the stable one")
	}
	if m, want := get("agent/stable.json"), get("agent/v1.2.0/manifest-stable.json"); m.Version != "v1.2.0" || !reflect.DeepEqual(m, want) {
		t.Fatalf("agent/stable.json after PublishStable: %+v, want %+v", m, want)
	}
}

// rawNode is a hand-written agent session: just enough of the protocol to log
// in, send frames and read what the controller sends.
type rawNode struct {
	conn *websocket.Conn
	seq  uint64
}

func (n *rawNode) send(ctx context.Context, ft proto.FrameType, payload any) error {
	n.seq++
	b, err := proto.Encode(ft, n.seq, payload)
	if err != nil {
		return err
	}
	return n.conn.Write(ctx, websocket.MessageText, b)
}

func (n *rawNode) read(ctx context.Context) (proto.Frame, error) {
	_, b, err := n.conn.Read(ctx)
	if err != nil {
		return proto.Frame{}, err
	}
	return proto.Decode(b)
}

// dialNode logs in at wsURL and returns once the welcome arrived.
func dialNode(ctx context.Context, c *fakegw.Center, wsURL string, h proto.Hello, priv ed25519.PrivateKey) (*rawNode, error) {
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: c.RootCAs}}}})
	if err != nil {
		return nil, err
	}
	n := &rawNode{conn: conn}
	fail := func(err error) (*rawNode, error) { conn.CloseNow(); return nil, err }
	if err := n.send(ctx, proto.TypeHello, h); err != nil {
		return fail(err)
	}
	f, err := n.read(ctx)
	if err != nil || f.Type != proto.TypeChallenge {
		return fail(fmt.Errorf("want challenge, got %+v (%v)", f, err))
	}
	ch, err := proto.Payload[proto.Challenge](f)
	if err != nil {
		return fail(err)
	}
	if err := n.send(ctx, proto.TypeAuth, proto.Auth{NodeID: h.NodeID, Nonce: ch.Nonce, Signature: proto.SignAuth(priv, h.NodeID, ch.Nonce)}); err != nil {
		return fail(err)
	}
	if f, err = n.read(ctx); err != nil || f.Type != proto.TypeWelcome {
		return fail(fmt.Errorf("want welcome, got %+v (%v)", f, err))
	}
	return n, nil
}

func helloFor(nodeID, version string) proto.Hello {
	return proto.Hello{ProtocolVersion: proto.Version, NodeID: nodeID, AgentVersion: version, Platform: proto.PlatformLinux,
		OS: "linux", Arch: proto.ArchAMD64, Channel: proto.ChannelStable, MemTotalMB: 1, Capabilities: []proto.Capability{}}
}

func ctxT(t *testing.T, d time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !cond(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// sessionOf returns the controller's latest session of nodeID.
func (k *Controller) sessionOf(nodeID string) *fakegw.Session {
	k.mu.Lock()
	defer k.mu.Unlock()
	if t := k.nodes[nodeID]; t != nil {
		return t.s
	}
	return nil
}

func TestControlAPI(t *testing.T) {
	dl := t.TempDir()
	c := fakegw.Start(t, fakegw.Options{DLDir: dl, Gateways: []string{"hk"}, Config: proto.NodeConfig{HeartbeatSec: 60}})
	rpub, rpriv, _ := ed25519.GenerateKey(rand.Reader)
	k := New(c, rpriv, dl)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go k.Run(ctx)
	srv := httptest.NewServer(k.Handler())
	defer srv.Close()

	do := func(method, path, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	want := func(code int, got int, body string, what string) {
		t.Helper()
		if got != code {
			t.Fatalf("%s: HTTP %d %s, want %d", what, got, body, code)
		}
	}

	npub, npriv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nRaw1", npub)
	h := helloFor("nRaw1", "v1.2.3")
	h.Platform, h.Arch, h.Channel = proto.PlatformOpenWrt, proto.ArchMIPSLE, proto.ChannelBeta
	h.Capabilities = []proto.Capability{proto.CapDNSTCP, proto.CapICMP4}
	h.BufferedTasks = []string{"kOld1"}
	h.LastUpgrade = &proto.UpgradeReport{FromVersion: "v1.2.3", ToVersion: "v1.3.0", Outcome: proto.UpgradeFailed, Reason: "download", AtUnixMs: 1}
	node, err := dialNode(ctxT(t, 10*time.Second), c, c.Gateway("hk").URL, h, npriv)
	if err != nil {
		t.Fatal(err)
	}

	// /wait: every non-empty condition must hold; an empty node matches any node.
	q := "/wait?node=nRaw1&version=v1.2.3&arch=mipsle_softfloat&platform=openwrt&channel=beta&gateway=hk" +
		"&cap=dns_tcp&cap=icmp4&upgrade_reason=download&buffered=kOld1&timeout=10"
	code, body := do("GET", q, "")
	want(200, code, body, "wait with every condition")
	var info SessionInfo
	if err := json.Unmarshal([]byte(body), &info); err != nil || info.NodeID != "nRaw1" || !info.Connected || info.Gateway != "hk" ||
		info.Channel != "beta" || info.LastUpgrade == nil || info.LastUpgrade.Reason != "download" || info.SeenUnixMs == 0 {
		t.Fatalf("wait body %s (%v)", body, err)
	}
	var wg sync.WaitGroup // each of these waits runs into its 1 s timeout: do them side by side
	for name, bad := range map[string]string{
		"node": "node=nOther", "version": "node=nRaw1&version=v9.9.9", "arch": "node=nRaw1&arch=amd64",
		"platform": "node=nRaw1&platform=linux", "channel": "node=nRaw1&channel=stable", "gateway": "node=nRaw1&gateway=eu",
		"cap": "node=nRaw1&cap=dns_tcp&cap=ipv6", "upgrade_reason": "node=nRaw1&upgrade_reason=checksum",
		"buffered": "node=nRaw1&buffered=kNone",
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Get(srv.URL + "/wait?" + bad + "&timeout=1")
			if err != nil {
				t.Errorf("wait with a wrong %s: %v", name, err)
				return
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusRequestTimeout {
				t.Errorf("wait with a wrong %s: HTTP %d, want 408", name, resp.StatusCode)
			}
		}()
	}
	wg.Wait()
	code, body = do("GET", "/wait?version=v1.2.3&timeout=10", "")
	want(200, code, body, "wait without a node")

	code, body = do("GET", "/sessions", "")
	var all []SessionInfo
	if want(200, code, body, "sessions"); json.Unmarshal([]byte(body), &all) != nil || len(all) != 1 || all[0].NodeID != "nRaw1" {
		t.Fatalf("sessions: %s", body)
	}

	// /offer signs, sends and the node can verify it; the download works.
	rel := "agent/v3.0.0/cloudme-test-agent-v3.0.0-router-mipsle_softfloat"
	bin := []byte("not really a binary")
	_ = os.MkdirAll(filepath.Join(dl, filepath.Dir(rel)), 0o755)
	_ = os.WriteFile(filepath.Join(dl, rel), bin, 0o644)
	code, body = do("POST", "/offer", `{"node_id":"nRaw1","file":"`+rel+`","platform":"openwrt","arch":"mipsle_softfloat"}`)
	want(200, code, body, "offer")
	var up proto.Upgrade
	if err := json.Unmarshal([]byte(body), &up); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(bin)
	if up.Version != "v3.0.0" || up.Channel != proto.ChannelStable || up.URL != c.URL+"/dl/"+rel || up.SHA256 != hex.EncodeToString(sum[:]) ||
		up.Size != int64(len(bin)) || !proto.VerifyUpgrade(rpub, up, proto.PlatformOpenWrt, proto.ArchMIPSLE) {
		t.Fatalf("offer returned %+v", up)
	}
	if proto.VerifyUpgrade(rpub, up, proto.PlatformOpenWrt, proto.ArchMIPS) {
		t.Fatal("the signature also verifies for another arch")
	}
	f, err := node.read(ctxT(t, 10*time.Second))
	if got, _ := proto.Payload[proto.Upgrade](f); err != nil || f.Type != proto.TypeUpgrade || got != up {
		t.Fatalf("node got %+v (%v), want the offered upgrade %+v", f, err, up)
	}
	resp, err := c.Client.Get(up.URL)
	if err != nil {
		t.Fatal(err)
	}
	dlBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.Equal(dlBody, bin) {
		t.Fatalf("download of the offered file: %q", dlBody)
	}
	_ = os.WriteFile(filepath.Join(dl, "agent", "noversion"), []byte("plain"), 0o644)
	for name, in := range map[string]string{
		"unknown node":     `{"node_id":"nNobody","file":"` + rel + `","platform":"openwrt","arch":"mipsle_softfloat"}`,
		"missing file":     `{"node_id":"nRaw1","file":"agent/none","platform":"openwrt","arch":"mipsle_softfloat"}`,
		"outside dl dir":   `{"node_id":"nRaw1","file":"../../etc/hostname","platform":"openwrt","arch":"mipsle_softfloat"}`,
		"no version":       `{"node_id":"nRaw1","file":"agent/noversion","platform":"openwrt","arch":"mipsle_softfloat"}`,
		"unknown platform": `{"node_id":"nRaw1","file":"` + rel + `","platform":"plan9","arch":"mipsle_softfloat"}`,
	} {
		if code, body := do("POST", "/offer", in); code != http.StatusConflict {
			t.Fatalf("offer (%s): HTTP %d %s, want 409", name, code, body)
		}
	}
	if code, body := do("POST", "/offer", `{`); code != http.StatusBadRequest {
		t.Fatalf("offer with broken JSON: HTTP %d %s, want 400", code, body)
	}

	// /rollback and /task reach the node as the right frames.
	code, body = do("POST", "/rollback", `{"node_id":"nRaw1","version":"v1.2.3"}`)
	want(200, code, body, "rollback")
	f, err = node.read(ctxT(t, 10*time.Second))
	if got, _ := proto.Payload[proto.Upgrade](f); err != nil || f.Type != proto.TypeUpgrade || !got.Rollback || got.Version != "v1.2.3" {
		t.Fatalf("rollback frame: %+v (%v)", f, err)
	}
	// A rollback that names its build is the signed offer with the mark of a rollback.
	back, err := k.RollbackTo("nRaw1", rel, proto.PlatformOpenWrt, proto.ArchMIPSLE)
	if err != nil {
		t.Fatal(err)
	}
	f, err = node.read(ctxT(t, 10*time.Second))
	build := up
	build.Rollback = true
	if got, _ := proto.Payload[proto.Upgrade](f); err != nil || f.Type != proto.TypeUpgrade || got != back || back != build {
		t.Fatalf("rollback frame with its build: %+v (%v), returned %+v, want %+v", f, err, back, build)
	}
	code, body = do("POST", "/task", `{"node_id":"nRaw1","task_id":"kRaw1","kind":"dns","params":{"name":"example.com"}}`)
	want(200, code, body, "task")
	f, err = node.read(ctxT(t, 10*time.Second))
	tk, _ := proto.Payload[proto.Task](f)
	if err != nil || f.Type != proto.TypeTask || tk.TaskID != "kRaw1" || tk.TestID != "tPkgTest" || tk.Kind != proto.KindDNS ||
		!strings.Contains(string(tk.Params), "example.com") || time.UnixMilli(tk.DeadlineUnixMs).Sub(time.Now()) < 50*time.Second {
		t.Fatalf("task frame: %+v (%v)", f, err)
	}
	if code, _ := do("POST", "/task", `{"node_id":"nNobody","task_id":"kRaw2","kind":"dns"}`); code != http.StatusConflict {
		t.Fatalf("task to an unknown node: HTTP %d, want 409", code)
	}
	if code, _ := do("POST", "/rollback", `{"node_id":"nNobody","version":"v1.0.0"}`); code != http.StatusConflict {
		t.Fatalf("rollback of an unknown node: HTTP %d, want 409", code)
	}
	if code, body := do("GET", "/result?task=kNever&timeout=1", ""); code != http.StatusRequestTimeout || !strings.Contains(body, `"count":0`) {
		t.Fatalf("result of a task without result: HTTP %d %s, want 408", code, body)
	}

	// /reject-version makes the center drop a version's hello, until switched off.
	n2pub, n2priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nRaw2", n2pub)
	code, body = do("POST", "/reject-version", `{"version":"v9.9.9","on":true}`)
	want(200, code, body, "reject-version on")
	if n, err := dialNode(ctxT(t, 10*time.Second), c, c.Gateway("fallback").URL, helloFor("nRaw2", "v9.9.9"), n2priv); err == nil {
		n.conn.CloseNow()
		t.Fatal("a rejected version logged in")
	}
	code, body = do("POST", "/reject-version", `{"version":"v9.9.9","on":false}`)
	want(200, code, body, "reject-version off")
	n2, err := dialNode(ctxT(t, 10*time.Second), c, c.Gateway("fallback").URL, helloFor("nRaw2", "v9.9.9"), n2priv)
	if err != nil {
		t.Fatalf("login after reject-version off: %v", err)
	}
	defer n2.conn.CloseNow()

	// /violations and /ca.pem.
	if code, body := do("GET", "/violations", ""); code != 200 || strings.TrimSpace(body) != "[]" {
		t.Fatalf("violations: HTTP %d %s, want []", code, body)
	}
	if code, body := do("GET", "/ca.pem", ""); code != 200 || body != string(c.CAPEM) || !strings.HasPrefix(body, "-----BEGIN CERTIFICATE-----") {
		t.Fatalf("ca.pem: HTTP %d %.40s", code, body)
	}

	// A node that disconnected is listed as not connected, and nothing can be sent to it.
	node.conn.CloseNow()
	eventually(t, "nRaw1 shown as disconnected", func() bool {
		_, body := do("GET", "/sessions", "")
		var all []SessionInfo
		_ = json.Unmarshal([]byte(body), &all)
		for _, i := range all {
			if i.NodeID == "nRaw1" {
				return !i.Connected
			}
		}
		return false
	})
	if code, body := do("GET", "/wait?node=nRaw1&timeout=1", ""); code != http.StatusRequestTimeout {
		t.Fatalf("wait for a disconnected node: HTTP %d %s, want 408", code, body)
	}
	if code, body := do("POST", "/offer", `{"node_id":"nRaw1","file":"`+rel+`","platform":"openwrt","arch":"mipsle_softfloat"}`); code != http.StatusConflict {
		t.Fatalf("offer to a disconnected node: HTTP %d %s, want 409", code, body)
	}
}

// The newest session of a node is the one that counts: the end of an older
// session of the same node must not mark it as disconnected.
func TestReconnectKeepsTheNewestSession(t *testing.T) {
	c := fakegw.Start(t, fakegw.Options{})
	k := New(c, nil, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go k.Run(ctx)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nRe1", pub)

	old, err := dialNode(ctxT(t, 10*time.Second), c, c.Gateway("fallback").URL, helloFor("nRe1", "v1.0.0"), priv)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.Wait(ctxT(t, 10*time.Second), WaitQuery{Node: "nRe1", Version: "v1.0.0"}); err != nil {
		t.Fatal(err)
	}
	oldSession := k.sessionOf("nRe1")
	fresh, err := dialNode(ctxT(t, 10*time.Second), c, c.Gateway("fallback").URL, helloFor("nRe1", "v1.0.1"), priv)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.conn.CloseNow()
	if _, err := k.Wait(ctxT(t, 10*time.Second), WaitQuery{Node: "nRe1", Version: "v1.0.1"}); err != nil {
		t.Fatal(err)
	}
	old.conn.CloseNow()
	select {
	case <-oldSession.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the old session did not end")
	}
	time.Sleep(300 * time.Millisecond) // let Run's bookkeeping of the old session finish
	i, err := k.Wait(ctxT(t, 2*time.Second), WaitQuery{Node: "nRe1", Version: "v1.0.1"})
	if err != nil || !i.Connected {
		t.Fatalf("newest session after the old one ended: %+v %v", i, err)
	}
}

// A long session must not hit fakegw's bound on queued frames: Run drains what
// the node sends, and the frames stay available
// through Session.Frames (and the result counters) for the control API.
func TestRunDrainsSessionFrames(t *testing.T) {
	c := fakegw.Start(t, fakegw.Options{})
	k := New(c, nil, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go k.Run(ctx)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.AddNode("nDrain1", pub)
	node, err := dialNode(ctxT(t, 10*time.Second), c, c.Gateway("fallback").URL, helloFor("nDrain1", "v1.0.0"), priv)
	if err != nil {
		t.Fatal(err)
	}
	defer node.conn.CloseNow()
	if _, err := k.Wait(ctxT(t, 10*time.Second), WaitQuery{Node: "nDrain1"}); err != nil {
		t.Fatal(err)
	}
	const n = 4096 + 300 // more than the session's frame queue holds
	wctx := ctxT(t, 60*time.Second)
	for i := 0; i < n; i++ {
		if err := node.send(wctx, proto.TypeHeartbeat, proto.Heartbeat{}); err != nil {
			t.Fatalf("heartbeat %d: %v", i, err)
		}
	}
	s := k.sessionOf("nDrain1")
	eventually(t, "every heartbeat to arrive", func() bool { return len(s.Frames()) >= n })
	if v := c.Violations(); len(v) != 0 {
		t.Fatalf("violations after %d frames: %q", n, v)
	}
}

// v1.5: a server build of amd64, arm64 or armv7 is also the build of the
// android slot of its arch (a rooted phone runs the linux server build), signed
// for android: the emulator's self-upgrade test takes it from these manifests.
// Other arches have no android slot.
func TestPublishManifestsAndroidSlots(t *testing.T) {
	dl := t.TempDir()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c := fakegw.Start(t, fakegw.Options{DLDir: dl})
	k := New(c, priv, dl)
	dir := filepath.Join(dl, "agent", "v1.5.0")
	_ = os.MkdirAll(dir, 0o755)
	var sums strings.Builder
	for _, a := range []string{"arm64", "riscv64"} {
		name := "cloudme-test-agent-v1.5.0-server-" + a
		_ = os.WriteFile(filepath.Join(dir, name), []byte(a), 0o644)
		sums.WriteString(strings.Repeat("c", 64) + "  " + name + "\n")
	}
	_ = os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(sums.String()), 0o644)
	if err := k.PublishManifests(); err != nil {
		t.Fatal(err)
	}
	resp, err := c.Client.Get(c.URL + "/dl/agent/v1.5.0/manifest-stable.json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m struct {
		Version, Channel string
		Artifacts        []struct {
			Platform  proto.Platform `json:"platform"`
			Arch      proto.Arch     `json:"arch"`
			URL       string         `json:"url"`
			SHA256    string         `json:"sha256"`
			Size      int64          `json:"size"`
			Signature string         `json:"signature"`
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		t.Fatal(err)
	}
	slots := map[string]bool{}
	for _, a := range m.Artifacts {
		slots[string(a.Platform)+"/"+string(a.Arch)] = true
		if a.Platform == proto.PlatformAndroid {
			u := proto.Upgrade{Version: m.Version, Channel: m.Channel, URL: a.URL, SHA256: a.SHA256, Size: a.Size, Signature: a.Signature}
			if !proto.VerifyUpgrade(pub, u, proto.PlatformAndroid, a.Arch) || proto.VerifyUpgrade(pub, u, proto.PlatformLinux, a.Arch) {
				t.Errorf("android/%s: not signed for android alone", a.Arch)
			}
		}
	}
	for _, want := range []string{"linux/arm64", "docker/arm64", "android/arm64", "linux/riscv64"} {
		if !slots[want] {
			t.Errorf("no %s slot: %v", want, slots)
		}
	}
	if slots["android/riscv64"] {
		t.Error("an android slot for riscv64")
	}
}
