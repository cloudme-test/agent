package agent

import (
	"encoding/json"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/fsutil"
)

// StatusFile is written into the run directory.
const StatusFile = "status.json"

// maxStatusBytes bounds what ReadStatus reads; a status file is a few hundred
// bytes.
const maxStatusBytes = 256 << 10

// Status is what the LuCI page, `cloudme-test-agent status`, install scripts and
// tests read. Phase is one of: starting, clock, need_token, registering,
// token_rejected, identity_error, connecting, connected, waiting, stopped.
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
	UpdatedUnixMs     int64                `json:"updated_unix_ms"`
}

// WriteStatus writes s atomically (world-readable: it holds no secrets).
func WriteStatus(path string, s Status) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, append(b, '\n'), 0o644)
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
