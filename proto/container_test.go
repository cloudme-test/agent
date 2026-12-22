package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// The two engines hello.json's enum allows (container_engine); another engine, another spelling or Podman's
// versioned engine line is none of them.
func TestValidContainerEngine(t *testing.T) {
	for v, want := range map[string]bool{
		"docker": true, "podman": true,
		"": false, "Docker": false, "PODMAN": false, "podman-5.4.2": false, "lxc": false, " docker": false, "docker\n": false,
	} {
		if got := ValidContainerEngine(v); got != want {
			t.Errorf("ValidContainerEngine(%q) = %v, want %v", v, got, want)
		}
	}
}

// The fields are sent only when set: an agent outside a container sends neither, one in a container sends the engine
// and the rootless flag, false included.
func TestHelloContainerFieldsEncoding(t *testing.T) {
	h := Hello{ProtocolVersion: 1, NodeID: "nA", AgentVersion: "1.7.11", Platform: PlatformLinux, OS: "linux", Arch: ArchAMD64,
		Channel: ChannelStable, Capabilities: []Capability{}}
	b, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "container_") {
		t.Fatalf("a hello outside a container carries container facts: %s", b)
	}
	yes, no := true, false
	h.Platform, h.ContainerEngine, h.ContainerRootless = PlatformDocker, ContainerPodman, &yes
	if b, err = json.Marshal(h); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"container_engine":"podman"`, `"container_rootless":true`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("rootless Podman hello lacks %s: %s", want, b)
		}
	}
	h.ContainerEngine, h.ContainerRootless = ContainerDocker, &no
	if b, err = json.Marshal(h); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"container_engine":"docker"`, `"container_rootless":false`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("Docker hello lacks %s: %s", want, b)
		}
	}
}
