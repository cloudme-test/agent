//go:build !darwin

package probe

import (
	"net"

	"go.cloud.me/test-agent/netguard"
)

// systemLookups is what the probes look names up with.
func systemLookups() netguard.Resolver { return net.DefaultResolver }
