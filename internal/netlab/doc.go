// Package netlab builds throw-away network setups for tests built with -tags
// netlab, which run in a privileged container started with CMT_NETLAB=1: extra
// delay on loopback ports with tc netem, and chains of routers in network
// namespaces. Linux only; never import it from non-test code.
//
// Every helper first takes an exclusive lock shared by all test processes in
// the container, so packages running in parallel never see each other's
// qdiscs or namespaces.
package netlab
