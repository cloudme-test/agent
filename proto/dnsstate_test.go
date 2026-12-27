package proto

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
)

func validDNSState() DNSState {
	return DNSState{Version: DNSStateV1, Servers: []DNSServer{
		{N: 1, Net: DNSNetPrivate, State: DNSStateSilent, Asked: 60, Lost: 60},
		{N: 2, Net: DNSNetPublic, State: DNSStateOK, Asked: 415, Lost: 3, Ms: 11.8}}}
}

func TestDNSStateWellFormed(t *testing.T) {
	if !validDNSState().WellFormed() {
		t.Fatal("a valid state is refused")
	}
	if none := (DNSState{Version: DNSStateV1}); !none.WellFormed() {
		t.Fatal("a state without servers is refused")
	}
	for name, change := range map[string]func(*DNSState){
		"version":       func(d *DNSState) { d.Version = 2 },
		"position":      func(d *DNSState) { d.Servers[1].N = 1 },
		"net":           func(d *DNSState) { d.Servers[0].Net = "192.0.2.1" },
		"state":         func(d *DNSState) { d.Servers[0].State = "<b>" },
		"errors":        func(d *DNSState) { d.Servers[0].State = "errors" }, // not on the privacy page
		"more lost":     func(d *DNSState) { d.Servers[1].Lost = 416 },
		"huge count":    func(d *DNSState) { d.Servers[1].Asked = math.MaxInt64 },
		"negative time": func(d *DNSState) { d.Servers[1].Ms = -1 },
		"no number":     func(d *DNSState) { d.Servers[1].Ms = math.NaN() },
		"too many": func(d *DNSState) {
			for n := 3; n <= MaxDNSServers+1; n++ {
				s := d.Servers[1]
				s.N = n
				d.Servers = append(d.Servers, s)
			}
		},
	} {
		d := validDNSState()
		change(&d)
		if d.WellFormed() {
			t.Errorf("%s: accepted", name)
		}
	}
}

// The names on the wire: other programs read them.
func TestDNSNamesOnTheWire(t *testing.T) {
	b, err := json.Marshal(struct {
		H Heartbeat
		R HTTPTiming
		D DNSResult
	}{Heartbeat{DNS: &DNSState{Version: 1, Servers: validDNSState().Servers}},
		HTTPTiming{DNSMs: 20, DNSWaitMs: 1000.5, DNSClock: DNSClockAnswer}, DNSResult{SystemServer: 2, DNSWaitMs: 1000}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"dns":{"v":1,"servers":[{"n":1,"net":"private","state":"silent","asked":60,"lost":60},{"n":2,"net":"public","state":"ok","asked":415,"lost":3,"ms":11.8}]}`,
		`"dns_wait_ms":1000.5,"dns_clock":"answer"`, `"system_server":2,"dns_wait_ms":1000`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s is missing in %s", want, b)
		}
	}
	b, _ = json.Marshal(struct {
		H Heartbeat
		R HTTPTiming
		D DNSResult
	}{})
	for _, not := range []string{`"dns"`, "dns_wait_ms", "dns_clock", "system_server"} {
		if strings.Contains(string(b), not) {
			t.Errorf("%s is there without a value: %s", not, b)
		}
	}
}

// The privacy page names what the node tells of its name servers. A field that is added
// here has to be named there first, in every language.
func TestDNSStateHoldsWhatThePrivacyPageNames(t *testing.T) {
	names := func(v any) (out []string) {
		for f := range reflect.TypeOf(v).Fields() {
			out = append(out, strings.Split(f.Tag.Get("json"), ",")[0])
		}
		return out
	}
	if got := strings.Join(append(names(DNSState{}), names(DNSServer{})...), " "); got != "v servers n net state asked lost ms" {
		t.Errorf("the heartbeat's dns holds %s", got)
	}
}
