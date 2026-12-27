//go:build !darwin

package probe

import (
	"net"

	"go.cloud.me/test-agent/netguard"
)

// SystemLookups is what looks names up the system's way.
func SystemLookups() netguard.Resolver { return net.DefaultResolver }
