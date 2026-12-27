package egress

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/net/route"
	"golang.org/x/sys/unix"

	"go.cloud.me/test-agent/internal/libsystem"
	"go.cloud.me/test-agent/internal/macdns"
)

const supported = true

// bindTo makes the kernel send by the interface index only, and by its own
// default route: a socket so bound does not see a VPN's routes. Any account may
// do it. An interface without a way to the destination is an error
// (ENETUNREACH, EHOSTUNREACH), never another way.
func bindTo(fd int, v6 bool, index int) error {
	if v6 {
		return os.NewSyscallError("setsockopt", unix.SetsockoptInt(fd, unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF, index))
	}
	return os.NewSyscallError("setsockopt", unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_BOUND_IF, index))
}

// findLine reads the interfaces, the default routes and the resolvers.
func findLine(want string) (Line, error) {
	ifs, err := interfaces()
	if err != nil {
		return Line{}, err
	}
	var resolvers []macdns.Scoped
	if b, base, ok := libsystem.DNSConfiguration(); ok {
		if resolvers, err = macdns.ScopedResolvers(b, base, zone); err != nil {
			return Line{}, err
		}
	}
	return choose(want, ifs, resolvers, wayOut)
}

// wayOut asks the kernel for a route to a public address of each family from a
// socket bound to the interface. Connecting a UDP socket sends nothing.
func wayOut(index int) (v4, v6 bool) {
	try := func(af int, to unix.Sockaddr) bool {
		fd, err := unix.Socket(af, unix.SOCK_DGRAM, 0)
		if err != nil {
			return false
		}
		defer unix.Close(fd)
		return bindTo(fd, af == unix.AF_INET6, index) == nil && unix.Connect(fd, to) == nil
	}
	// a.root-servers.net, as the capabilities are asked for (probe/caps)
	return try(unix.AF_INET, &unix.SockaddrInet4{Port: 53, Addr: netip.MustParseAddr("198.41.0.4").As4()}),
		try(unix.AF_INET6, &unix.SockaddrInet6{Port: 53, Addr: netip.MustParseAddr("2001:503:ba3e::2:30").As16()})
}

func zone(index uint32) string {
	if ifi, err := net.InterfaceByIndex(int(index)); err == nil {
		return ifi.Name
	}
	return strconv.FormatUint(uint64(index), 10)
}

func interfaces() ([]iface, error) {
	ether, err := etherInterfaces()
	if err != nil {
		return nil, err
	}
	defaults := map[int]*iface{}
	for _, af := range []int{syscall.AF_INET, syscall.AF_INET6} {
		if err := defaultRoutes(af, defaults); err != nil {
			return nil, err
		}
	}
	list, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("egress: list interfaces: %w", err)
	}
	var out []iface
	for _, ifc := range list {
		i := iface{name: ifc.Name, index: ifc.Index, up: ifc.Flags&net.FlagUp != 0, ether: ether[ifc.Index]}
		if d := defaults[ifc.Index]; d != nil {
			i.default4, i.default6 = d.default4, d.default6
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue // it went away meanwhile
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(n.IP); ok {
					i.addrs = append(i.addrs, ip)
				}
			}
		}
		out = append(out, i)
	}
	return out, nil
}

// etherInterfaces are the indexes of the interfaces of the type Ethernet, which
// Wi-Fi has as well.
func etherInterfaces() (map[int]bool, error) {
	b, err := route.FetchRIB(syscall.AF_UNSPEC, route.RIBTypeInterface, 0)
	if err != nil {
		return nil, fmt.Errorf("egress: read the interfaces: %w", err)
	}
	msgs, err := route.ParseRIB(route.RIBTypeInterface, b)
	if err != nil {
		return nil, fmt.Errorf("egress: parse the interfaces: %w", err)
	}
	out := map[int]bool{}
	for _, m := range msgs {
		im, ok := m.(*route.InterfaceMessage)
		if !ok {
			continue
		}
		for _, s := range im.Sys() {
			if x, ok := s.(*route.InterfaceMetrics); ok && x.Type == unix.IFT_ETHER {
				out[im.Index] = true
			}
		}
	}
	return out, nil
}

