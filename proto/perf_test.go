package proto

import (
	"encoding/json"
	"math"
	"testing"
)

func validPerf() Perf {
	return Perf{Version: PerfV1, CPUs: 2, TLSMicros: 9000, ParseMicros: 150, WakeMicros: 200, WakeP90Micros: 600,
		SleepP90Micros: 400, Load1: 0.3}
}

func TestPerfWellFormed(t *testing.T) {
	if !validPerf().WellFormed() {
		t.Fatal("a valid measurement is not well formed")
	}
	zero := Perf{Version: PerfVersion, CPUs: 1} // a platform that could measure nothing but the CPU count
	if !zero.WellFormed() {
		t.Fatal("zero parts are allowed")
	}
	for name, mutate := range map[string]func(*Perf){
		"version":       func(p *Perf) { p.Version = PerfV2 + 1 },
		"no version":    func(p *Perf) { p.Version = 0 },
		"no cpus":       func(p *Perf) { p.CPUs = 0 },
		"too many cpus": func(p *Perf) { p.CPUs = MaxPerfCPUs + 1 },
		"negative tls":  func(p *Perf) { p.TLSMicros = -1 },
		"huge parse":    func(p *Perf) { p.ParseMicros = MaxPerfMicros + 1 },
		"negative wake": func(p *Perf) { p.WakeMicros, p.WakeP90Micros = -5, -5 },
		"p90 below p50": func(p *Perf) { p.WakeP90Micros = p.WakeMicros - 1 },
		"huge sleep":    func(p *Perf) { p.SleepP90Micros = MaxPerfMicros + 1 },
		"negative load": func(p *Perf) { p.Load1 = -0.1 },
		"NaN load":      func(p *Perf) { p.Load1 = math.NaN() },
		"infinite load": func(p *Perf) { p.Load1 = math.Inf(1) },
		"overflow load": func(p *Perf) { p.Load1 = math.MaxFloat64 },
	} {
		p := validPerf()
		mutate(&p)
		if p.WellFormed() {
			t.Errorf("%s: %+v counts as well formed", name, p)
		}
	}
}

// The heartbeat stays compatible both ways: an agent before 1.2 sends no perf,
// and a receiver that does not know the field ignores it.
func TestHeartbeatPerfCompatible(t *testing.T) {
	var hb Heartbeat
	if err := json.Unmarshal([]byte(`{"load1":0.5,"mem_used_mb":20,"running_tasks":0,"buffered_bytes":0,"uptime_sec":9}`), &hb); err != nil ||
		hb.Perf != nil {
		t.Fatalf("old heartbeat: %+v, %v", hb, err)
	}
	p := validPerf()
	b, err := json.Marshal(Heartbeat{Load1: 0.5, Perf: &p})
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Load1 float64 `json:"load1"`
	}
	if err := json.Unmarshal(b, &old); err != nil || old.Load1 != 0.5 {
		t.Fatalf("an older receiver: %+v, %v", old, err)
	}
	var back Heartbeat
	if err := json.Unmarshal(b, &back); err != nil || back.Perf == nil || *back.Perf != p {
		t.Fatalf("round trip: %+v, %v", back, err)
	}
	if b, _ := json.Marshal(Heartbeat{}); string(b) != `{"load1":0,"mem_used_mb":0,"running_tasks":0,"buffered_bytes":0,"uptime_sec":0}` {
		t.Fatalf("a heartbeat without a measurement: %s", b)
	}
}
