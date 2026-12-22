package proto

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func validTask() Task {
	return Task{
		TaskID: "k1", TestID: "t1", Kind: KindPing, Params: json.RawMessage(`{}`),
		DeadlineUnixMs: 1_800_000_000_000,
	}
}

func TestTaskValidate(t *testing.T) {
	if err := validTask().Validate(); err != nil {
		t.Fatalf("valid task rejected: %v", err)
	}
	withRef := validTask()
	withRef.Ref = strings.Repeat("r", MaxRefBytes) // exactly 64 bytes
	if len(withRef.Ref) != 64 {
		t.Fatalf("test bug: ref is %d bytes", len(withRef.Ref))
	}
	if err := withRef.Validate(); err != nil {
		t.Fatalf("64-byte ref rejected: %v", err)
	}

	cases := []struct {
		name  string
		edit  func(*Task)
		field string
	}{
		{"empty task_id", func(x *Task) { x.TaskID = "" }, "task_id"},
		{"empty test_id", func(x *Task) { x.TestID = "" }, "test_id"},
		{"empty kind", func(x *Task) { x.Kind = "" }, "kind"},
		{"bad kind", func(x *Task) { x.Kind = "cdn" }, "kind"},
		{"65-byte ref", func(x *Task) { x.Ref = strings.Repeat("r", MaxRefBytes+1) }, "ref"},
		{"multibyte ref over 64 bytes", func(x *Task) { x.Ref = strings.Repeat("é", 33) }, "ref"}, // 66 bytes, 33 runes
		{"zero deadline", func(x *Task) { x.DeadlineUnixMs = 0 }, "deadline_unix_ms"},
		{"negative deadline", func(x *Task) { x.DeadlineUnixMs = -1 }, "deadline_unix_ms"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			task := validTask()
			c.edit(&task)
			err := task.Validate()
			if err == nil {
				t.Fatal("accepted, want error")
			}
			var pe *ParamError
			if !errors.As(err, &pe) || pe.Field != c.field {
				t.Fatalf("err = %v, want *ParamError for field %q", err, c.field)
			}
		})
	}
}

