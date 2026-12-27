package agent

import (
	"io"
	"log/slog"
	"net/netip"
	"testing"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/runtime/platform"
)

// While the line is blocked no health window counts. The first one after an answer does
// not either, it began before; from the next one on they do again.
func TestABlockEndsWithAnAnswer(t *testing.T) {
	egress.UseForTest(func() (egress.Line, error) {
		return egress.Line{Name: "en0", Index: 15, V4: true, Resolver: netip.MustParseAddrPort("192.0.2.1:53")}, nil
	})
	t.Cleanup(func() { egress.UseForTest(nil) })
	c, err := withDefaults(Config{TLS: testTLS, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Settings: testSettings, Profile: platform.Profile{RunDir: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	a := newAgent(c)
	a.line.blocked = true
	for i, want := range []bool{true, true} {
		if got := a.lineWasOut(); got != want {
			t.Errorf("window %d of a blocked line: out %v", i, got)
		}
	}
	a.st.RealLine = unavailable + egress.ErrBlocked.Error()
	a.lineAnswers()
	for i, want := range []bool{true, false, false} {
		if got := a.lineWasOut(); got != want {
			t.Errorf("window %d after the answer: out %v, want %v", i, got, want)
		}
	}
}

// The page is asked of the fallback gateway's host, never of the site.
func TestExitPage(t *testing.T) {
	for in, want := range map[string]string{
		"wss://agent.cloud.me/v1/ws":      "https://agent.cloud.me/cdn-cgi/trace",
		"wss://gw.example.com:8443/v1/ws": "https://gw.example.com:8443/cdn-cgi/trace",
	} {
		if got := exitPage(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}
