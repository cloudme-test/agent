package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEndpointConstants(t *testing.T) {
	if RegisterPath != "/api/agent/register" || BootstrapPath != "/api/agent/bootstrap" {
		t.Fatalf("paths = %s %s", RegisterPath, BootstrapPath)
	}
	if QueryPlatform != "platform" || QueryArch != "arch" || QueryVersion != "version" || QueryChannel != "channel" {
		t.Fatal("query parameter names changed")
	}
}

func TestBootstrapNormalized(t *testing.T) {
	b, _ := json.Marshal(Bootstrap{FallbackURL: "wss://agent.cloud.me/v1/ws"}.Normalized())
	if !strings.Contains(string(b), `"gateways":[]`) {
		t.Fatalf("gateways not [] : %s", b)
	}
}
