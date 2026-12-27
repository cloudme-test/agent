// Package fakectl tracks the sessions of a fakegw center and exposes a small
// control API for packaging tests (shell scripts, the QEMU OpenWrt harness).
package fakectl

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/proto"
)

// SessionInfo describes the latest session of one node.
type SessionInfo struct {
	NodeID        string               `json:"node_id"`
	AgentVersion  string               `json:"agent_version"`
	Platform      proto.Platform       `json:"platform"`
	Arch          proto.Arch           `json:"arch"`
	Channel       string               `json:"channel"`
	Gateway       string               `json:"gateway"`
	Capabilities  []proto.Capability   `json:"capabilities"`
	BufferedTasks []string             `json:"buffered_tasks,omitempty"`
	LastUpgrade   *proto.UpgradeReport `json:"last_upgrade,omitempty"`
	Connected     bool                 `json:"connected"`
	SeenUnixMs    int64                `json:"seen_unix_ms"`
	// The hello's v1.5 facts, so that a packaging or emulator test can check
	// what the node sent: net_type and emulator (android), package_version
	// (openwrt).
	NetType        string `json:"net_type,omitempty"`
	Emulator       *bool  `json:"emulator,omitempty"`
	PackageVersion string `json:"package_version,omitempty"`
	// The hello's container facts (container_engine and container_rootless),
	// for the Docker and Podman host tests.
	ContainerEngine   string `json:"container_engine,omitempty"`
	ContainerRootless *bool  `json:"container_rootless,omitempty"`
	// Why the node was offline before, with the option to use a Mac's own line.
	RealLineOut string `json:"real_line_out,omitempty"`
}

// WaitQuery selects a session; empty fields match anything.
type WaitQuery struct {
	Node, Version, Arch, Platform, Channel, Gateway, UpgradeReason string
	Caps                                                           []string
	Buffered                                                       string // a task ID that must be in hello.buffered_tasks
}

type tracked struct {
	s    *fakegw.Session
	seen int64
	live bool
}

// Controller drives a fake center.
type Controller struct {
	C     *fakegw.Center
	key   ed25519.PrivateKey
	dlDir string
	mu    sync.Mutex
	nodes map[string]*tracked
}

// New returns a controller; call Run before using it.
func New(c *fakegw.Center, releaseKey ed25519.PrivateKey, dlDir string) *Controller {
	return &Controller{C: c, key: releaseKey, dlDir: dlDir, nodes: map[string]*tracked{}}
}

// Run records every new session until ctx is done. It also consumes the frames
// every session receives: fakegw queues at most 4096 of them per session and
// records a violation when nobody takes them (a long session sends a heartbeat
// every few seconds, results and progress on top). Nothing the controller
// reports needs those queued copies: results, acks and their counters live in
// the center (ResultCount, LastResult, ResultAcks), and Session.Frames keeps
// every frame whether or not it was taken from the queue.
func (k *Controller) Run(ctx context.Context) {
	for {
		s, err := k.C.NextSession(ctx)
		if err != nil {
			return
		}
		t := &tracked{s: s, seen: time.Now().UnixMilli(), live: true}
		k.mu.Lock()
		k.nodes[s.Hello.NodeID] = t
		k.mu.Unlock()
		go k.drain(ctx, t)
	}
}

// drain takes frames off t's queue until the session ends, then marks t as no
// longer live. A node that reconnected has a new tracked entry; the end of the
// older session does not touch it.
func (k *Controller) drain(ctx context.Context, t *tracked) {
	for {
		if _, err := t.s.Next(ctx); err != nil {
			if errors.Is(err, fakegw.ErrClosed) {
				k.mu.Lock()
				t.live = false
				k.mu.Unlock()
			}
			return // ErrClosed comes only after the queue is empty; otherwise ctx ended
		}
	}
}

