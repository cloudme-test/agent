//go:build linux || darwin

package dnsprobe

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/miekg/dns"

	"go.cloud.me/test-agent/probe/rxstamp"
	"go.cloud.me/test-agent/proto"
)

// A UDP answer's time ends at the kernel's receive stamp (rx_clock
// kernel); an answer over TCP keeps the read time (rx_clock user).
func TestQueryRxClock(t *testing.T) {
	defer rxstamp.Hold()() // as every query does; kept, so the check below does not depend on warm's limit
	srv := startDNS(t, "127.0.0.1:0", answerWith(t, map[string]string{"A": "93.184.215.14"}))
	for transport, want := range map[string]string{"udp": proto.RxClockKernel, "tcp": proto.RxClockUser} {
		res, err := Query(context.Background(), env(t, loAddr), proto.DNSParams{Name: "example.com", Type: "A",
			Resolver: srv.addr.String(), Transport: transport})
		if err != nil {
			t.Fatalf("%s: %v", transport, err)
		}
		if res.RxClock != want || res.TimeMs <= 0 || res.TimeMs > 1000 || len(res.Answers) != 1 {
			t.Fatalf("%s: %+v", transport, res)
		}
		valid(t, "result-dns.json", res)
	}
}

// A datagram with another ID read before the answer does not end the RTT:
// the stamp kept is the answer's, 50 ms later.
func TestQueryStampIsTheAnswers(t *testing.T) {
	pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	answer := rr(t, "example.com. 60 IN A 198.51.100.8")
	go func() {
		buf := make([]byte, 1500)
		n, from, err := pc.ReadFromUDP(buf)
		if err != nil {
			return
		}
		q := new(dns.Msg)
		if q.Unpack(buf[:n]) != nil {
			return
		}
		m := new(dns.Msg)
		m.SetReply(q)
		m.Answer = append(m.Answer, answer)
		wrong := m.Copy()
		wrong.Id = q.Id + 1
		b, _ := wrong.Pack()
		_, _ = pc.WriteToUDP(b, from)
		time.Sleep(50 * time.Millisecond)
		b, _ = m.Pack()
		_, _ = pc.WriteToUDP(b, from)
	}()
	res, err := Query(context.Background(), env(t, loAddr), proto.DNSParams{Name: "example.com", Type: "A",
		Resolver: pc.LocalAddr().String(), Transport: "udp"})
	if err != nil || res.RxClock != proto.RxClockKernel || res.TimeMs < 45 || len(res.Answers) != 1 {
		t.Fatalf("%+v, %v", res, err)
	}
}

// stampConn without a usable stamp: the RTT runs from the write to the end
// of the read (the same interval as with a stamp), labelled user; no write,
// no read, or an arrival before the write give no RTT of its own.
func TestStampConnFallbacks(t *testing.T) {
	rx, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer rx.Close()
	conn, err := net.DialUDP("udp4", nil, rx.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	raw, err := conn.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	sc := &stampConn{oob: make([]byte, rxstamp.OOBSize), UDPConn: conn, rc: raw} // stamps refused: none asked for
	if _, _, ok := sc.rtt(); ok {
		t.Fatal("an RTT before any write")
	}
	if _, err := sc.Write([]byte("q")); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := sc.rtt(); ok {
		t.Fatal("an RTT before any read")
	}
	buf := make([]byte, 16)
	_, from, err := rx.ReadFromUDP(buf)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := rx.WriteToUDP([]byte("a"), from); err != nil {
		t.Fatal(err)
	}
	_ = sc.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := sc.Read(buf); err != nil {
		t.Fatal(err)
	}
	rtt, kernel, ok := sc.rtt()
	if !ok || kernel || rtt < 5*time.Millisecond || rtt > time.Second {
		t.Fatalf("no stamps: %v kernel %v ok %v", rtt, kernel, ok)
	}
	sc.at = sc.sent.Add(-time.Millisecond)
	if _, _, ok := sc.rtt(); ok {
		t.Fatal("an arrival before the write gave an RTT")
	}
	// A read that runs out keeps nothing of its own.
	sc.Write([]byte("q2"))
	_ = sc.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	if _, err := sc.Read(buf); err == nil {
		t.Fatal("a read with nothing to read returned")
	}
	if _, _, ok := sc.rtt(); ok {
		t.Fatal("an RTT without an answer")
	}
}
