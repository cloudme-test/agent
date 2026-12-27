package egress

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/sys/unix"
)

// The tests here play a VPN for the whole computer: an interface that takes
// every public address, and a name server that gives made-up addresses, as proxy
// programs do. Nothing comes back from the tunnel, so whatever works did not go
// through it, and it writes down each packet it is given. They change the
// machine's network and need the Internet, root and CMT_TEST_TUNNEL=1: a virtual
// machine.

const (
	vpnResolver = "10.213.0.53"
	fakeAddr    = "198.18.0.7"
	quad8       = "8.8.8.8"
	quad9       = "9.9.9.9"
	web         = "1.1.1.1"
	vpnWeb      = "203.0.113.80" // answers through the tunnel only
)

// How VPN programs take every address: in parts that leave 0.0.0.0/8 out
// (sing-box, mihomo), which is also what the system makes room for by itself with
// its own VPNs, or from 0.0.0.0 on (OpenVPN, wg-quick).
var (
	inParts  = []string{"1.0.0.0/8", "2.0.0.0/7", "4.0.0.0/6", "8.0.0.0/5", "16.0.0.0/4", "32.0.0.0/3", "64.0.0.0/2", "128.0.0.0/1"}
	inHalves = []string{"0.0.0.0/1", "128.0.0.0/1"}
)

type vpnTunnel struct {
	t    *testing.T
	name string
	f    *os.File
	once sync.Once

	mu   sync.Mutex
	seen map[string]int // packets by destination
}

func run(t *testing.T, stdin string, args ...string) {
	t.Helper()
	c := exec.Command(args[0], args[1:]...)
	c.Stdin = strings.NewReader(stdin)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v %s", strings.Join(args, " "), err, out)
	}
}

func needGuest(t *testing.T) {
	t.Helper()
	if os.Getenv("CMT_TEST_TUNNEL") != "1" || os.Geteuid() != 0 {
		t.Skip("needs root and CMT_TEST_TUNNEL=1: it changes the machine's network")
	}
}

func vpnUp(t *testing.T, routes []string) *vpnTunnel {
	t.Helper()
	const sysprotoControl, utunOptIfname = 2, 2
	fd, err := unix.Socket(unix.AF_SYSTEM, unix.SOCK_DGRAM, sysprotoControl)
	if err != nil {
		t.Fatal(err)
	}
	info := &unix.CtlInfo{}
	copy(info.Name[:], "com.apple.net.utun_control")
	if err := unix.IoctlCtlInfo(fd, info); err != nil {
		t.Fatal(err)
	}
	if err := unix.Connect(fd, &unix.SockaddrCtl{ID: info.Id}); err != nil {
		t.Fatal(err)
	}
	name, err := unix.GetsockoptString(fd, sysprotoControl, utunOptIfname)
	if err != nil {
		t.Fatal(err)
	}
	_ = unix.SetNonblock(fd, true)
	v := &vpnTunnel{t: t, name: name, f: os.NewFile(uintptr(fd), name), seen: map[string]int{}}
	t.Cleanup(v.down)
	run(t, "", "/sbin/ifconfig", name, "inet", "10.213.0.2", "10.213.0.1", "netmask", "255.255.255.255", "up")
	for _, n := range append(slices.Clone(routes), vpnResolver+"/32") {
		run(t, "", "/sbin/route", "-n", "add", "-net", n, "10.213.0.1")
	}
	run(t, `d.init
d.add ServerAddresses * `+vpnResolver+`
d.add SupplementalMatchDomains * ""
set State:/Network/Service/cmt-test/DNS
quit
`, "/usr/sbin/scutil")
	go v.play()
	time.Sleep(2 * time.Second)
	return v
}

func (v *vpnTunnel) down() {
	v.once.Do(func() {
		v.f.Close() // the interface and its routes go with it
		run(v.t, "remove State:/Network/Service/cmt-test/DNS\nquit\n", "/usr/sbin/scutil")
		time.Sleep(time.Second)
	})
}

