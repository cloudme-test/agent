package fakegw

import (
	"context"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"go.cloud.me/test-agent/proto"
)

// probeTimeout bounds one probe on the gateway side.
const probeTimeout = 10 * time.Second

// probeReason is the close reason (with 1000) of an accepted probe, as the real
// gateway sends it.
const probeReason = "probe"

// ProbeRecord is one probe a regional gateway accepted: the hello and the auth
// signature (over proto.ProbeAuthMessage) were valid, so the gateway would have
// recorded the round-trip time of the connection.
type ProbeRecord struct {
	NodeID string
	Direct bool      // it came in over the IP-direct listener
	At     time.Time // local clock when the signature was verified
}

// Probes returns every probe the gateway accepted, oldest first. A probe with
// a signature that does not verify as a probe signature (a session signature,
// proto.SignAuth, does not), or for a node that is not registered, is refused
// with auth_failed and not recorded. A probe is not a session: it is not
// counted by Handshakes, it never reaches NextSession and it never replaces or
// disturbs the live session of the same node.
func (g *Gateway) Probes() []ProbeRecord {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]ProbeRecord(nil), g.probes...)
}

// SetProbeDown makes the gateway's probe endpoint answer HTTP 503 on both
// paths (true) or work again (false). Sessions are not affected.
func (g *Gateway) SetProbeDown(down bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.probeDown = down
}

// DelayNextProbe makes the gateway verify and record its next probe d late,
// as a gateway (or a node) under load would: the probe's auth is held d before
// the gateway records the probe and closes.
func (g *Gateway) DelayNextProbe(d time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.probeDelay = d
}

// serveProbe accepts one probe WebSocket (GET proto.RTTProbePath, domain or
// IP-direct path). Draining does not matter for a probe: a draining gateway
// still takes probes, as the real one does.
func (g *Gateway) serveProbe(w http.ResponseWriter, r *http.Request, direct bool) {
	g.mu.Lock()
	down := g.probeDown || g.pathDownLocked(direct)
	g.mu.Unlock()
	if down {
		http.Error(w, "probe endpoint down", http.StatusServiceUnavailable)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	g.c.handleProbe(g, conn, direct)
}

// fallbackProbe answers a probe sent to the center's own endpoint: the fallback
// has no probe endpoint, and an agent must never probe it.
func (c *Center) fallbackProbe(w http.ResponseWriter, r *http.Request) {
	c.violate("fallback: probe request on %s (an agent must never probe the fallback)", proto.RTTProbePath)
	http.NotFound(w, r)
}

// handleProbe runs the gateway side of a probe as package gwprobe documents it:
// hello (Seq 1, without buffered_tasks and last_upgrade), challenge, auth
// (Seq 2, signed over proto.ProbeAuthMessage), then the gateway records the probe
// and closes with 1000 and the reason "probe". A bad signature gets error
// auth_failed and 1008. Anything the agent sends after the auth is a violation.
func (c *Center) handleProbe(g *Gateway, conn *websocket.Conn, direct bool) {
	defer conn.CloseNow()
	conn.SetReadLimit(proto.MaxFrameBytes)
	ctx, cancel := context.WithTimeout(c.ctx, probeTimeout)
	defer cancel()
	label := g.ID + " probe"
	read, write := c.frameIO(ctx, conn, label)

	f, raw, err := read() // read records a Seq other than 1 and a hello that breaks the schema
	if err != nil {
		return
	}
	if f.Type != proto.TypeHello {
		c.violate("%s: first frame %q, want hello", label, f.Type)
		return
	}
	hello, err := proto.Payload[proto.Hello](f)
	if err != nil {
		return
	}
	c.checkHello(g, hello, len(raw))
	if len(hello.BufferedTasks) > 0 {
		c.violate("%s: hello lists %d buffered_tasks, a probe omits them", label, len(hello.BufferedTasks))
	}
	if hello.LastUpgrade != nil {
		c.violate("%s: hello carries last_upgrade, a probe omits it", label)
	}
	c.mu.Lock()
	pub := c.nodes[hello.NodeID]
	c.mu.Unlock()
	if hello.ProtocolVersion != proto.Version {
		_ = write(proto.TypeError, proto.ErrorFrame{Code: proto.CodeProtocolVersion, Message: "unsupported protocol"})
		_ = conn.Close(websocket.StatusPolicyViolation, string(proto.CodeProtocolVersion))
		return
	}
	nonce := c.nonce(g)
	if write(proto.TypeChallenge, proto.Challenge{Nonce: nonce, ServerTimeMs: c.now().UnixMilli()}) != nil {
		return
	}
	if f, _, err = read(); err != nil {
		return
	}
	if f.Type != proto.TypeAuth {
		c.violate("%s: second frame %q, want auth", label, f.Type)
		return
	}
	auth, err := proto.Payload[proto.Auth](f)
	if err != nil || pub == nil || auth.NodeID != hello.NodeID || auth.Nonce != nonce ||
		!proto.VerifyProbeAuth(pub, auth.NodeID, auth.Nonce, auth.Signature) {
		_ = write(proto.TypeError, proto.ErrorFrame{Code: proto.CodeAuthFailed})
		_ = conn.Close(websocket.StatusPolicyViolation, string(proto.CodeAuthFailed))
		return
	}

	g.mu.Lock()
	delay := g.probeDelay
	g.probeDelay = 0
	g.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return
		}
	}
	// Recorded before the close: the agent sees the close only after the probe
	// can be seen in Probes.
	g.mu.Lock()
	g.probes = append(g.probes, ProbeRecord{NodeID: hello.NodeID, Direct: direct, At: time.Now()})
	g.mu.Unlock()

	// Watch for a frame after the auth while the close handshake runs: the close
	// handshake discards every data frame silently, so the read has to be under
	// way (holding the connection's read lock) before the close starts.
	// close(started) can run before conn.Read holds the read lock, and a close
	// that starts first drops a frame silently: Options.ProbeFrameWait gives the
	// read that long to take a frame the agent sent right after its auth. It is 0
	// unless a test of that violation sets it: every probe would otherwise end
	// that much later, which hides how the agent spaces them.
	started, watched := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(watched)
		close(started)
		if _, b, err := conn.Read(ctx); err == nil {
			c.violate("%s: frame after auth: %s", label, clip(b))
		}
	}()
	<-started
	if wait := c.opts.ProbeFrameWait; wait > 0 {
		select {
		case <-watched:
		case <-time.After(wait):
		}
	}
	_ = conn.Close(websocket.StatusNormalClosure, probeReason)
	<-watched
}