func info(t *tracked) SessionInfo {
	h := t.s.Hello
	return SessionInfo{NodeID: h.NodeID, AgentVersion: h.AgentVersion, Platform: h.Platform, Arch: h.Arch,
		Channel: h.Channel, Gateway: t.s.Gateway, Capabilities: h.Capabilities, BufferedTasks: h.BufferedTasks,
		LastUpgrade: h.LastUpgrade, Connected: t.live, SeenUnixMs: t.seen,
		NetType: h.NetType, Emulator: h.Emulator, PackageVersion: h.PackageVersion,
		ContainerEngine: h.ContainerEngine, ContainerRootless: h.ContainerRootless, RealLineOut: h.RealLineOut}
}

// Sessions lists the latest session of every node, ordered by node ID.
func (k *Controller) Sessions() []SessionInfo {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := []SessionInfo{}
	for _, t := range k.nodes {
		out = append(out, info(t))
	}
	slices.SortFunc(out, func(a, b SessionInfo) int { return strings.Compare(a.NodeID, b.NodeID) })
	return out
}

func (q WaitQuery) match(i SessionInfo) bool {
	if !i.Connected || q.Node != "" && i.NodeID != q.Node || q.Version != "" && i.AgentVersion != q.Version ||
		q.Arch != "" && string(i.Arch) != q.Arch || q.Platform != "" && string(i.Platform) != q.Platform ||
		q.Channel != "" && i.Channel != q.Channel || q.Gateway != "" && i.Gateway != q.Gateway {
		return false
	}
	if q.UpgradeReason != "" && (i.LastUpgrade == nil || i.LastUpgrade.Reason != q.UpgradeReason) {
		return false
	}
	for _, c := range q.Caps {
		if !slices.Contains(i.Capabilities, proto.Capability(c)) {
			return false
		}
	}
	return q.Buffered == "" || slices.Contains(i.BufferedTasks, q.Buffered)
}

// lookup returns the newest live session that matches q (a q without a node
// looks at every node) and, when there is none, the last session of q.Node (or
// the zero value) for the error message.
func (k *Controller) lookup(q WaitQuery) (found, last SessionInfo, ok bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if q.Node != "" {
		if t := k.nodes[q.Node]; t != nil {
			last = info(t)
			return last, last, q.match(last)
		}
		return SessionInfo{}, SessionInfo{}, false
	}
	for _, t := range k.nodes {
		if i := info(t); q.match(i) && (!ok || i.SeenUnixMs > found.SeenUnixMs) {
			found, ok = i, true
		}
	}
	return found, SessionInfo{}, ok
}

// Wait blocks until a live session matches q.
func (k *Controller) Wait(ctx context.Context, q WaitQuery) (SessionInfo, error) {
	for {
		if found, last, ok := k.lookup(q); ok {
			return found, nil
		} else if ctx.Err() != nil {
			return last, fmt.Errorf("fakectl: no matching session for %+v (last: %+v): %w", q, last, ctx.Err())
		}
		select {
		case <-ctx.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (k *Controller) live(nodeID string) (*fakegw.Session, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	t := k.nodes[nodeID]
	if t == nil || !t.live {
		return nil, fmt.Errorf("fakectl: node %s is not connected", nodeID)
	}
	return t.s, nil
}

// Offer signs file (relative to the dl directory) as an upgrade and sends it.
// The version is taken from the path (agent/<version>/cloudme-test-agent-...,
// the layout of the download directory) or, for test scripts, from a line "echo vX.Y.Z".
func (k *Controller) Offer(nodeID, file string, platform proto.Platform, arch proto.Arch) (proto.Upgrade, error) {
	return k.sendBuild(nodeID, file, platform, arch, false)
}

// RollbackTo sends a rollback frame that names the signed build it goes back to, as the
// centers do from 2.2.0 on.
func (k *Controller) RollbackTo(nodeID, file string, platform proto.Platform, arch proto.Arch) (proto.Upgrade, error) {
	return k.sendBuild(nodeID, file, platform, arch, true)
}

func (k *Controller) sendBuild(nodeID, file string, platform proto.Platform, arch proto.Arch, rollback bool) (proto.Upgrade, error) {
	s, err := k.live(nodeID)
	if err != nil {
		return proto.Upgrade{}, err
	}
	if len(k.key) != ed25519.PrivateKeySize {
		return proto.Upgrade{}, errors.New("fakectl: no release key")
	}
	clean := filepath.Clean("/" + file)[1:] // cannot leave the dl directory
	data, err := os.ReadFile(filepath.Join(k.dlDir, clean))
	if err != nil {
		return proto.Upgrade{}, err
	}
	ver := versionOf(clean, data)
	if ver == "" {
		return proto.Upgrade{}, fmt.Errorf("fakectl: cannot tell the version of %s", file)
	}
	sum := sha256.Sum256(data)
	up := proto.Upgrade{Version: ver, Channel: proto.ChannelStable,
		URL:    k.C.URL + (&url.URL{Path: "/dl/" + filepath.ToSlash(clean)}).EscapedPath(),
		SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data))}
	if up.Signature, err = proto.SignUpgrade(k.key, up, platform, arch); err != nil {
		return proto.Upgrade{}, err
	}
	up.Rollback = rollback // the signature is the build's
	return up, s.Send(proto.TypeUpgrade, up)
}

func versionOf(path string, data []byte) string {
	parts := strings.Split(filepath.ToSlash(path), "/")
	for _, p := range parts {
		if strings.HasPrefix(p, "v") && strings.Count(p, ".") >= 2 {
			return p
		}
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "echo v"); ok {
			return "v" + strings.TrimSpace(v)
		}
	}
	return ""
}

