package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFailReasons(t *testing.T) {
	got := FailReasons()
	if len(got) == 0 {
		t.Fatal("no reasons")
	}
	seen := map[FailReason]bool{}
	for _, r := range got {
		if seen[r] {
			t.Errorf("duplicate reason %q", r)
		}
		seen[r] = true
		if !r.WellFormed() || !r.Known() || r.Sanitized() != r {
			t.Errorf("reason %q: well-formed %v, known %v", r, r.WellFormed(), r.Known())
		}
	}
	a := FailReasons()
	a[0] = "tampered"
	if FailReasons()[0] == "tampered" {
		t.Fatal("FailReasons must return a fresh slice")
	}
}

func TestFailReasonWellFormed(t *testing.T) {
	for _, s := range []string{"tls_reset", "x", "a1_b2", "quic_reset_2", strings.Repeat("a", MaxReasonBytes)} {
		r := FailReason(s)
		if !r.WellFormed() || r.Sanitized() != r {
			t.Errorf("%q must be well formed", s)
		}
	}
	for _, s := range []string{"", "TLS_reset", "tls-reset", "tls reset", "tls.reset", "<b>", "重置", "a\n", strings.Repeat("a", MaxReasonBytes+1)} {
		r := FailReason(s)
		if r.WellFormed() || r.Sanitized() != "" {
			t.Errorf("%q must not be well formed", s)
		}
	}
	if FailReason("quic_reset").Known() {
		t.Error("an unlisted reason is not known")
	}
}

// The reason is optional on the wire: omitted when empty (agents before 1.0.1
// never send it), and a receiver built before it existed ignores it.
func TestResultReasonWire(t *testing.T) {
	b, err := json.Marshal(Result{TaskID: "k1", TestID: "t1", Kind: KindHTTP, Status: StatusFailed, Code: CodeHTTPFailed})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "reason") {
		t.Fatalf("empty reason on the wire: %s", b)
	}
	b, err = Encode(TypeResult, 1, Result{TaskID: "k1", TestID: "t1", Kind: KindHTTP, Status: StatusFailed,
		Code: CodeHTTPFailed, Reason: ReasonTLSReset})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"code":"http_failed","reason":"tls_reset"`) {
		t.Fatalf("wire = %s", b)
	}
	f, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Payload[Result](f)
	if err != nil || r.Reason != ReasonTLSReset || r.Code != CodeHTTPFailed {
		t.Fatalf("decoded %+v, %v", r, err)
	}
	// What a receiver without the field (a v1.0.0 gateway) decodes: the same
	// result, the reason ignored, nothing rejected.
	type oldResult struct {
		TaskID string    `json:"task_id"`
		Status Status    `json:"status"`
		Code   ErrorCode `json:"code,omitempty"`
	}
	old, err := Payload[oldResult](f)
	if err != nil || old.TaskID != "k1" || old.Status != StatusFailed || old.Code != CodeHTTPFailed {
		t.Fatalf("old receiver: %+v, %v", old, err)
	}
}

// A reason that is not a JSON string decodes as no reason, and never makes
// the result undecodable; a string is kept as it is (Sanitized is the
// receiver's).
func TestResultReasonNotAString(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want FailReason
	}{
		{`"tls_reset"`, ReasonTLSReset},
		{`"<b>"`, "<b>"},
		{`""`, ""},
		{`null`, ""},
		{`5`, ""},
		{`-1.5e3`, ""},
		{`true`, ""},
		{`{}`, ""},
		{`{"a":"tls_reset"}`, ""},
		{`["tls_reset"]`, ""},
	} {
		in := `{"task_id":"k1","test_id":"t1","kind":"http","status":"failed","code":"http_failed","reason":` + c.raw +
			`,"started_unix_ms":1,"finished_unix_ms":2}`
		var r Result
		if err := json.Unmarshal([]byte(in), &r); err != nil {
			t.Errorf("reason %s: %v", c.raw, err)
			continue
		}
		if r.Reason != c.want || r.TaskID != "k1" || r.Status != StatusFailed || r.Code != CodeHTTPFailed || r.FinishedUnixMs != 2 {
			t.Errorf("reason %s: decoded %+v", c.raw, r)
		}
	}
	// The frame path too (Payload), as a gateway decodes it.
	f, err := Decode([]byte(`{"t":"result","seq":1,"d":{"task_id":"k1","status":"failed","reason":{"x":[1,2]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if r, err := Payload[Result](f); err != nil || r.Reason != "" || r.TaskID != "k1" {
		t.Fatalf("Payload: %+v, %v", r, err)
	}
}
