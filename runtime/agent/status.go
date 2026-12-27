package agent

import (
	"encoding/json"
	"slices"

	"go.cloud.me/test-agent/nameservers"
	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/fsutil"
)

// StatusFile is written into the run directory.
const StatusFile = "status.json"

const (
	// PhaseConfigError: the settings cannot be used (LastError); the agent does not
	// run with them.
	PhaseConfigError = "config_error"
	phaseRegistering = "registering"
	// PhaseNoLine: the owner wants the Mac's own line used, and it cannot be
	// (Status.RealLine). The agent stays offline and never goes by the VPN.
	PhaseNoLine = "no_real_line"
	// PhaseNotRunning is never in the file.
	PhaseNotRunning = "not_running"
)

// maxStatusBytes bounds what ReadStatus reads; a status file is a few hundred
// bytes.
const maxStatusBytes = 256 << 10

// Status is what the LuCI page, `cloudme-test-agent status`, install scripts and
// tests read. Phase is one of: starting, clock, need_token, registering,
// token_rejected, identity_error, connecting, connected, waiting, stopped,
// config_error, no_real_line. `status` alone says not_running, of an agent that ended without a
// word (package single).
type Status struct {
	Version           string               `json:"version"`
	NodeID            string               `json:"node_id,omitempty"`
	Platform          string               `json:"platform"`
	Phase             string               `json:"phase"`
	Connected         bool                 `json:"connected"`
	GatewayID         string               `json:"gateway_id,omitempty"`
	RunningTasks      int                  `json:"running_tasks"`
	BufferedResults   int                  `json:"buffered_results"`
	TrafficDayBytes   int64                `json:"traffic_day_bytes"`
	TrafficMonthBytes int64                `json:"traffic_month_bytes"`
	LimitedBy         string               `json:"limited_by,omitempty"`
	LastError         string               `json:"last_error,omitempty"`
	LastUpgrade       *proto.UpgradeReport `json:"last_upgrade,omitempty"`
	RealLine          string               `json:"real_line,omitempty"`      // with the option on: the interface in use, or "unavailable: " and why
	RealLineNote      string               `json:"real_line_note,omitempty"` // what the comparison of the exits found
	NameServers       []nameservers.Status `json:"name_servers,omitempty"`   // the node's own, with their addresses, which stay on the node
	UpdatedUnixMs     int64                `json:"updated_unix_ms"`          // when it was written, which is when something in it had changed
}

// texts are s without the time, whole and without the counts that every test
// moves: what tells whether a new status file would say anything new.
func (s Status) texts() (all, rest string) {
	s.UpdatedUnixMs = 0
	b, _ := json.Marshal(s)
	all = string(b)
	s.RunningTasks, s.BufferedResults, s.TrafficDayBytes, s.TrafficMonthBytes = 0, 0, 0, 0
	s.NameServers = slices.Clone(s.NameServers)
	for i := range s.NameServers {
		s.NameServers[i].Asked, s.NameServers[i].Lost, s.NameServers[i].Ms = 0, 0, 0
	}
	b, _ = json.Marshal(s)
	return all, string(b)
}

// WriteStatus writes s (world-readable: it holds no secrets). It is not synced: the
// agent writes a new one at its next start.
func WriteStatus(path string, s Status) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.ReplaceFile(path, append(b, '\n'), 0o644)
}

// ReadStatus reads a status file. On routers it is in the shared /tmp, and the
// reader (`cloudme-test-agent status`, often root) must not be led elsewhere: a
// symlink is not followed, a FIFO does not block, and a file larger than
// maxStatusBytes is not read (fsutil.ReadRegular).
func ReadStatus(path string) (Status, error) {
	var s Status
	b, err := fsutil.ReadRegular(path, maxStatusBytes)
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}
