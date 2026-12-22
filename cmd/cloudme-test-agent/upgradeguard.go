//go:build !cmt_testkey

package main

import (
	"log/slog"

	"go.cloud.me/test-agent/netguard"
)

// upgradeChecker returns the checker for the self-upgrade download. nil makes
// the agent use the production guard (netguard.New with the static rules and
// the node's own networks), which is what every release build does. The
// exceptions for end-to-end tests exist only in upgradeguard_testkey.go, which
// is compiled with -tags cmt_testkey and never into a release; this build reads
// neither an environment variable nor a file for them.
func upgradeChecker(func(string) string, string, *slog.Logger) netguard.Checker { return nil }
