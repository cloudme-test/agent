package proto

import (
	"strings"
	"testing"
)

func TestResultAckWire(t *testing.T) {
	b, err := Encode(TypeResultAck, 0, ResultAck{TaskID: "k1"})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"t":"result_ack","d":{"task_id":"k1"}}` {
		t.Fatalf("wire = %s", b)
	}
	f, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	a, err := Payload[ResultAck](f)
	if err != nil || a.TaskID != "k1" || f.Seq != 0 {
		t.Fatalf("ack = %+v seq %d err %v", a, f.Seq, err)
	}
}

// Gateways read the hello with a 16 KiB limit before the handshake, so even
// the largest hello must fit: IDs are at most 40 characters
// (server/internal/ids.Valid) and buffered_tasks lists at most
// MaxBufferedTaskIDs of them. v1.5 adds net_type, emulator and at most
// MaxReleaseKeys release key fingerprints; its longest report is failed with
// release_key_conflict (26 characters for outcome and reason, rolled_back with
// health_timeout 25). Every capability is listed, and MaxFeatures features of
// MaxFeatureBytes each, and a package_version of MaxPackageVersionBytes.
func TestLargestHelloFitsPreHandshakeLimit(t *testing.T) {
	ids := make([]string, MaxBufferedTaskIDs)
	for i := range ids {
		ids[i] = strings.Repeat("k", 40)
	}
	keys := make([]string, MaxReleaseKeys)
	for i := range keys {
		keys[i] = strings.Repeat("f", 64)
	}
	features := make([]string, MaxFeatures)
	for i := range features {
		features[i] = strings.Repeat("x", MaxFeatureBytes)
	}
	emulator := false
	v64 := "v1.0.0-" + strings.Repeat("a", 57)
	h := Hello{ProtocolVersion: Version, NodeID: strings.Repeat("n", 40), AgentVersion: v64,
		Platform: PlatformOpenWrt, OS: "linux", Arch: ArchMIPSLE, Channel: ChannelStable, CPUModel: strings.Repeat("c", 128),
		MemTotalMB: 1 << 20, Capabilities: []Capability{CapICMP4, CapICMP6, CapIPv4, CapIPv6, CapRawSocket, CapHTTP3, CapDNSTCP,
			CapDoH, CapDoT, CapDoQ, CapDNSSynthetic, CapTLS, CapAPI},
		BufferedTasks: ids,
		LastUpgrade:   &UpgradeReport{FromVersion: v64, ToVersion: v64, Outcome: UpgradeFailed, Reason: UpgradeReasonReleaseKeyConflict, AtUnixMs: 1 << 50},
		NetType:       NetEthernet, Emulator: &emulator, ReleaseKeys: keys, Features: features,
		PackageVersion: "1" + strings.Repeat("a", MaxPackageVersionBytes-1)}
	b, err := Encode(TypeHello, 1, h)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) >= 16<<10 {
		t.Fatalf("largest hello is %d bytes, must stay below 16 KiB", len(b))
	}
}