// ack, progress and result echo test_id, kind and ref of the task verbatim, so a
// result can be attributed to its test even after a reconnect or a gateway restart.
func TestTaskEchoFieldsRoundTrip(t *testing.T) {
	ref := "target:3"
	task := validTask()
	task.Ref = ref
	b, err := Encode(TypeTask, 0, task)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	gotTask, err := Payload[Task](f)
	if err != nil {
		t.Fatal(err)
	}
	if gotTask.Ref != ref || gotTask.Validate() != nil {
		t.Fatalf("task = %+v", gotTask)
	}

	// An unknown kind is echoed verbatim too (the agent may refuse a task it does not understand).
	echoes := []struct {
		typ     FrameType
		payload any
	}{
		{TypeAck, Ack{TaskID: "k1", TestID: "t1", Kind: KindPing, Ref: ref, Accepted: true}},
		{TypeProgress, Progress{TaskID: "k1", TestID: "t1", Kind: KindPing, Ref: ref, Step: 1, Data: json.RawMessage(`{}`)}},
		{TypeResult, Result{TaskID: "k1", TestID: "t1", Kind: KindPing, Ref: ref, Status: StatusOK}},
	}
	for _, e := range echoes {
		b, err := Encode(e.typ, 1, e.payload)
		if err != nil {
			t.Fatal(err)
		}
		f, err := Decode(b)
		if err != nil {
			t.Fatal(err)
		}
		var testID, kind, gotRef string
		switch e.typ {
		case TypeAck:
			v, err := Payload[Ack](f)
			if err != nil {
				t.Fatal(err)
			}
			testID, kind, gotRef = v.TestID, string(v.Kind), v.Ref
		case TypeProgress:
			v, err := Payload[Progress](f)
			if err != nil {
				t.Fatal(err)
			}
			testID, kind, gotRef = v.TestID, string(v.Kind), v.Ref
		case TypeResult:
			v, err := Payload[Result](f)
			if err != nil {
				t.Fatal(err)
			}
			testID, kind, gotRef = v.TestID, string(v.Kind), v.Ref
		}
		if testID != "t1" || kind != "ping" || gotRef != ref {
			t.Errorf("%s: test_id=%q kind=%q ref=%q, want t1/ping/%s", e.typ, testID, kind, gotRef, ref)
		}
		if !strings.Contains(string(f.Data), `"test_id":"t1"`) || !strings.Contains(string(f.Data), `"kind":"ping"`) {
			t.Errorf("%s: wire payload lacks test_id/kind: %s", e.typ, f.Data)
		}
	}

	// ref is optional on the wire: omitted when empty.
	b, err = Encode(TypeResult, 1, Result{TaskID: "k1", TestID: "t1", Kind: KindPing, Status: StatusOK})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"ref"`) {
		t.Errorf("empty ref must be omitted: %s", b)
	}
}

// I1: the final result of a stream kind carries every per-second sample, because
// progress frames are live-only. The worst case must fit in one frame.
func TestStreamResultCarriesAllSamples(t *testing.T) {
	samples := make([]Sample, MaxStreamSec)
	for i := range samples {
		samples[i] = Sample{Seq: i + 1, OffsetMs: 1799999.123456 - float64(i), RTTMs: 123456.789012}
	}
	data, err := json.Marshal(StreamResult{ResolvedIP: "2001:db8::1", Samples: samples,
		Stats: RTTStats{Sent: MaxStreamSec, Received: MaxStreamSec}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Encode(TypeResult, 1, Result{TaskID: "k1", TestID: "t1", Kind: KindPingStream,
		Status: StatusOK, Data: data}); err != nil {
		t.Fatalf("worst-case stream result does not fit in a frame: %v", err)
	}
	var back StreamResult
	if err := json.Unmarshal(data, &back); err != nil || len(back.Samples) != MaxStreamSec {
		t.Fatalf("round trip: %d samples, err %v", len(back.Samples), err)
	}
	if len(back.Stats.RTTs) != 0 {
		t.Errorf("Stats.RTTs must stay empty for stream results, got %d", len(back.Stats.RTTs))
	}
	// An empty run still serialises samples as [] (the key is required, not omitted).
	empty, err := json.Marshal(StreamResult{Samples: []Sample{}})
	if err != nil || !strings.Contains(string(empty), `"samples":[]`) {
		t.Errorf("empty StreamResult = %s, %v", empty, err)
	}
}

// I3: canonical architecture names. The signed upgrade message binds the arch
// string, so every spelling must be fixed here and never derived from GOARCH.
func TestArchNames(t *testing.T) {
	want := map[Arch]string{
		ArchAMD64: "amd64", ArchARM64: "arm64", ArchARMv7: "armv7", ArchARMv6: "armv6",
		ArchMIPS: "mips_softfloat", ArchMIPSLE: "mipsle_softfloat",
		ArchMIPS64: "mips64", ArchMIPS64LE: "mips64le", ArchRISCV64: "riscv64", Arch386: "386",
	}
	all := AllArches()
	if len(all) != len(want) {
		t.Fatalf("AllArches() has %d entries, want %d", len(all), len(want))
	}
	seen := map[Arch]bool{}
	for _, a := range all {
		name, ok := want[a]
		if !ok || string(a) != name {
			t.Errorf("unexpected arch %q", a)
		}
		if seen[a] {
			t.Errorf("duplicate arch %q", a)
		}
		seen[a] = true
		if !a.Valid() {
			t.Errorf("%q not valid", a)
		}
		// The name is embedded between newlines in the signed upgrade message.
		if a == "" || strings.ContainsAny(string(a), "\n\r \t") {
			t.Errorf("arch %q contains whitespace", a)
		}
	}
	for _, bad := range []Arch{"", "mipsle", "mips", "arm", "x86_64", "AMD64", "amd64 ", "aarch64", "ppc64le"} {
		if bad.Valid() {
			t.Errorf("%q must not be a valid arch", bad)
		}
	}
}

func TestAllArchesReturnsCopy(t *testing.T) {
	a := AllArches()
	a[0] = "tampered"
	if AllArches()[0] == "tampered" {
		t.Fatal("AllArches must return a fresh slice")
	}
}