// DefaultDLPrefix is the download prefix written into the test manifests
// (packaging/test/write-manifest.sh), as in production.
const DefaultDLPrefix = "https://www.cloud.me/dl/"

// PublishManifests serves dl/agent/stable.txt, beta.txt and stable-macos.txt, when they exist in
// the dl directory, with DefaultDLPrefix replaced by this center's own /dl/, so
// install scripts and fetch.sh download from the fake center through the same
// code path as in production. Missing files are skipped. With a release key it
// also serves the signed JSON manifests the RAM variant's fetch.sh reads, as the
// release tree has them: agent/<channel>.json for each of those files, and
// agent/<version>/manifest-stable.json for each version directory with a
// SHA256SUMS (router builds as openwrt and merlin, server builds as linux and
// docker, and those of amd64, arm64 and armv7 as android too, v1.5). It reads
// the files once: call it again after a manifest changed.
func (k *Controller) PublishManifests() error {
	for _, ch := range []string{"stable", "beta"} {
		name := "agent/" + ch + ".txt"
		b, err := os.ReadFile(filepath.Join(k.dlDir, filepath.FromSlash(name)))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		txt := strings.ReplaceAll(string(b), DefaultDLPrefix, k.C.URL+"/dl/")
		k.C.PutFile(name, []byte(txt))
		if len(k.key) == ed25519.PrivateKeySize {
			m, err := k.manifestFromText(txt, ch)
			if err != nil {
				return fmt.Errorf("fakectl: %s: %w", name, err)
			}
			k.C.PutFile("agent/"+ch+".json", m)
		}
	}
	// Macs have a pointer of their own, plain text only: macos/install.sh reads it.
	if b, err := os.ReadFile(filepath.Join(k.dlDir, "agent", "stable-macos.txt")); err == nil {
		k.C.PutFile("agent/stable-macos.txt", []byte(strings.ReplaceAll(string(b), DefaultDLPrefix, k.C.URL+"/dl/")))
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(k.key) != ed25519.PrivateKeySize {
		return nil
	}
	sums, _ := filepath.Glob(filepath.Join(k.dlDir, "agent", "*", "SHA256SUMS"))
	for _, f := range sums {
		ver := filepath.Base(filepath.Dir(f))
		m, err := k.manifestFromSums(f, ver)
		if err != nil {
			return fmt.Errorf("fakectl: %s: %w", f, err)
		}
		k.C.PutFile("agent/"+ver+"/manifest-stable.json", m)
	}
	return nil
}

// PublishStable makes version the stable one: the signed manifest the routers read at a
// start (agent/stable.json) names it from now on.
func (k *Controller) PublishStable(version string) error {
	if len(k.key) != ed25519.PrivateKeySize {
		return errors.New("fakectl: no release key")
	}
	m, err := k.manifestFromSums(filepath.Join(k.dlDir, "agent", version, "SHA256SUMS"), version)
	if err != nil {
		return err
	}
	k.C.PutFile("agent/stable.json", m)
	return nil
}

// manifestArtifact and signedManifest have the JSON form of the release manifest
// (/dl/agent/<channel>.json in production).
type manifestArtifact struct {
	Platform  proto.Platform `json:"platform"`
	Arch      proto.Arch     `json:"arch"`
	URL       string         `json:"url"`
	SHA256    string         `json:"sha256"`
	Size      int64          `json:"size"`
	Signature string         `json:"signature"`
}

type signedManifest struct {
	Schema    int                `json:"schema"`
	Version   string             `json:"version"`
	Channel   string             `json:"channel"`
	Commit    string             `json:"commit"`
	Artifacts []manifestArtifact `json:"artifacts"`
}

func (k *Controller) signedJSON(version, channel string, arts []manifestArtifact) ([]byte, error) {
	m := signedManifest{Schema: 1, Version: version, Channel: channel, Commit: strings.Repeat("0", 40), Artifacts: arts}
	for i, a := range m.Artifacts {
		sig, err := proto.SignUpgrade(k.key, proto.Upgrade{Version: version, Channel: channel, URL: a.URL,
			SHA256: a.SHA256, Size: a.Size}, a.Platform, a.Arch)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", a.Platform, a.Arch, err)
		}
		m.Artifacts[i].Signature = sig
	}
	return json.MarshalIndent(m, "", "  ")
}

