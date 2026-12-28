//go:build dnsmasq

package nameservers

import (
	"context"
	"net"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// A router's forwarder whose own server loses the first question: dnsmasq asks its
// server again only for the same question from the same port. From another port it would
// take it for another client's and wait two seconds (forwards).
//
// It needs dnsmasq, which is why it is run by hand: go test -tags dnsmasq -run Dnsmasq ./nameservers
func TestDnsmasqAsksAgain(t *testing.T) {
	path, err := exec.LookPath("dnsmasq")
	if err != nil {
		t.Fatal("no dnsmasq on this computer")
	}
	for addr, most := range map[string]time.Duration{"192.168.1.1:53": 1300 * ms, "192.0.2.1:53": 4 * time.Second} {
		t.Run(addr, func(t *testing.T) {
			var mu sync.Mutex
			asked := map[string]bool{}
			up := &fake{do: func(_ int, _ dns.ResponseWriter, q *dns.Msg) *dns.Msg {
				mu.Lock()
				defer mu.Unlock()
				k := q.Question[0].String()
				if !asked[k] {
					asked[k] = true
					return nil
				}
				return answer(q, "198.51.100.1")
			}}
			keeper(t, nil, up)
			_, upPort, _ := net.SplitHostPort(up.real)
			free, err := net.ListenPacket("udp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			_, port, _ := net.SplitHostPort(free.LocalAddr().String())
			free.Close()
			cmd := exec.Command(path, "--no-daemon", "--conf-file=/dev/null", "--no-resolv", "--no-hosts", "--bind-interfaces",
				"--listen-address=127.0.0.1", "--port="+port, "--server=127.0.0.1#"+upPort, "--user=root", "--pid-file=")
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
			time.Sleep(300 * ms)
			k := keeper(t, func(o *Options) { o.pace = normal }, &fake{addr: addr, do: silent})
			k.o.Dial = dialTo("127.0.0.1:" + port)
			r := lookup(t, k, "x.example", 0)
			good(t, r, "198.51.100.1")
			t.Logf("%s: %v, %+v, the server behind it was asked %d times", addr, r.took, r.Timing, up.n.Load())
			between(t, "the lookup", r.took, time.Second, most)
		})
	}
}

func dialTo(at string) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, at)
	}
}
