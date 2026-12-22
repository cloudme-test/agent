//go:build !cmt_android

package main

import (
	"bytes"
	"context"
	"log/slog"
	"testing"
)

// Without the cmt_android tag (router builds) there is no Android support:
// netinfo says so (exit 4), the phone's setup is nothing, and nothing changes
// in the hello or the probe options.
func TestNoAndroidSupport(t *testing.T) {
	var out, errb bytes.Buffer
	if code := realMain([]string{"agent", "netinfo"}, func(string) string { return "" }, &out, &errb); code != exitUnreadable ||
		out.Len() != 0 || !bytes.Contains(errb.Bytes(), []byte("no Android support")) {
		t.Fatalf("netinfo: %d %q %q", code, out.String(), errb.String())
	}
	var log bytes.Buffer
	if r, emu := startAndroid(context.Background(), slog.New(slog.NewTextHandler(&log, nil))); r != nil || emu != nil ||
		!bytes.Contains(log.Bytes(), []byte("no Android support")) {
		t.Fatalf("startAndroid: %v %v %q", r, emu, log.String())
	}
	if androidNetType(nil) != nil || androidCADir(func(string) string { return "" }, androidCADirs) != "" {
		t.Fatal("android parts in a build without Android support")
	}
	if o := androidProbeOptions(nil); o.Resolver != nil || o.SystemDNS != nil || o.LocalNets != nil {
		t.Fatalf("probe options %+v", o)
	}
}
