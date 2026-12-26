//go:build linux || darwin

package traceprobe

import "syscall"

// prepareSYN sets the TTL (hop limit) of a TCP socket that is not connected
// yet and binds it to an ephemeral port, returning that port so the ICMP
// answer to the SYN can be matched before connect() sends it.
func prepareSYN(rc syscall.RawConn, v6 bool, ttl int) (int, error) {
	var port int
	var serr error
	err := rc.Control(func(fd uintptr) {
		s := int(fd)
		if v6 {
			serr = syscall.SetsockoptInt(s, syscall.IPPROTO_IPV6, syscall.IPV6_UNICAST_HOPS, ttl)
		} else {
			serr = syscall.SetsockoptInt(s, syscall.IPPROTO_IP, syscall.IP_TTL, ttl)
		}
		if serr != nil {
			return
		}
		var sa syscall.Sockaddr = &syscall.SockaddrInet4{}
		if v6 {
			sa = &syscall.SockaddrInet6{}
		}
		if serr = syscall.Bind(s, sa); serr != nil {
			return
		}
		var got syscall.Sockaddr
		if got, serr = syscall.Getsockname(s); serr != nil {
			return
		}
		switch a := got.(type) {
		case *syscall.SockaddrInet4:
			port = a.Port
		case *syscall.SockaddrInet6:
			port = a.Port
		}
	})
	if err != nil {
		return 0, err
	}
	return port, serr
}
