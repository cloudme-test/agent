// Package proto defines the wire protocol between a Cloud.me Test agent and a gateway.
//
// Each WebSocket text message carries one JSON-encoded Frame. Session flow:
//
//  1. agent → hello; gateway → challenge; agent → auth (Ed25519 signature).
//  2. gateway → welcome (with NodeConfig) on success, or error then close.
//     Since v1.5, only for an agent whose hello declared FeatureHandshakePark:
//     while the center cannot be reached the gateway may hold the handshake
//     with park frames, either after the hello (then a challenge follows as in
//     step 1) or after the auth (then a second challenge with a new nonce
//     follows, the agent answers with a second auth of seq 3, and step 2
//     follows). At most one second challenge per connection, and no park after
//     it. See Park for the budget and the rules.
//  3. agent → hb every NodeConfig.HeartbeatSec seconds.
//  4. gateway → task; agent → ack, zero or more progress, then exactly one result;
//     gateway → result_ack once the result is processed: stored durably (a
//     duplicate counts) or refused permanently.
//  5. gateway may send cancel, config or upgrade at any time.
//
// Frames sent by the agent carry Seq starting at 1 and increasing by one per frame
// within a session. Frames sent by the gateway carry Seq 0.
//
// # Task rules
//
// Every task the agent receives ends with exactly one result frame, even when
// the agent refuses it. A refusal is ack{accepted:false, code} immediately
// followed by result{status:"rejected", code} with the same code: "immediately"
// means the agent sends no other frame for that task in between, while frames
// of other tasks and heartbeats may be interleaved on the wire. An accepted
// task is ack{accepted:true}, zero or more progress, then one result.
//
// A cancel for an unknown or already finished task is ignored silently. A
// cancelled running task still ends with one result{status:"cancelled"}.
//
// The agent echoes the task's test_id, kind and ref verbatim on every ack,
// progress and result frame (ref is opaque to the agent). The gateway therefore
// never needs per-task state to attribute a frame to a test, which keeps results
// attributable after a reconnect or a gateway restart. Because the agent is not
// trusted, the gateway and the writer must verify that the sending node is a
// member of the test named in the frame (tests.node_ids) and drop the frame
// otherwise.
//
// A task with params.once (KindAPI, agents 2.1.0 and later) runs at most once
// even when copies of it arrive. Any task_id the agent has seen is ignored, but
// a restart makes it forget them; so the agent also refuses, with status
// rejected and CodeStaleTask, a copy that params.issued_at_ms shows to be older
// than its own first session or than MaxOnceAgeMs, and every such task while it
// has no center time. This refusal comes before any other, node_busy above all:
// the center may give a task refused as busy to another node.
//
// Progress frames are live-only: they are forwarded on a best effort basis and
// never persisted. The final result carries everything that must be kept; for
// stream kinds it holds every per-second sample (StreamResult.Samples).
//
// The agent keeps every result until the gateway confirms it with
// result_ack{task_id}, within its bounded result buffer (sized per platform).
// The gateway sends result_ack when JetStream stored the result (also when
// JetStream reports it as a duplicate) or when it refuses the result
// permanently: an invalid payload, a node that is not a member of the test, a
// result later than the task deadline plus a grace period. It sends none on a
// temporary failure (JetStream or the directory is unavailable), and the agent
// keeps the result and resends it. The agent drops an unconfirmed result when
// its bounded buffer is full (the oldest first) or once the task deadline plus
// 10 minutes has passed, because the center no longer accepts it then. A
// result larger than the whole buffer is never buffered; it is sent once, best
// effort. Unconfirmed results — produced while disconnected, or sent but not
// confirmed before the session ended — are listed in hello.buffered_tasks (at
// most MaxBufferedTaskIDs, oldest first, only results the agent still holds)
// and, after welcome, the agent resends every unconfirmed result once. Within
// one session the agent sends at most one result frame per task. Delivery is
// at-least-once: gateways and consumers must de-duplicate by task_id.
//
// Only a refusal (before the ack) produces status rejected. An accepted task
// ends with ok, failed, timeout or cancelled; a target refused by policy while
// the task runs (for example a name resolving to a private address) is
// failed/blocked_by_policy. An executor that ends an accepted task with
// rejected violates the protocol: the agent forwards that result unchanged and
// logs an error, and gateways and writers handle it like any other result.
//
// # Session rules
//
// On a protocol version mismatch the gateway sends error{code:"protocol_version"}
// and closes. The agent must not reconnect in a tight loop. It backs off and
// re-fetches the bootstrap endpoint (GET /api/agent/bootstrap?platform=&arch=&version=&channel=),
// whose response carries min_agent_version and, when the agent is too old, a
// signed upgrade for its platform, arch and channel. The agent verifies the
// signature with VerifyUpgrade against the release keys it accepts (see
// Upgrade; VerifyUpgrade does not compare versions), checks with
// version.Compare that Version is strictly greater than its own, and only then
// applies it before connecting again. An upgrade frame cannot do this job: an
// agent that fails the protocol check never reaches the point where it would
// receive one.
//
// When a node opens a second session, the gateway closes the older one with
// error{code:"duplicate_session"}. An agent that receives it waits at least ten
// minutes before reconnecting: another process is using its identity.
//
// A gateway that is draining refuses new sessions before welcome; the agent then
// tries the next gateway at once, without backing off. While connected, the
// agent follows NodeConfig.GatewaysRev: when it changes, or every six hours with
// jitter, the agent re-fetches bootstrap and moves to another gateway when its
// own left the list or a much faster one appeared, after draining its in-flight
// tasks.
//
// The agent tries every gateway's domain URL (fastest first), then every
// gateway's IP-direct address (GatewayInfo.Addrs, fastest first: self-signed
// certificate checked against GatewayInfo.CertPin, no SNI), then the fallback
// URL. Without a fresh bootstrap it uses its cached copy, addresses and pins
// included.
//
// After welcome, frames with an unknown type are ignored (forward
// compatibility). Before welcome, the gateway closes the session on any frame
// other than hello or auth, and the agent expects only challenge, error and,
// when it declared FeatureHandshakePark, park.
package proto

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Version is the protocol version spoken by this package.
const Version = 1