// play counts the packets, answers the questions to the VPN's name server and
// accepts connections to vpnWeb.
func (v *vpnTunnel) play() {
	for b := make([]byte, 4096); ; {
		n, err := v.f.Read(b)
		if err != nil {
			return
		}
		p := b[4:n]
		if len(p) < 28 || p[0]>>4 != 4 {
			continue
		}
		dst, _ := netip.AddrFromSlice(p[16:20])
		v.mu.Lock()
		v.seen[dst.String()]++
		v.mu.Unlock()
		l4 := int(p[0]&15) * 4
		if dst.String() == vpnWeb && p[9] == unix.IPPROTO_TCP && len(p) >= l4+20 && p[l4+13]&0x12 == 2 { // SYN
			s := make([]byte, 20)
			copy(s, []byte{p[l4+2], p[l4+3], p[l4], p[l4+1], 0, 0, 0, 1})
			binary.BigEndian.PutUint32(s[8:], binary.BigEndian.Uint32(p[l4+4:])+1)
			s[12], s[13], s[14] = 5<<4, 0x12, 0x40
			pseudo := append(append(slices.Clone(p[16:20]), p[12:16]...), 0, unix.IPPROTO_TCP, 0, 20)
			binary.BigEndian.PutUint16(s[16:], checksum(append(pseudo, s...)))
			v.send(p, unix.IPPROTO_TCP, s)
		}
		if dst.String() != vpnResolver || p[9] != unix.IPPROTO_UDP {
			continue
		}
		var q dns.Msg
		if q.Unpack(p[l4+8:]) != nil || len(q.Question) != 1 {
			continue
		}
		var a dns.Msg
		a.SetReply(&q)
		if q.Question[0].Qtype == dns.TypeA {
			a.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 1}, A: net.ParseIP(fakeAddr)}}
		}
		body, err := a.Pack()
		if err != nil {
			continue
		}
		u := []byte{p[l4+2], p[l4+3], p[l4], p[l4+1], 0, 0, 0, 0} // the ports the other way round, no checksum
		binary.BigEndian.PutUint16(u[4:], uint16(8+len(body)))
		v.send(p, unix.IPPROTO_UDP, append(u, body...))
	}
}

// send puts an answer to the packet p into the tunnel.
func (v *vpnTunnel) send(p []byte, proto byte, payload []byte) {
	h := append([]byte{0x45, 0, 0, 0, 0, 0, 0, 0, 64, proto, 0, 0}, p[16:20]...)
	h = append(h, p[12:16]...)
	binary.BigEndian.PutUint16(h[2:], uint16(20+len(payload)))
	binary.BigEndian.PutUint16(h[10:], checksum(h))
	_, _ = v.f.Write(append(append([]byte{0, 0, 0, unix.AF_INET}, h...), payload...))
}

func checksum(b []byte) uint16 {
	if len(b)%2 == 1 {
		b = append(b, 0)
	}
	var s uint32
	for i := 0; i < len(b); i += 2 {
		s += uint32(binary.BigEndian.Uint16(b[i:]))
	}
	for s>>16 != 0 {
		s = s&0xffff + s>>16
	}
	return ^uint16(s)
}

// packets is how many packets to the addresses came into the tunnel.
func (v *vpnTunnel) packets(to ...string) (n int) {
	time.Sleep(200 * time.Millisecond)
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, a := range to {
		n += v.seen[a]
	}
	return n
}

func query(name string) *dns.Msg { return new(dns.Msg).SetQuestion(name, dns.TypeA) }

var icmpSeq atomic.Int32

// everyWay uses each kind of socket the package gives, and says what failed.
func everyWay(l Line) (failed []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	note := func(what string, err error) {
		if err != nil {
			failed = append(failed, what+": "+err.Error())
		}
	}
	tcp := Dialer(nil)
	tcp.Timeout = 4 * time.Second
	c, err := tcp.DialContext(ctx, "tcp", web+":443")
	note("TCP", err)
	if err == nil {
		if a := c.LocalAddr().(*net.TCPAddr).AddrPort().Addr().Unmap(); !slices.Contains(l.Addrs, a) {
			failed = append(failed, fmt.Sprintf("TCP: from %v, not an address of %s", a, l.Name))
		}
		c.Close()
	}
	_, _, err = (&dns.Client{Net: "udp", Dialer: tcp, Timeout: 4 * time.Second}).ExchangeContext(ctx, query("example.com."), quad8+":53")
	note("UDP, connected", err)
	note("UDP, one socket for all (QUIC)", func() error {
		u, err := ListenUDP(ctx, "udp4")
		if err != nil {
			return err
		}
		defer u.Close()
		b, _ := query("example.com.").Pack()
		if _, err := u.WriteToUDP(b, &net.UDPAddr{IP: net.ParseIP(quad9), Port: 53}); err != nil {
			return err
		}
		_ = u.SetReadDeadline(time.Now().Add(4 * time.Second))
		_, _, err = u.ReadFromUDP(make([]byte, 1500))
		return err
	}())
	note("ICMP", func() error {
		fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM, unix.IPPROTO_ICMP)
		if err != nil {
			return err
		}
		defer unix.Close(fd)
		if err := Bind(fd, false); err != nil {
			return err
		}
		_ = unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Sec: 4})
		seq := int(icmpSeq.Add(1))
		b, _ := (&icmp.Message{Type: ipv4.ICMPTypeEcho, Body: &icmp.Echo{ID: 0xe9e5, Seq: seq, Data: []byte("egress")}}).Marshal(nil)
		if err := unix.Sendto(fd, b, 0, &unix.SockaddrInet4{Addr: netip.MustParseAddr(quad8).As4()}); err != nil {
			return err
		}
		// The socket gets the ICMP messages of every program: only the reply counts.
		for end := time.Now().Add(4 * time.Second); time.Now().Before(end); {
			b := make([]byte, 1500)
			n, from, err := unix.Recvfrom(fd, b, 0)
			if err != nil {
				return err
			}
			hdr := int(b[0]&15) * 4
			if sa, ok := from.(*unix.SockaddrInet4); !ok || netip.AddrFrom4(sa.Addr).String() != quad8 || n < hdr+8 {
				continue
			}
			m, err := icmp.ParseMessage(unix.IPPROTO_ICMP, b[hdr:n])
			if err != nil || m.Type != ipv4.ICMPTypeEchoReply {
				continue
			}
			if e, ok := m.Body.(*icmp.Echo); ok && e.ID == 0xe9e5 && e.Seq == seq {
				return nil
			}
		}
		return errors.New("no reply")
	}())
	as, err := Resolver().LookupNetIP(ctx, "ip4", "example.com.")
	note("lookup", err)
	if err == nil && (len(as) == 0 || as[0].String() == fakeAddr) {
		failed = append(failed, fmt.Sprintf("lookup: %v, the VPN's answer", as))
	}
	return failed
}

