package agent_test

import (
	"net/netip"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/fakegw"
	"go.cloud.me/test-agent/runtime/agent"
)

// dropAndReconnect ends the live session by taking the gateway down, waits until
// status.json shows the node disconnected with a last_error (the error that ended
// the session, and possibly the refused dials), brings the gateway back, takes the new
// session through welcome and returns the status as it was seen disconnected and
// the first status that shows the node connected again. The gateway is held down
// on purpose: with a plain close the agent reconnects after its 10 ms backoff,
// faster than the status file is polled, and the error would never be seen.
func (h *harness) dropAndReconnect() (down, up agent.Status) {
	h.t.Helper()
	fb := h.c.Gateway("fallback")
	if err := fb.SetDown(true); err != nil {
		h.t.Fatalf("SetDown(true): %v", err)
	}
	eventually(h.t, "the node disconnected with a last_error", func() bool {
		down = h.status()
		return !down.Connected && down.LastError != ""
	})
	if err := fb.SetDown(false); err != nil {
		h.t.Fatalf("SetDown(false): %v", err)
	}
	_ = h.session()
	eventually(h.t, "the node connected again", func() bool {
		up = h.status()
		return up.Connected
	})
	return down, up
}

// The last_error a session leaves behind is the error that ended it. It is not
// stale after the node is back: the next welcome clears it (handler.Welcome),
// except for the explanation of a refused upgrade download, which welcome puts
// back (the blockNote of agent.applyUpgrade). The other tests only look at the
// first connection, where last_error is empty anyway; these two go through
// "healthy, ended with an error, healthy again".
func TestWelcomeClearsTheErrorThatEndedTheSession(t *testing.T) {
	t.Run("no upgrade note: last_error is empty after welcome", func(t *testing.T) {
		h := newHarness(t, fakegw.Options{})
		h.start()
		_ = h.session()
		eventually(t, "the node connected", func() bool { return h.status().Connected })
		if st := h.status(); st.LastError != "" {
			t.Fatalf("status of a healthy session = %+v, want no last_error", st)
		}

		down, up := h.dropAndReconnect()
		t.Logf("last_error while disconnected: %q", down.LastError)
		if up.LastError != "" {
			t.Fatalf("status after welcome = %+v, want the session's error (%q) cleared", up, down.LastError)
		}
		h.holdsLastError("", 300*time.Millisecond)
		_ = h.stop()
	})

	t.Run("upgrade block note: last_error is the note after welcome", func(t *testing.T) {
		const note = "upgrade download blocked: resolver returned a reserved address (fake-ip DNS?)"
		h := newHarness(t, fakegw.Options{PublicHost: "localhost"})
		// The default checker lets 127.0.0.1 through; the resolver decides who is
		// refused (as in TestUpgradeBlockNoteLifecycle).
		h.cfg.UpgradeResolver = fixedResolver{netip.MustParseAddr("198.18.0.1")}
		first := h.offer("v2.0.0")
		h.c.SetPushUpgrade(&first)
		h.start()
		_ = h.session()
		eventually(t, "the blocked download explained", func() bool { return h.status().LastError == note })

		down, up := h.dropAndReconnect()
		t.Logf("last_error while disconnected: %q", down.LastError)
		// The wait for "disconnected with a last_error" is satisfied by the note
		// too, so check what it saw: the session's end must have replaced the note
		// with the session's error. Otherwise welcome is not what puts it back and
		// the check below proves nothing.
		if down.LastError == note {
			t.Fatalf("status while disconnected = %+v, want the session's error as last_error, not the upgrade block note", down)
		}
		if up.LastError != note {
			t.Fatalf("status after welcome = %+v, want last_error %q (the note, not empty and not the session's error %q)",
				up, note, down.LastError)
		}
		h.holdsLastError(note, 300*time.Millisecond)
		_ = h.stop()
	})
}
