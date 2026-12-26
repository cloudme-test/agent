//go:build !linux && !darwin

package netguard

import (
	"errors"
	"net/netip"
)

// movesAbout: see route_darwin.go.
const movesAbout = false

// systemRoutes knows Linux and macOS, the systems the agent ships for. Elsewhere
// it is an error, so that Check refuses every address: a node that cannot tell
// its own networks must not run tests.
func systemRoutes() ([]netip.Addr, []netip.Prefix, error) {
	return nil, nil, errors.New("netguard: the routing table is not read on this system")
}

// SystemLocalNetsAllTables is SystemLocalNets off Linux.
func SystemLocalNetsAllTables() (LocalNets, error) { return SystemLocalNets() }
