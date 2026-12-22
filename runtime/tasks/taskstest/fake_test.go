package taskstest_test

import (
	"encoding/json"
	"testing"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/proto/schemacheck"
	"go.cloud.me/test-agent/runtime/tasks/taskstest"
)

// fakegw validates every frame, so the samples must satisfy the kind schemas.
func TestSamplesMatchKindSchemas(t *testing.T) {
	for _, k := range proto.AllKinds() {
		t.Run(string(k), func(t *testing.T) {
			res := taskstest.SampleResult(k)
			if res == nil {
				t.Fatal("no sample result")
			}
			b, err := json.Marshal(res)
			if err != nil {
				t.Fatal(err)
			}
			if err := schemacheck.ValidateResultData(k, b); err != nil {
				t.Fatalf("result sample: %v: %s", err, b)
			}
			p := taskstest.SampleProgress(k)
			if (schemacheck.ProgressSchemaFile(k) != "") != (p != nil) {
				t.Fatalf("progress sample = %v, but the kind's progress schema is %q", p, schemacheck.ProgressSchemaFile(k))
			}
			if p == nil {
				return
			}
			b, err = json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := schemacheck.ValidateProgressData(k, b); err != nil {
				t.Fatalf("progress sample: %v: %s", err, b)
			}
		})
	}
}

func TestFakeCheck(t *testing.T) {
	f := &taskstest.Fake{Refuse: map[proto.Kind]proto.ErrorCode{proto.KindMTR: proto.CodeBlockedByPolicy}}
	ok := proto.Task{TaskID: "k1", TestID: "t1", Kind: proto.KindPing, DeadlineUnixMs: 1}
	cases := []struct {
		name string
		task proto.Task
		cfg  proto.NodeConfig
		want proto.ErrorCode
	}{
		{"valid", ok, proto.NodeConfig{}, ""},
		{"invalid envelope", proto.Task{TaskID: "k1", Kind: proto.KindPing, DeadlineUnixMs: 1}, proto.NodeConfig{}, proto.CodeInvalidParams},
		{"kind not allowed", ok, proto.NodeConfig{AllowedKinds: []proto.Kind{proto.KindHTTP}}, proto.CodeUnsupported},
		{"refused kind", proto.Task{TaskID: "k1", TestID: "t1", Kind: proto.KindMTR, DeadlineUnixMs: 1}, proto.NodeConfig{}, proto.CodeBlockedByPolicy},
	}
	for _, c := range cases {
		if got, _ := f.Check(c.task, c.cfg); got != c.want {
			t.Errorf("%s: code = %q, want %q", c.name, got, c.want)
		}
	}
	if len(f.Checked()) != len(cases) || len(f.Ran()) != 0 {
		t.Fatalf("checked %d ran %d", len(f.Checked()), len(f.Ran()))
	}
	f.CheckFn = func(proto.Task, proto.NodeConfig) (proto.ErrorCode, string) { return proto.CodeNodeLimit, "hook" }
	if got, why := f.Check(ok, proto.NodeConfig{}); got != proto.CodeNodeLimit || why != "hook" {
		t.Fatalf("CheckFn not consulted: %q %q", got, why)
	}
}
