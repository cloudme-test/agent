package caps

import (
	"context"
	"net/netip"
	"slices"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

// host is a host whose networks the test changes.
type host struct {
	v4, v6, tcp bool
	net         string
	now         time.Time
	detected    int
}

func (h *host) watch(t *testing.T) *Watch {
	w := &Watch{netID: func() string { return h.net }, now: func() time.Time { return h.now },
		route: func(fam int) bool { return fam == 4 && h.v4 || fam == 6 && h.v6 },
		detect: func(context.Context) []proto.Capability {
			h.detected++
			out := []proto.Capability{proto.CapDoH}
			for c, have := range map[proto.Capability]bool{proto.CapIPv4: h.v4, proto.CapIPv6: h.v6, proto.CapDNSTCP: h.tcp && (h.v4 || h.v6)} {
				if have {
					out = append(out, c)
				}
			}
			slices.Sort(out)
			return out
		}}
	w.start(t.Context())
	return w
}

// looks looks n times, 30 s apart, and returns the last answer.
func (h *host) looks(t *testing.T, w *Watch, n int) (list []proto.Capability) {
	for range n {
		h.now = h.now.Add(30 * time.Second)
		list = w.Look(t.Context())
	}
	return list
}

func TestWatchFollowsTheRoutes(t *testing.T) {
	h := &host{v4: true, tcp: true, now: time.Unix(1_800_000_000, 0)}
	w := h.watch(t)
	if h.looks(t, w, 100); h.detected != 1 {
		t.Fatalf("detected %d times although nothing changed", h.detected)
	}
	h.v6 = true // the provider's IPv6 has come up
	if l := h.looks(t, w, 1); slices.Contains(l, proto.CapIPv6) || h.detected != 1 {
		t.Fatalf("%v after one look, detected %d times: a route that is just coming up", l, h.detected)
	}
	if l := h.looks(t, w, 1); !slices.Contains(l, proto.CapIPv6) || !slices.Contains(l, proto.CapDNSTCP) || h.detected != 2 {
		t.Fatalf("%v after two, detected %d times", l, h.detected)
	}
	h.v6 = false // gone for a moment
	h.looks(t, w, 1)
	h.v6 = true
	h.looks(t, w, 1)
	h.v6 = false
	h.looks(t, w, 1)
	h.v6 = true
	if h.looks(t, w, 10); h.detected != 2 {
		t.Fatalf("detected %d times for a route that comes and goes", h.detected)
	}
	h.v4, h.v6 = false, false // offline: nothing is learned from it
	if l := h.looks(t, w, 100); !slices.Contains(l, proto.CapIPv4) || !slices.Contains(l, proto.CapIPv6) || h.detected != 2 {
		t.Fatalf("%v while offline, detected %d times", l, h.detected)
	}
	h.v4 = true // back, without IPv6
	if l := h.looks(t, w, 2); slices.Contains(l, proto.CapIPv6) || h.detected != 3 {
		t.Fatalf("%v without IPv6, detected %d times", l, h.detected)
	}
}

// A phone goes to another network with the same families, where port 53 is filtered.
func TestWatchFollowsTheNetwork(t *testing.T) {
	h := &host{v4: true, tcp: true, net: "wlan0", now: time.Unix(1_800_000_000, 0)}
	w := h.watch(t)
	h.net, h.tcp = "rmnet1", false
	if l := h.looks(t, w, 2); slices.Contains(l, proto.CapDNSTCP) || h.detected != 2 {
		t.Fatalf("%v on the other network, detected %d times", l, h.detected)
	}
}

// A start during an outage: the routes are there, nothing gets through. DNS over TCP is tried again until it works, ever
// more rarely, and then no more.
func TestWatchTriesDNSOverTCPAgain(t *testing.T) {
	h := &host{v4: true, now: time.Unix(1_800_000_000, 0)}
	w := h.watch(t)
	h.looks(t, w, 2)
	if h.detected != 2 {
		t.Fatalf("detected %d times after a minute, want a second try", h.detected)
	}
	h.looks(t, w, 2*60*24)
	if h.detected < 24 || h.detected > 34 {
		t.Fatalf("detected %d times in a day of filtered port 53, want about once an hour", h.detected)
	}
	h.tcp = true
	if l := h.looks(t, w, 121); !slices.Contains(l, proto.CapDNSTCP) {
		t.Fatalf("%v an hour after it works", l)
	}
	n := h.detected
	if h.looks(t, w, 500); h.detected != n {
		t.Fatalf("detected %d more times although nothing is missing", h.detected-n)
	}
}

// A detection cut short says nothing.
func TestWatchKeepsItsListWhenCutShort(t *testing.T) {
	h := &host{v4: true, tcp: true, now: time.Unix(1_800_000_000, 0)}
	w := h.watch(t)
	h.v6 = true
	h.looks(t, w, 1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if l := w.Look(ctx); slices.Contains(l, proto.CapIPv6) {
		t.Fatalf("%v from a detection that was cut short", l)
	}
	if l := h.looks(t, w, 1); !slices.Contains(l, proto.CapIPv6) {
		t.Fatalf("%v at the next look", l)
	}
}

// The real host: what NewWatch finds is what Detect finds, and a look at a network that has not changed leaves it.
func TestWatchOnThisHost(t *testing.T) {
	closed := Options{DNSTCPProbe: []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:1")}, DNSTCPTimeout: time.Second}
	w := NewWatch(t.Context(), closed, nil)
	if want := Detect(t.Context(), closed); !slices.Equal(w.List(), want) || !slices.Equal(w.Look(t.Context()), want) {
		t.Fatalf("%v, want %v", w.List(), want)
	}
}