// manifestFromText signs the lines of a plain-text manifest (write-manifest.sh).
func (k *Controller) manifestFromText(txt, channel string) ([]byte, error) {
	var version string
	var arts []manifestArtifact
	for _, line := range strings.Split(txt, "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) == 2 && f[0] == "version":
			version = f[1]
		case len(f) == 5:
			size, err := strconv.ParseInt(f[3], 10, 64)
			if err != nil {
				return nil, err
			}
			arts = append(arts, manifestArtifact{Platform: proto.Platform(f[0]), Arch: proto.Arch(f[1]), URL: f[4], SHA256: f[2], Size: size})
		}
	}
	return k.signedJSON(version, channel, arts)
}

// manifestFromSums signs every build a version directory's SHA256SUMS lists, as the
// stable channel's manifest of that version.
func (k *Controller) manifestFromSums(file, version string) ([]byte, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var arts []manifestArtifact
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		rest, ok := strings.CutPrefix(f[1], "cloudme-test-agent-"+version+"-")
		flavor, arch, ok2 := strings.Cut(rest, "-")
		if !ok || !ok2 {
			continue
		}
		fi, err := os.Stat(filepath.Join(filepath.Dir(file), f[1]))
		if err != nil {
			return nil, err
		}
		platforms := map[string][]proto.Platform{"router": {proto.PlatformOpenWrt, proto.PlatformMerlin},
			"server": {proto.PlatformLinux, proto.PlatformDocker}}[flavor]
		if flavor == "server" && androidArches[proto.Arch(arch)] {
			platforms = append(platforms, proto.PlatformAndroid) // v1.5: a rooted phone runs the server build
		}
		for _, p := range platforms {
			arts = append(arts, manifestArtifact{Platform: p, Arch: proto.Arch(arch), SHA256: f[0], Size: fi.Size(),
				URL: k.C.URL + "/dl/agent/" + version + "/" + f[1]})
		}
	}
	return k.signedJSON(version, proto.ChannelStable, arts)
}

// Rollback sends a rollback frame that names the version alone, as the centers before 2.2.0 do.
func (k *Controller) Rollback(nodeID, version string) error {
	s, err := k.live(nodeID)
	if err != nil {
		return err
	}
	return s.Send(proto.TypeUpgrade, proto.Upgrade{Version: version, Rollback: true})
}

