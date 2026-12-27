//go:build http3

package quicx

import (
	"errors"
	"net"
	"net/netip"
	"syscall"
	"testing"
	"time"

	"go.cloud.me/test-agent/netguard"
	"go.cloud.me/test-agent/netguard/netguardtest"
)

// TestPinnedConn: datagrams go only to the checked address, and the wrapper
// must not offer quic-go a way around WriteTo.
func TestPinnedConn(t *testing.T) {
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	sink, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	dst := netip.MustParseAddrPort(sink.LocalAddr().String())
	pc := &PinnedConn{PacketConn: udp, dst: dst}
	if _, err := pc.WriteTo([]byte("x"), net.UDPAddrFromAddrPort(dst)); err != nil {
		t.Fatalf("checked destination refused: %v", err)
	}
	// The 16-byte form of the same IPv4 address is the same destination.
	if _, err := pc.WriteTo([]byte("x"), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1).To16(), Port: int(dst.Port())}); err != nil {
		t.Fatalf("16-byte form of the checked destination refused: %v", err)
	}
	other := netip.AddrPortFrom(dst.Addr(), dst.Port()^1)
	if _, err := pc.WriteTo([]byte("x"), net.UDPAddrFromAddrPort(other)); !netguard.IsBlocked(err) {
		t.Fatalf("other port: %v, want blocked", err)
	}
	if _, err := pc.WriteTo([]byte("x"), &net.IPAddr{IP: net.IPv4(127, 0, 0, 1)}); !netguard.IsBlocked(err) {
		t.Fatalf("non-UDP address: %v, want blocked", err)
	}
	// Nothing that would let quic-go take its OOB path around WriteTo (a type
	// assertion on x, so a test that merely compiles cannot hide it).
	var x any = pc
	if _, ok := x.(interface {
		WriteMsgUDP(b, oob []byte, addr *net.UDPAddr) (n, oobn int, err error)
	}); ok {
		t.Fatal("PinnedConn must not expose WriteMsgUDP: quic-go would bypass WriteTo")
	}
	if _, ok := x.(interface {
		ReadMsgUDP(b, oob []byte) (n, oobn, flags int, addr *net.UDPAddr, err error)
	}); ok {
		t.Fatal("PinnedConn must not expose ReadMsgUDP")
	}
	if _, ok := x.(interface {
		SyscallConn() (syscall.RawConn, error)
	}); ok {
		t.Fatal("PinnedConn must not expose SyscallConn: quic-go would see an OOB-capable conn")
	}
	// Only the two buffer setters, delegating to the real socket.
	rb, ok1 := x.(interface{ SetReadBuffer(int) error })
	wb, ok2 := x.(interface{ SetWriteBuffer(int) error })
	if !ok1 || !ok2 {
		t.Fatalf("PinnedConn must offer SetReadBuffer (%v) and SetWriteBuffer (%v) for quic-go", ok1, ok2)
	}
	if err := rb.SetReadBuffer(1 << 20); err != nil {
		t.Errorf("SetReadBuffer: %v", err)
	}
	if err := wb.SetWriteBuffer(1 << 20); err != nil {
		t.Errorf("SetWriteBuffer: %v", err)
	}
	// The size and the error of the inner socket pass through unchanged.
	rec := &bufferConn{}
	delegating := &PinnedConn{PacketConn: rec, dst: dst}
	if err := delegating.SetReadBuffer(123); !errors.Is(err, errBuffer) || rec.read != 123 {
		t.Errorf("SetReadBuffer: err %v, inner saw %d; want errBuffer and 123", err, rec.read)
	}
	if err := delegating.SetWriteBuffer(456); !errors.Is(err, errBuffer) || rec.write != 456 {
		t.Errorf("SetWriteBuffer: err %v, inner saw %d; want errBuffer and 456", err, rec.write)
	}
	// An inner connection without the setters: an error, no panic.
	bare := &PinnedConn{PacketConn: bareConn{}, dst: dst}
	if bare.SetReadBuffer(1<<20) == nil || bare.SetWriteBuffer(1<<20) == nil {
		t.Error("a connection without buffer setters must give an error")
	}
}

// bareConn is a net.PacketConn with nothing else (nil: only the type counts).
type bareConn struct{ net.PacketConn }

