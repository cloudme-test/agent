//go:build !linux

package netguard

import "net/netip"

// systemRoutes is only implemented for Linux, the only platform the agent ships for.
func systemRoutes() ([]netip.Addr, []netip.Prefix, error) { return nil, nil, nil }

// SystemLocalNetsAllTables is SystemLocalNets off Linux.
func SystemLocalNetsAllTables() (LocalNets, error) { return SystemLocalNets() }