// Task sends a task with test ID tPkgTest and a 60 s deadline.
func (k *Controller) Task(nodeID, taskID string, kind proto.Kind, params json.RawMessage) error {
	s, err := k.live(nodeID)
	if err != nil {
		return err
	}
	if len(params) == 0 {
		params = json.RawMessage(`{}`)
	}
	return s.SendTask(proto.Task{TaskID: taskID, TestID: "tPkgTest", Kind: kind, Params: params,
		DeadlineUnixMs: time.Now().Add(60 * time.Second).UnixMilli()})
}

func timeoutOf(r *http.Request, def time.Duration) time.Duration {
	if n, err := strconv.Atoi(r.URL.Query().Get("timeout")); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	return def
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v)
}

// Handler serves the control API.
func (k *Controller) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /sessions", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, k.Sessions()) })
	mux.HandleFunc("GET /wait", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		ctx, cancel := context.WithTimeout(r.Context(), timeoutOf(r, 60*time.Second))
		defer cancel()
		i, err := k.Wait(ctx, WaitQuery{Node: q.Get("node"), Version: q.Get("version"), Arch: q.Get("arch"),
			Platform: q.Get("platform"), Channel: q.Get("channel"), Gateway: q.Get("gateway"), UpgradeReason: q.Get("upgrade_reason"),
			Caps: q["cap"], Buffered: q.Get("buffered")})
		if err != nil {
			writeJSON(w, http.StatusRequestTimeout, map[string]any{"error": err.Error(), "last": i})
			return
		}
		writeJSON(w, 200, i)
	})
	mux.HandleFunc("POST /offer", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			NodeID   string         `json:"node_id"`
			File     string         `json:"file"`
			Platform proto.Platform `json:"platform"`
			Arch     proto.Arch     `json:"arch"`
		}
		if err := decode(w, r, &in); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		up, err := k.Offer(in.NodeID, in.File, in.Platform, in.Arch)
		if err != nil {
			writeJSON(w, 409, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, up)
	})
	mux.HandleFunc("POST /rollback", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			NodeID  string `json:"node_id"`
			Version string `json:"version"`
		}
		if err := decode(w, r, &in); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if err := k.Rollback(in.NodeID, in.Version); err != nil {
			writeJSON(w, 409, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]bool{"sent": true})
	})
	mux.HandleFunc("POST /task", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			NodeID string          `json:"node_id"`
			TaskID string          `json:"task_id"`
			Kind   proto.Kind      `json:"kind"`
			Params json.RawMessage `json:"params"`
		}
		if err := decode(w, r, &in); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if err := k.Task(in.NodeID, in.TaskID, in.Kind, in.Params); err != nil {
			writeJSON(w, 409, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]bool{"sent": true})
	})
	mux.HandleFunc("GET /result", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("task")
		deadline := time.Now().Add(timeoutOf(r, 60*time.Second))
		for {
			if n := k.C.ResultCount(id); n > 0 {
				// The gateway acknowledges after the result; give the ack a moment.
				for end := time.Now().Add(2 * time.Second); k.C.ResultAcks(id) < n && time.Now().Before(end); {
					time.Sleep(50 * time.Millisecond)
				}
				res, _ := k.C.LastResult(id)
				writeJSON(w, 200, map[string]any{"acks": k.C.ResultAcks(id), "count": n, "result": res})
				return
			}
			if time.Now().After(deadline) {
				writeJSON(w, http.StatusRequestTimeout, map[string]any{"count": 0})
				return
			}
			select {
			case <-r.Context().Done(): // the client gave up
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	})
	mux.HandleFunc("POST /reject-version", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Version string `json:"version"`
			On      bool   `json:"on"`
		}
		if err := decode(w, r, &in); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		k.C.RejectVersion(in.Version, in.On)
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /violations", func(w http.ResponseWriter, r *http.Request) {
		v := k.C.Violations()
		if v == nil {
			v = []string{}
		}
		writeJSON(w, 200, v)
	})
	mux.HandleFunc("GET /ca.pem", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(k.C.CAPEM) })
	return mux
}

// androidArches are the arches of the release's android slots (v1.5): a phone
// runs the linux server build of its arch.
var androidArches = map[proto.Arch]bool{proto.ArchAMD64: true, proto.ArchARM64: true, proto.ArchARMv7: true}
