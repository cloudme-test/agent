//go:build !cmt_android

package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"

	"go.cloud.me/test-agent/nameservers"
	"go.cloud.me/test-agent/probe"
	"go.cloud.me/test-agent/runtime/awake"
)

// A build without the cmt_android tag (the router builds, which no phone runs)
// has no Android support: the androidnet package and the phone's wiring are
// left out to keep the binary small (v1.5). These stand-ins keep the rest of
// the program the same.

// androidRuntime is empty here: there is never a phone's setup.
type androidRuntime struct{}

// androidCADirs and androidCADir: no Android CA store is looked for.
var androidCADirs []string

func androidCADir(func(string) string, []string) string { return "" }

// startAndroid only says that this build cannot serve a phone (the release
// gives phones the server builds; a router build on platform android is a
// mistake of whoever started it).
func startAndroid(_ context.Context, log *slog.Logger) (*androidRuntime, *bool) {
	log.Warn("this build of the agent has no Android support (a router build): the phone's network and DNS servers are not known")
	return nil, nil
}

func androidNetType(*androidRuntime) func() string { return nil }

func androidNetID(*androidRuntime) func() string { return nil }

func androidAwake(*androidRuntime, func(string) string, *slog.Logger) awake.Keeper { return nil }

// androidServers is never called: there is no phone's setup.
func androidServers(_ *androidRuntime, o nameservers.Options) *nameservers.Keeper {
	return nameservers.New(o)
}

func androidProbeOptions(*androidRuntime) probe.Options { return probe.Options{} }

// netinfoWith is `cloudme-test-agent netinfo` without Android support.
func netinfoWith(_ func(context.Context) ([]byte, error), _, stderr io.Writer) int {
	fmt.Fprintln(stderr, "netinfo: this build of the agent has no Android support")
	return exitUnreadable
}
