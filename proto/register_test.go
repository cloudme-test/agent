package proto

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// I4: an agent from before a protocol bump cannot speak to the gateway, so the
// bootstrap endpoint (plain HTTPS) carries the signed upgrade for it.
func TestBootstrapCarriesUpgradeForOldAgents(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	up := testUpgrade()
	up.Signature = base64.StdEncoding.EncodeToString(
		ed25519.Sign(priv, UpgradeMessage(up, PlatformOpenWrt, ArchMIPSLE)))
	in := Bootstrap{
		Gateways:        []GatewayInfo{{ID: "hk", URL: "wss://gw-hk.cloud.me/v1/ws", Region: "hk"}},
		FallbackURL:     "wss://agent.cloud.me/v1/ws",
		MinAgentVersion: "v1.2.0",
		Upgrade:         &up,
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"min_agent_version":"v1.2.0"`) || !strings.Contains(string(b), `"upgrade":{`) {
		t.Fatalf("wire form lacks the new keys: %s", b)
	}
	var out Bootstrap
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.MinAgentVersion != "v1.2.0" || out.Upgrade == nil || out.Upgrade.Version != up.Version {
		t.Fatalf("round trip = %+v", out)
	}
	if !VerifyUpgrade(pub, *out.Upgrade, PlatformOpenWrt, ArchMIPSLE) {
		t.Fatal("bootstrap upgrade does not verify after a JSON round trip")
	}
	if VerifyUpgrade(pub, *out.Upgrade, PlatformOpenWrt, ArchMIPS) {
		t.Fatal("bootstrap upgrade verifies for another architecture")
	}
}

func TestBootstrapUpgradeIsOptional(t *testing.T) {
	b, err := json.Marshal(Bootstrap{Gateways: []GatewayInfo{}, FallbackURL: "wss://agent.cloud.me/v1/ws"})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"min_agent_version", "upgrade"} {
		if strings.Contains(string(b), key) {
			t.Errorf("%s must be omitted for an up-to-date caller: %s", key, b)
		}
	}
}

// Addrs and CertPin describe the IP-direct path of a gateway. Both are
// omitted when empty, so a center that does not know them stays compatible.
func TestGatewayInfoDirectFields(t *testing.T) {
	b, err := json.Marshal(GatewayInfo{ID: "hk", URL: "wss://gw-hk.cloud.me/v1/ws", Region: "hk"})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"addrs", "cert_pin"} {
		if strings.Contains(string(b), key) {
			t.Errorf("%s must be omitted when empty: %s", key, b)
		}
	}
	in := GatewayInfo{ID: "hk", URL: "wss://gw-hk.cloud.me/v1/ws", Region: "hk",
		Addrs:   []string{"203.0.113.7:8443", "[2001:db8::1]:8443"},
		CertPin: "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="}
	b, err = json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"addrs":["203.0.113.7:8443","[2001:db8::1]:8443"]`, `"cert_pin":"AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("wire form lacks %s: %s", want, b)
		}
	}
	var out GatewayInfo
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.CertPin != in.CertPin || len(out.Addrs) != 2 || out.Addrs[0] != in.Addrs[0] || out.Addrs[1] != in.Addrs[1] {
		t.Fatalf("round trip = %+v", out)
	}
	// A gateway entry from an older center has neither key.
	var old GatewayInfo
	if err := json.Unmarshal([]byte(`{"id":"hk","url":"wss://gw-hk.cloud.me/v1/ws","region":"hk"}`), &old); err != nil ||
		old.Addrs != nil || old.CertPin != "" {
		t.Fatalf("entry without the keys: %+v, %v", old, err)
	}
}
