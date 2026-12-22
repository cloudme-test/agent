package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// The gateway pushes upgrades by hello.channel, so the channel is always on
// the wire, even when it is the default.
func TestHelloChannelAlwaysSent(t *testing.T) {
	b, _ := json.Marshal(Hello{Channel: ChannelStable, Capabilities: []Capability{}})
	if !strings.Contains(string(b), `"channel":"stable"`) {
		t.Fatalf("wire = %s", b)
	}
	b, _ = json.Marshal(Hello{Capabilities: []Capability{}})
	if !strings.Contains(string(b), `"channel":""`) {
		t.Fatalf("channel must not be omitempty (the schema makes it required): %s", b)
	}
}

// Hello.LastUpgrade is omitted while nil and, once set, carries every field of
// the report on the wire.
func TestHelloLastUpgradeWire(t *testing.T) {
	b, err := json.Marshal(Hello{Channel: ChannelStable, Capabilities: []Capability{}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "last_upgrade") {
		t.Fatalf("last_upgrade present: %s", b)
	}
	rep := UpgradeReport{FromVersion: "v1.0.0", ToVersion: "v1.1.0", Outcome: UpgradeRolledBack, Reason: "no_welcome", AtUnixMs: 1}
	b, err = json.Marshal(Hello{Channel: ChannelBeta, Capabilities: []Capability{}, LastUpgrade: &rep})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"last_upgrade":{`, `"from_version":"v1.0.0"`, `"to_version":"v1.1.0"`,
		`"outcome":"rolled_back"`, `"reason":"no_welcome"`, `"at_unix_ms":1`, `"channel":"beta"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %s in %s", want, b)
		}
	}
	var back Hello
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.LastUpgrade == nil || *back.LastUpgrade != rep {
		t.Fatalf("round trip = %+v", back.LastUpgrade)
	}
}

// v1.5: a phone reports the transport of its network and whether its build
// says it is an emulator; every other platform leaves both out, so their
// hellos are what they were.
func TestHelloNetTypeAndEmulator(t *testing.T) {
	b, err := json.Marshal(Hello{Channel: ChannelStable, Capabilities: []Capability{}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "net_type") || strings.Contains(string(b), "emulator") {
		t.Fatalf("a hello without them carries them: %s", b)
	}
	no := false
	b, err = json.Marshal(Hello{Platform: PlatformAndroid, Channel: ChannelStable, Capabilities: []Capability{},
		NetType: NetCellular, Emulator: &no})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"net_type":"cellular"`, `"emulator":false`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %s in %s", want, b)
		}
	}
	for _, v := range []string{NetCellular, NetWiFi, NetEthernet, NetOther} {
		if !ValidNetType(v) {
			t.Errorf("%q not valid", v)
		}
	}
	if ValidNetType("5g") || ValidNetType("") {
		t.Error("an unknown or empty net_type is valid")
	}
	if NetCellular != "cellular" || NetWiFi != "wifi" || NetEthernet != "ethernet" || NetOther != "other" {
		t.Error("net_type values changed")
	}
}
