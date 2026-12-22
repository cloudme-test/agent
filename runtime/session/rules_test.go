package session

import (
	"testing"
	"time"
)

func TestHeartbeatInterval(t *testing.T) {
	for sec, want := range map[int]time.Duration{
		-5: DefaultHeartbeat, 0: DefaultHeartbeat, 1: time.Second, 25: 25 * time.Second,
		300: 300 * time.Second, 301: 300 * time.Second, 1 << 30: 300 * time.Second,
	} {
		if got := heartbeatInterval(sec); got != want {
			t.Errorf("heartbeatInterval(%d) = %v, want %v", sec, got, want)
		}
	}
}

// The ping timeout is min(max(interval, 5 s), 10 s): a late pong on a busy host
// does not drop a healthy session when the interval is 1 s.
func TestPingTimeout(t *testing.T) {
	for iv, want := range map[time.Duration]time.Duration{
		time.Second: 5 * time.Second, 2 * time.Second: 5 * time.Second, 5 * time.Second: 5 * time.Second,
		7 * time.Second: 7 * time.Second, 10 * time.Second: 10 * time.Second,
		25 * time.Second: 10 * time.Second, 300 * time.Second: 10 * time.Second,
	} {
		if got := pingTimeout(iv); got != want {
			t.Errorf("pingTimeout(%v) = %v, want %v", iv, got, want)
		}
	}
}
