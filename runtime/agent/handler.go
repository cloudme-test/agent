package agent

import (
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/session"
)

// handler connects one session to the agent. Its methods run on the session's
// read goroutine and must not block (see session.Handler): anything slow is
// started with agent.spawn.
type handler struct {
	a      *agent
	report *proto.UpgradeReport // the report carried in this session's hello, as stored in state.json
	live   *live                // this session for the gateway registry follower
}

func (h *handler) Welcome(s *session.Session, w proto.Welcome, clk session.Clock) {
	a := h.a
	a.mgr.SetClock(clk.ServerTimeMs, clk.At)
	a.applyConfig(w.Config)
	if h.report != nil {
		if err := a.upg.ClearReport(h.report); err != nil {
			a.log.Warn("cannot clear upgrade report", "err", err)
		}
	}
	// Confirm the upgrade here, synchronously, and before anything else the
	// gateway sends: the gateway pushes the next upgrade right after welcome, and
	// the session reads that frame only after Welcome has returned. The upgrader
	// ignores offers while the running binary is still unconfirmed, so confirming
	// first is what lets the pushed offer through.
	if a.upg.PendingForSelf() {
		if err := a.upg.Confirm(); err != nil {
			a.welcomed.Store(true) // healthWatch goes on trying
			a.log.Warn("cannot confirm upgrade", "err", err)
		} else {
			a.confirmed.Store(true)
		}
	}
	a.setStatus(func(st *Status) {
		// A welcome ends the session errors, not the explanation of a blocked
		// upgrade download (applyUpgrade): that one comes back here every time.
		st.Connected, st.GatewayID, st.Phase, st.LastError = true, w.GatewayID, "connected", a.blockNote
	})
	a.lineWorks()
	// Before the sender: resumes a manager paused by a migration, then follows
	// the gateway registry for this session.
	a.startFollowing(h.live, w.Config.GatewaysRev)
	a.mgr.SetSender(s)
	// The flush writes every unconfirmed result, possibly megabytes: off the read
	// goroutine, which has to keep reading result_acks and pongs meanwhile.
	a.spawn(a.mgr.FlushBuffered)
	a.writeStatus()
	a.log.Info("connected", "gateway", w.GatewayID, "session", w.SessionID)
}

func (h *handler) Task(t proto.Task)     { h.a.mgr.Handle(t) }
func (h *handler) Cancel(c proto.Cancel) { h.a.mgr.Cancel(c.TaskID) }

// Config applies the new limits and follows a new gateway-list revision (the
// refresh runs in the background).
func (h *handler) Config(c proto.NodeConfig) {
	h.a.applyConfig(c)
	h.a.configRev(c.GatewaysRev)
}

// Upgrade applies the frame in the background: the download takes minutes.
// Frames that arrive meanwhile wait in a single slot (queueUpgrade).
func (h *handler) Upgrade(u proto.Upgrade) { h.a.queueUpgrade(u) }

func (h *handler) ResultAck(r proto.ResultAck) { h.a.mgr.Ack(r.TaskID) }
