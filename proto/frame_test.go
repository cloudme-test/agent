package proto

import (
	"errors"
	"strings"
	"testing"
)

func TestEncodeDecodeRoundTrip(t *testing.T) {
	lastUpgrade := UpgradeReport{FromVersion: "v1.0.0", ToVersion: "v1.1.0", Outcome: UpgradeRolledBack,
		Reason: "no_welcome", AtUnixMs: 1700000000000}
	in := Hello{
		ProtocolVersion: Version, NodeID: "nAbc", AgentVersion: "v1.0.0",
		Platform: PlatformOpenWrt, OS: "linux", Arch: ArchMIPSLE, Channel: ChannelStable, MemTotalMB: 256,
		Capabilities: []Capability{CapICMP4, CapIPv6},
		LastUpgrade:  &lastUpgrade,
	}
	b, err := Encode(TypeHello, 7, in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"t":"hello"`) || !strings.Contains(string(b), `"seq":7`) {
		t.Fatalf("unexpected wire form: %s", b)
	}
	f, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if f.Type != TypeHello || f.Seq != 7 {
		t.Fatalf("frame = %+v", f)
	}
	out, err := Payload[Hello](f)
	if err != nil {
		t.Fatal(err)
	}
	if out.Arch != ArchMIPSLE || !strings.Contains(string(b), `"arch":"mipsle_softfloat"`) {
		t.Fatalf("arch = %q, wire: %s", out.Arch, b)
	}
	if out.NodeID != "nAbc" || out.Platform != PlatformOpenWrt || len(out.Capabilities) != 2 {
		t.Fatalf("payload = %+v", out)
	}
	// The fields added after the first version of the protocol must survive the
	// trip too: a gateway that dropped them would offer the wrong channel and
	// never learn that an upgrade was rolled back.
	if out.Channel != ChannelStable || !strings.Contains(string(b), `"channel":"stable"`) {
		t.Fatalf("channel = %q, wire: %s", out.Channel, b)
	}
	if out.LastUpgrade == nil || *out.LastUpgrade != lastUpgrade {
		t.Fatalf("last_upgrade = %+v, want %+v", out.LastUpgrade, lastUpgrade)
	}
}

func TestEncodeWithoutPayload(t *testing.T) {
	b, err := Encode(TypeHeartbeat, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Data) != 0 {
		t.Fatalf("Data = %s, want empty", f.Data)
	}
	if _, err := Payload[Heartbeat](f); err == nil {
		t.Fatal("Payload on empty frame should fail")
	}
}

func TestDecodeRejectsBadInput(t *testing.T) {
	cases := map[string][]byte{
		"not json":  []byte("{"),
		"no type":   []byte(`{"seq":1}`),
		"too large": []byte(`{"t":"hb","d":"` + strings.Repeat("x", MaxFrameBytes) + `"}`),
	}
	for name, in := range cases {
		if _, err := Decode(in); err == nil {
			t.Errorf("%s: Decode succeeded, want error", name)
		}
	}
	if _, err := Decode([]byte(`{"t":"hb","d":"` + strings.Repeat("x", MaxFrameBytes) + `"}`)); !errors.Is(err, ErrFrameTooLarge) {
		t.Errorf("too large: err = %v, want ErrFrameTooLarge", err)
	}
}

func TestEncodeRejectsOversizedPayload(t *testing.T) {
	big := Progress{TaskID: "k1", Data: []byte(`"` + strings.Repeat("x", MaxFrameBytes) + `"`)}
	if _, err := Encode(TypeProgress, 1, big); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("err = %v, want ErrFrameTooLarge", err)
	}
}

func TestKinds(t *testing.T) {
	if len(AllKinds()) != 13 { // v1.3: doq, tls
		t.Fatalf("AllKinds() has %d kinds, want 13", len(AllKinds()))
	}
	for _, k := range AllKinds() {
		if !k.Valid() {
			t.Errorf("%s not valid", k)
		}
	}
	if Kind("cdn").Valid() {
		t.Error("cdn is composed by the center and must not be an agent kind")
	}
}
