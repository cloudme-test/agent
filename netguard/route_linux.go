//go:build linux

package netguard

import (
	"net/netip"
	"os"
)

// movesAbout: see route_darwin.go.
const movesAbout = false

func systemRoutes() ([]netip.Addr, []netip.Prefix, error) { return routesFrom(os.ReadFile) }
