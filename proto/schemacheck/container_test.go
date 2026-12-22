package schemacheck

import (
	"testing"

	"go.cloud.me/test-agent/proto"
)

// hello.json carries the optional container_engine (docker or podman) and container_rootless. A
// hello without them (agents before the fields, and every agent outside a container) stays valid; another engine,
// another spelling, an empty engine or a rootless flag that is not a boolean is refused.
func TestContainerHelloSchema(t *testing.T) {
	base := `{"protocol_version":1,"node_id":"nA","agent_version":"1.7.11","platform":"docker","os":"linux","arch":"amd64",` +
		`"channel":"stable","mem_total_mb":1024,"capabilities":["ipv4","icmp4"]`
	for name, extra := range map[string]string{
		"none":                     "",
		"docker":                   `,"container_engine":"docker","container_rootless":false`,
		"podman with root":         `,"container_engine":"podman","container_rootless":false`,
		"podman without root":      `,"container_engine":"podman","container_rootless":true`,
		"podman, rootless unknown": `,"container_engine":"podman"`,
	} {
		if err := ValidateFile("hello.json", []byte(base+extra+"}")); err != nil {
			t.Errorf("%s: rejected: %v", name, err)
		}
	}
	for name, extra := range map[string]string{
		"lxc":           `,"container_engine":"lxc"`,
		"Docker":        `,"container_engine":"Docker"`,
		"versioned":     `,"container_engine":"podman-5.4.2"`,
		"empty":         `,"container_engine":""`,
		"string flag":   `,"container_engine":"podman","container_rootless":"true"`,
		"numeric flag":  `,"container_engine":"podman","container_rootless":1`,
		"unknown field": `,"container_engine":"podman","container_name":"x"`,
	} {
		if err := ValidateFile("hello.json", []byte(base+extra+"}")); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The same through the frame validator the contract tests and the fake center use.
	yes := true
	b, err := proto.Encode(proto.TypeHello, 1, proto.Hello{ProtocolVersion: 1, NodeID: "nA", AgentVersion: "1.7.11",
		Platform: proto.PlatformDocker, OS: "linux", Arch: proto.ArchAMD64, Channel: proto.ChannelStable,
		Capabilities: []proto.Capability{}, ContainerEngine: proto.ContainerPodman, ContainerRootless: &yes})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateAgentFrame(b); err != nil {
		t.Errorf("rootless Podman hello frame: %v", err)
	}
}
