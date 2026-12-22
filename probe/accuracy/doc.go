// Package accuracy holds the timing-accuracy tests: local HTTP/TLS/DNS/TCP
// servers and a chain of routers with a known delay added by tc netem; every
// measured phase must be within max(2 ms, 5 %) of the added delay. The tests
// are built only with -tags netlab and run only in a privileged container
// started for them (CMT_NETLAB=1, see internal/netlab).
package accuracy