// MaxFrameBytes bounds one encoded frame.
const MaxFrameBytes = 1 << 20

// ErrFrameTooLarge is returned when a frame exceeds MaxFrameBytes.
var ErrFrameTooLarge = errors.New("proto: frame exceeds MaxFrameBytes")

// FrameType names the payload carried by a Frame.
type FrameType string

const (
	TypeHello     FrameType = "hello"      // agent → gateway, first frame
	TypeChallenge FrameType = "challenge"  // gateway → agent
	TypeAuth      FrameType = "auth"       // agent → gateway
	TypeWelcome   FrameType = "welcome"    // gateway → agent, auth succeeded
	TypeHeartbeat FrameType = "hb"         // agent → gateway
	TypeTask      FrameType = "task"       // gateway → agent
	TypeAck       FrameType = "ack"        // agent → gateway
	TypeProgress  FrameType = "progress"   // agent → gateway
	TypeResult    FrameType = "result"     // agent → gateway, final for a task
	TypeCancel    FrameType = "cancel"     // gateway → agent
	TypeResultAck FrameType = "result_ack" // gateway → agent, after the result is stored or permanently refused
	TypeConfig    FrameType = "config"     // gateway → agent, replaces the config
	TypeUpgrade   FrameType = "upgrade"    // gateway → agent
	TypeError     FrameType = "error"      // either direction; sender closes afterwards
	TypePark      FrameType = "park"       // gateway → agent, holds the handshake (v1.5, FeatureHandshakePark; see Park)
)

// Frame is the envelope of every message.
type Frame struct {
	Type FrameType       `json:"t"`
	Seq  uint64          `json:"seq,omitempty"`
	Data json.RawMessage `json:"d,omitempty"`
}

// Encode returns the wire bytes of a frame carrying payload (payload may be nil).
func Encode(t FrameType, seq uint64, payload any) ([]byte, error) {
	f := Frame{Type: t, Seq: seq}
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("proto: encode %s payload: %w", t, err)
		}
		f.Data = b
	}
	out, err := json.Marshal(f)
	if err != nil {
		return nil, fmt.Errorf("proto: encode %s frame: %w", t, err)
	}
	if len(out) > MaxFrameBytes {
		return nil, ErrFrameTooLarge
	}
	return out, nil
}

// Decode parses wire bytes into a Frame. The payload stays undecoded.
func Decode(b []byte) (Frame, error) {
	if len(b) > MaxFrameBytes {
		return Frame{}, ErrFrameTooLarge
	}
	var f Frame
	if err := json.Unmarshal(b, &f); err != nil {
		return Frame{}, fmt.Errorf("proto: decode frame: %w", err)
	}
	if f.Type == "" {
		return Frame{}, errors.New("proto: frame without type")
	}
	return f, nil
}

// Payload decodes the payload of f into T.
func Payload[T any](f Frame) (T, error) {
	var v T
	if len(f.Data) == 0 {
		return v, fmt.Errorf("proto: %s frame has no payload", f.Type)
	}
	if err := json.Unmarshal(f.Data, &v); err != nil {
		return v, fmt.Errorf("proto: decode %s payload: %w", f.Type, err)
	}
	return v, nil
}
