// Package libsystem calls the few functions of macOS's libSystem that neither
// the standard library nor golang.org/x/sys offers. The builds have no cgo; the
// calls go through the trampolines of libsystem_darwin.s, as x/sys makes its own.
package libsystem

import (
	"sync"
	"syscall"
	"unsafe"
)

//go:linkname syscall_syscallX syscall.syscall6X
func syscall_syscallX(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno)

// A program does not start when a function it imports is gone. So only functions
// of the public headers are imported; others are looked up (lookup).

//go:cgo_import_dynamic libc_dlsym dlsym "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_malloc_size malloc_size "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_ntp_adjtime ntp_adjtime "/usr/lib/libSystem.B.dylib"

var (
	dlsym      uintptr
	mallocSize uintptr
	ntpAdjtime uintptr
)

// lookup returns the address of a function of the libraries every program has,
// 0 when this macOS has none of that name.
func lookup(name string) uintptr {
	b := append([]byte(name), 0)
	const rtldDefault = ^uintptr(1) // RTLD_DEFAULT, (void *)-2
	p, _, _ := syscall_syscallX(dlsym, rtldDefault, uintptr(unsafe.Pointer(&b[0])), 0, 0, 0, 0)
	return p
}

// dnsFunctions are dns_configuration_copy and dns_configuration_free, both 0
// when either is missing.
var dnsFunctions = sync.OnceValues(func() (get, free uintptr) {
	get, free = lookup("dns_configuration_copy"), lookup("dns_configuration_free")
	if get == 0 || free == 0 {
		return 0, 0
	}
	return get, free
})

// maxDNSConfig bounds the copy DNSConfiguration makes: the system itself keeps
// its answer below 1 MiB.
const maxDNSConfig = 4 << 20

// DNSConfiguration returns the DNS configuration the system resolves names with
// (what "scutil --dns" shows), as the bytes of the one block of memory
// dns_configuration_copy returns, and the address the block had: the pointers in
// it point into the block. ok is false when the system gives none.
//
// The function is not in the public headers: a later macOS may lack it (ok is
// false then) or lay the block out differently. Only bytes of the block are read
// here, whatever they say: how long it is comes from the allocator. The layout is
// the reader's to check.
func DNSConfiguration() (b []byte, base uint64, ok bool) {
	get, free := dnsFunctions()
	if get == 0 {
		return nil, 0, false
	}
	p, _, _ := syscall_syscallX(get, 0, 0, 0, 0, 0, 0)
	if p == 0 {
		return nil, 0, false
	}
	n, _, _ := syscall_syscallX(mallocSize, p, 0, 0, 0, 0, 0)
	if n > 0 && n <= maxDNSConfig {
		b = make([]byte, n)
		// p is an address outside Go's memory: go vet has nothing to say about
		// a pointer read through its own variable.
		copy(b, unsafe.Slice(*(**byte)(unsafe.Pointer(&p)), n))
	}
	_, _, _ = syscall_syscallX(free, p, 0, 0, 0, 0, 0)
	return b, uint64(p), b != nil
}

// Timex is struct timex of <sys/timex.h>.
type Timex struct {
	Modes     uint32
	_         [4]byte
	Offset    int64
	Freq      int64
	MaxError  int64 // microseconds
	EstError  int64
	Status    int32
	_         [4]byte
	Constant  int64
	Precision int64
	Tolerance int64
	PPSFreq   int64
	Jitter    int64
	Shift     int32
	_         [4]byte
	Stabil    int64
	JitCnt    int64
	CalCnt    int64
	ErrCnt    int64
	StbCnt    int64
}

// NTPAdjtime reads the state of the kernel's clock (ntp_adjtime with no mode
// set, which changes nothing and needs no rights) and returns it with the
// call's answer (TIME_OK, TIME_ERROR, ...).
func NTPAdjtime() (state int, tx Timex, err error) {
	return ntpAdjtimeInto(unsafe.Pointer(&tx), &tx)
}

// ntpAdjtimeInto has the kernel write to at; tests give it an address that is none.
func ntpAdjtimeInto(at unsafe.Pointer, tx *Timex) (int, Timex, error) {
	r, _, errno := syscall_syscallX(ntpAdjtime, uintptr(at), 0, 0, 0, 0, 0)
	if int32(r) == -1 {
		return 0, Timex{}, errno
	}
	return int(int32(r)), *tx, nil
}