func useLine(t *testing.T) Line {
	t.Helper()
	if err := Use("1", nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { current.Store(nil) })
	l, err := Current()
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// TestNothingInTheTunnel: with a VPN for the whole computer on, every kind of
// socket gets out by the line, names get their true addresses, and not one of
// these packets is seen in the tunnel. Without the option all of it goes into it.
func TestNothingInTheTunnel(t *testing.T) {
	needGuest(t)
	v := vpnUp(t, inParts)
	// The test is worth something only if the tunnel does take what is not bound.
	if failed := everyWay(Line{}); len(failed) < 5 {
		t.Fatalf("without the option only this failed: %v", failed)
	}
	for _, a := range []string{web, quad8, quad9} {
		if v.packets(a) == 0 {
			t.Fatalf("nothing to %s came into the tunnel: it takes no traffic", a)
		}
	}
	if as, err := net.DefaultResolver.LookupNetIP(context.Background(), "ip4", "example.com."); err != nil || as[0].String() != fakeAddr {
		t.Fatalf("the system's lookup: %v, %v; want the VPN's %s", as, err, fakeAddr)
	}
	before := v.packets(web, quad8, quad9)
	l := useLine(t)
	t.Logf("line %s, resolver known: %v", l.Name, l.Resolver.IsValid())
	for range 3 {
		if failed := everyWay(l); len(failed) != 0 {
			t.Errorf("with the option: %s", strings.Join(failed, "; "))
		}
	}
	if n := v.packets(web, quad8, quad9) - before; n != 0 {
		t.Errorf("%d packets of bound sockets in the tunnel", n)
	}
	if blocked, err := Reach(context.Background(), web+":443", &tls.Config{}); blocked || err != nil {
		t.Errorf("Reach: blocked %v, %v", blocked, err)
	}
	// A route of the VPN for the very address, as a VPN for some networks sets one.
	for _, to := range []string{web + "/32", "1.1.1.0/24"} {
		run(t, "", "/sbin/route", "-q", "-n", "add", "-net", to, "-interface", v.name)
		if failed := everyWay(l); len(failed) != 0 {
			t.Errorf("with a route to %s by the VPN: %s", to, strings.Join(failed, "; "))
		}
		run(t, "", "/sbin/route", "-q", "-n", "delete", "-net", to, "-interface", v.name)
	}
	if n := v.packets(web, quad8, quad9) - before; n != 0 {
		t.Errorf("%d packets of bound sockets in the tunnel, with its own routes to them", n)
	}
}

// TestChangesInMidRun: a VPN that comes and goes does not touch a connection over
// the line; a line that goes ends in refusals, not in the tunnel; it is found
// again when it is back.
func TestChangesInMidRun(t *testing.T) {
	needGuest(t)
	l := useLine(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Watch(ctx)
	changed := Changed()
	tr := &http.Transport{DialContext: Dialer(nil).DialContext}
	dials := 0
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		dials++
		return Dialer(nil).DialContext(ctx, network, address)
	}
	cl := &http.Client{Transport: tr, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(when string) {
		t.Helper()
		r, err := cl.Get("http://" + web + "/")
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		r.Body.Close()
	}
	get("before")
	v := vpnUp(t, inParts)
	get("with the VPN on")
	if n := v.packets(web); n != 0 || dials != 1 {
		t.Errorf("the VPN came up: %d packets in the tunnel, %d connections; want the first one to go on", n, dials)
	}
	select {
	case <-changed:
		t.Error("the VPN counts as a change of the line")
	default:
	}

	run(t, "", "/sbin/ifconfig", l.Name, "down")
	up := func() { run(t, "", "/sbin/ifconfig", l.Name, "up") }
	defer up()
	select {
	case <-changed:
	case <-time.After(10 * time.Second):
		t.Error("the line is gone and nobody said so")
	}
	before := v.packets(web, quad8, quad9)
	start := time.Now()
	failed := everyWay(l)
	if len(failed) != 5 || !strings.Contains(failed[0], "no line of this computer's own") || time.Since(start) > 5*time.Second {
		t.Errorf("without a line, after %v: %v", time.Since(start), failed)
	}
	if n := v.packets(web, quad8, quad9) - before; n != 0 {
		t.Errorf("without a line %d packets went into the tunnel", n)
	}
	up()
	end := time.Now().Add(60 * time.Second)
	for {
		if _, err := Current(); err == nil {
			break
		} else if time.Now().After(end) {
			t.Fatalf("the line is up again and not found: %v", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if failed := everyWay(l); len(failed) != 0 {
		t.Errorf("after the line came back: %v", failed)
	}
	v.down()
	if failed := everyWay(l); len(failed) != 0 {
		t.Errorf("after the VPN went: %v", failed)
	}
}

// TestVPNOverTheLinesOwnWay: with routes from 0.0.0.0 on the kernel leaves a bound
// socket no way. That is said at once and with its reason, nothing goes into the
// tunnel, and the line is found again when the VPN is off.
func TestVPNOverTheLinesOwnWay(t *testing.T) {
	needGuest(t)
	l := useLine(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Watch(ctx)
	changed := Changed()
	v := vpnUp(t, inHalves)
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Error("the way is gone and nobody said so")
	}
	if _, err := Current(); !errors.Is(err, errCovered) || !strings.Contains(err.Error(), l.Name) {
		t.Errorf("Current: %v; want that %s has no way past the VPN", err, l.Name)
	}
	start := time.Now()
	failed := everyWay(l)
	if len(failed) != 5 || time.Since(start) > 5*time.Second {
		t.Errorf("after %v: %v; want five refusals at once", time.Since(start), failed)
	}
	if n := v.packets(web, quad8, quad9); n != 0 {
		t.Errorf("%d packets went into the tunnel", n)
	}
	v.down()
	Refresh()
	if failed := everyWay(l); len(failed) != 0 {
		t.Errorf("after the VPN went: %v", failed)
	}
}

// TestKillSwitch: a packet filter that lets out nothing but the VPN is a block on
// this computer, and is told from a server that is down. Nothing gets past it, and
// nothing goes into the tunnel instead.
func TestKillSwitch(t *testing.T) {
	needGuest(t)
	v := vpnUp(t, inParts)
	l := useLine(t)
	at := netip.MustParseAddrPort(web + ":443")
	run(t, "block drop out quick on "+l.Name+" inet from any to ! 192.168.64.0/24\n", "/sbin/pfctl", "-q", "-Ef", "-")
	off := func() {
		_ = exec.Command("/sbin/pfctl", "-q", "-d").Run()
		_ = exec.Command("/sbin/pfctl", "-q", "-f", "/etc/pf.conf").Run()
	}
	defer off()
	before := v.packets(web, quad8, quad9)
	d := Dialer(nil)
	d.Timeout = 4 * time.Second
	start := time.Now()
	_, err := d.Dial("tcp", at.String())
	took := time.Since(start)
	if err == nil {
		t.Fatal("a connection past the filter")
	}
	t.Logf("TCP behind the filter fails after %v: %v", took.Round(time.Millisecond), err)
	for _, f := range everyWay(l) {
		t.Log(f)
	}
	if n := v.packets(web, quad8, quad9) - before; n != 0 {
		t.Errorf("%d packets went into the tunnel instead", n)
	}
	ctx := context.Background()
	// The tunnel's other end only accepts the connection, as sing-box does for every
	// address: that is no answer of our service.
	if blocked, err := Reach(ctx, vpnWeb+":443", &tls.Config{}); blocked || err == nil {
		t.Errorf("the VPN accepts and nobody answers: blocked %v, %v; want just an error", blocked, err)
	}
	if blocked, err := Reach(ctx, at.String(), &tls.Config{}); blocked || err == nil {
		t.Errorf("neither way gets there: blocked %v, %v; want just an error", blocked, err)
	}
	var none *NoLineError
	if errors.As(err, &none) {
		t.Errorf("the line is there, only blocked: %v", err)
	}
	off()
	if failed := everyWay(l); len(failed) != 0 {
		t.Errorf("after the filter went: %v", failed)
	}
}
