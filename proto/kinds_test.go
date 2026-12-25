package proto

import "testing"

func TestTaskErrorCodes(t *testing.T) {
	want := []ErrorCode{
		CodeTimeout, CodeDNSFailed, CodeConnectRefused, CodeConnectFailed, CodeTLSFailed,
		CodeHTTPFailed, CodeBlockedByPolicy, CodeInvalidParams, CodeNodeBusy, CodeNodeLimit,
		CodeUnsupported, CodeInternal, CodeNodeOffline, CodeStaleTask,
	}
	got := TaskErrorCodes()
	if len(got) != len(want) {
		t.Fatalf("TaskErrorCodes() has %d codes, want %d: %v", len(got), len(want), got)
	}
	seen := map[ErrorCode]bool{}
	for _, c := range got {
		if seen[c] {
			t.Errorf("duplicate code %q", c)
		}
		seen[c] = true
	}
	for _, c := range want {
		if !seen[c] {
			t.Errorf("TaskErrorCodes() lacks %q", c)
		}
	}
	// node_offline is produced by the center, never by an agent.
	if CodeNodeOffline != "node_offline" {
		t.Errorf("CodeNodeOffline = %q", CodeNodeOffline)
	}
	// Session-level codes travel in error frames, not in task results.
	for _, c := range []ErrorCode{CodeAuthFailed, CodeProtocolVersion, CodeDuplicateSession, CodeNodeDisabled} {
		if seen[c] {
			t.Errorf("session code %q listed as a task code", c)
		}
	}
}

func TestTaskErrorCodesReturnsCopy(t *testing.T) {
	a := TaskErrorCodes()
	a[0] = "tampered"
	if TaskErrorCodes()[0] == "tampered" {
		t.Fatal("TaskErrorCodes must return a fresh slice")
	}
}
