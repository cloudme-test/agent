package schemagen

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

const schemaDir = "../schema"

func TestSchemasAreValidJSON(t *testing.T) {
	all, err := Schemas()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"frame.json", "hello.json", "task.json", "result.json",
		"params-http.json", "result-http.json", "progress-trace.json", "register-request.json"} {
		b, ok := all[name]
		if !ok {
			t.Errorf("missing %s", name)
			continue
		}
		var v map[string]any
		if err := json.Unmarshal(b, &v); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	var params map[string]any
	_ = json.Unmarshal(all["params-http.json"], &params)
	if params["additionalProperties"] != false {
		t.Errorf("params-http.json must forbid additional properties, got %v", params["additionalProperties"])
	}
}

func TestSchemasMatchCheckedInFiles(t *testing.T) {
	all, err := Schemas()
	if err != nil {
		t.Fatal(err)
	}
	onDisk, err := filepath.Glob(filepath.Join(schemaDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	var stale []string
	for _, p := range onDisk {
		if _, ok := all[filepath.Base(p)]; !ok {
			stale = append(stale, filepath.Base(p))
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("stale schema files %v; run: make schema", stale)
	}
	for name, want := range all {
		got, err := os.ReadFile(filepath.Join(schemaDir, name))
		if err != nil {
			t.Errorf("%s missing on disk; run: make schema", name)
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s is out of date; run: make schema", name)
		}
	}
}
