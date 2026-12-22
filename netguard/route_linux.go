//go:build linux

package netguard

import (
	"net/netip"
	"os"
)

func systemRoutes() ([]netip.Addr, []netip.Prefix, error) { return routesFrom(os.ReadFile) }