var errBuffer = errors.New("buffer refused")

// bufferConn records the buffer sizes it is asked for.
type bufferConn struct {
	net.PacketConn
	read, write int
}

func (c *bufferConn) SetReadBuffer(n int) error  { c.read = n; return errBuffer }
func (c *bufferConn) SetWriteBuffer(n int) error { c.write = n; return errBuffer }

// TestPinnedConnRemembersRefusal: quic-go may report a failed write as
// its own error; the wrapper keeps the refusal so the probe can still return the
// *netguard.BlockedError (never swallowed).
func TestPinnedConnRemembersRefusal(t *testing.T) {
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	dst := netip.MustParseAddrPort("127.0.0.1:9")
	pc := &PinnedConn{PacketConn: udp, dst: dst}
	if pc.Refusal() != nil {
		t.Fatal("refusal before any write")
	}
	if _, err := pc.WriteTo([]byte("x"), nil); !netguard.IsBlocked(err) {
		t.Fatalf("nil address: %v, want blocked (and no panic)", err)
	}
	if _, err := pc.WriteTo([]byte("x"), net.UDPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.1:10"))); !netguard.IsBlocked(err) {
		t.Fatalf("other port: %v, want blocked", err)
	}
	if !netguard.IsBlocked(pc.Refusal()) {
		t.Fatalf("Refusal() = %v, want the first BlockedError", pc.Refusal())
	}
}

// TestPinnedConnAnswered: only a datagram from the checked address
// counts as the server's answer.
func TestPinnedConnAnswered(t *testing.T) {
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	stranger, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer stranger.Close()
	pc := &PinnedConn{PacketConn: udp, dst: netip.MustParseAddrPort(server.LocalAddr().String())}
	read := func(from *net.UDPConn) {
		t.Helper()
		if _, err := from.WriteTo([]byte("x"), udp.LocalAddr()); err != nil {
			t.Fatal(err)
		}
		_ = pc.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 16)
		if _, _, err := pc.ReadFrom(buf); err != nil {
			t.Fatal(err)
		}
	}
	read(stranger)
	if pc.Answered() {
		t.Fatal("a datagram from another address counted as the server's answer")
	}
	read(server)
	if !pc.Answered() {
		t.Fatal("the server's datagram did not count")
	}
}

// TestListenChecksTheGuard: Listen asks the guard about the destination
// before it opens a socket, and pins exactly that destination.
func TestListenChecksTheGuard(t *testing.T) {
	dst := netip.MustParseAddrPort("127.0.0.1:9")
	if _, err := Listen(netguardtest.Loopback(t), dst); !netguard.IsBlocked(err) {
		t.Fatalf("Listen with a guard that refuses loopback: %v, want blocked", err)
	}
	pc, err := Listen(netguardtest.Loopback(t, dst.Addr()), dst)
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if pc.dst != dst {
		t.Fatalf("pinned %v, want %v", pc.dst, dst)
	}
	if _, err := pc.WriteTo([]byte("x"), net.UDPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.1:10"))); !netguard.IsBlocked(err) {
		t.Fatalf("another port: %v, want blocked", err)
	}
}

// The socket is of the target's family. One for both is IPv4 only on a Mac whose
// owner has set net.inet6.ip6.v6only, and could not send to an IPv6 target.
func TestListenTakesTheTargetsFamily(t *testing.T) {
	allowAll := netguardtest.Allow(netguardtest.Loopback(t), netip.MustParseAddr("127.0.0.1"), netip.IPv6Loopback())
	for addr, v4 := range map[string]bool{"127.0.0.1": true, "::ffff:127.0.0.1": true, "::1": false} {
		dst := netip.AddrPortFrom(netip.MustParseAddr(addr), 443)
		c, err := Listen(allowAll, dst)
		if !v4 && err != nil {
			t.Logf("no IPv6 here: %v", err)
			continue
		}
		if err != nil {
			if dst.Addr().Is4In6() {
				continue // the guard refuses the form
			}
			t.Fatal(err)
		}
		local := netip.MustParseAddrPort(c.LocalAddr().String()).Addr()
		c.Close()
		if local.Is4() != v4 {
			t.Errorf("for %s a socket on %s", addr, local)
		}
	}
}