// defaultRoutes marks the interfaces a default route of the family af goes out
// by. With a VPN on, the one of the line is still there, for sockets bound to its
// interface.
func defaultRoutes(af int, out map[int]*iface) error {
	b, err := route.FetchRIB(af, route.RIBTypeRoute, 0)
	if err != nil {
		return fmt.Errorf("egress: read the routes: %w", err)
	}
	msgs, err := route.ParseRIB(route.RIBTypeRoute, b)
	if err != nil {
		return fmt.Errorf("egress: parse the routes: %w", err)
	}
	for _, m := range msgs {
		rm, ok := m.(*route.RouteMessage)
		if !ok || len(rm.Addrs) <= syscall.RTAX_NETMASK || rm.Flags&syscall.RTF_UP == 0 ||
			rm.Flags&(syscall.RTF_REJECT|syscall.RTF_BLACKHOLE|syscall.RTF_HOST) != 0 {
			continue
		}
		if !zero(rm.Addrs[syscall.RTAX_DST]) || rm.Addrs[syscall.RTAX_NETMASK] != nil && !zero(rm.Addrs[syscall.RTAX_NETMASK]) {
			continue
		}
		if out[rm.Index] == nil {
			out[rm.Index] = &iface{}
		}
		if af == syscall.AF_INET {
			out[rm.Index].default4 = true
		} else {
			out[rm.Index].default6 = true
		}
	}
	return nil
}

func zero(a route.Addr) bool {
	switch a := a.(type) {
	case *route.Inet4Addr:
		return a.IP == [4]byte{}
	case *route.Inet6Addr:
		return a.IP == [16]byte{}
	}
	return false
}

const (
	settle    = 300 * time.Millisecond // changes come in bursts
	lookEvery = 30 * time.Second       // should the system not tell of one
)

// addressChanges counts the addresses the Mac's Ethernet and Wi-Fi interfaces got or
// lost since the program started.
var addressChanges atomic.Uint32

// NetworkID is another text when the Mac may be in another network: one of the same
// kind, with the same addresses even, gives it its address anew. Nothing of the
// network is in it.
func NetworkID() string {
	id := strconv.FormatUint(uint64(addressChanges.Load()), 10)
	if l, err := Current(); err == nil {
		id += " " + l.Name
	}
	return id
}

// addressChange reports whether a message of the route socket says that an Ethernet
// or Wi-Fi interface got or lost an address (struct ifa_msghdr: the type is its
// fourth byte, the interface's index at 12).
func addressChange(b []byte, name func(index uint32) string) bool {
	if len(b) < 14 || b[3] != unix.RTM_NEWADDR && b[3] != unix.RTM_DELADDR {
		return false
	}
	return strings.HasPrefix(name(uint32(binary.LittleEndian.Uint16(b[12:]))), "en")
}

// Watch follows the network until ctx ends: the system tells every program that asks
// when an interface, an address or a route changes. It keeps NetworkID, and with the
// option on the line, up to date.
func Watch(ctx context.Context) {
	news := make(chan struct{}, 1)
	if fd, err := unix.Socket(unix.AF_ROUTE, unix.SOCK_RAW, 0); err == nil {
		unix.CloseOnExec(fd)
		_ = unix.SetNonblock(fd, true)
		f := os.NewFile(uintptr(fd), "route socket")
		defer f.Close()
		go func() {
			for b := make([]byte, 4096); ; {
				n, err := f.Read(b)
				if err != nil {
					return // closed; lookEvery is left
				}
				if addressChange(b[:n], zone) {
					addressChanges.Add(1)
				}
				select {
				case news <- struct{}{}:
				default:
				}
			}
		}()
	}
	if !On() {
		<-ctx.Done()
		return
	}
	t := time.NewTicker(lookEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-news:
			select {
			case <-ctx.Done():
				return
			case <-time.After(settle):
			}
			select {
			case <-news:
			default:
			}
		}
		Refresh()
	}
}
