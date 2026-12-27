package libsystem

import (
	"sync"
	"unsafe"
)

// securityFunctions are the functions of the Security and CoreFoundation
// frameworks TrustCode calls, all of the public headers. crypto/x509 loads both
// frameworks; ok is false when one of the functions is missing.
var securityFunctions = sync.OnceValues(func() (f struct {
	dataCreate, stringCreate, arrayCreate, arrayAppend, release, errorCode, arrayCallBacks uintptr
	certCreate, policyCreate, trustCreate, trustEvaluate                                   uintptr
}, ok bool) {
	for name, at := range map[string]*uintptr{
		"CFDataCreate": &f.dataCreate, "CFStringCreateWithBytes": &f.stringCreate, "CFArrayCreateMutable": &f.arrayCreate,
		"CFArrayAppendValue": &f.arrayAppend, "CFRelease": &f.release, "CFErrorGetCode": &f.errorCode,
		"kCFTypeArrayCallBacks": &f.arrayCallBacks, "SecCertificateCreateWithData": &f.certCreate, "SecPolicyCreateSSL": &f.policyCreate,
		"SecTrustCreateWithCertificates": &f.trustCreate, "SecTrustEvaluateWithError": &f.trustEvaluate,
	} {
		if *at = lookup(name); *at == 0 {
			return f, false
		}
	}
	return f, true
})

// TrustCode asks the system whether it trusts certs (DER, the server's own
// first) for a server of this name, as crypto/x509 does, and returns the number
// of the system's error (OSStatus), 0 for trust. crypto/x509 gives only the
// error's text, which is in the language of the computer. ok is false when the
// system could not be asked.
func TrustCode(certs [][]byte, name string) (code int, ok bool) {
	f, ok := securityFunctions()
	if !ok || len(certs) == 0 || name == "" {
		return 0, false
	}
	var owned []uintptr
	own := func(ref uintptr) uintptr {
		if ref != 0 {
			owned = append(owned, ref)
		}
		return ref
	}
	defer func() {
		for _, ref := range owned {
			_, _, _ = syscall_syscallX(f.release, ref, 0, 0, 0, 0, 0)
		}
	}()

	r, _, _ := syscall_syscallX(f.arrayCreate, 0, 0, f.arrayCallBacks, 0, 0, 0)
	list := own(r)
	if list == 0 {
		return 0, false
	}
	for _, der := range certs {
		if len(der) == 0 {
			return 0, false
		}
		r, _, _ = syscall_syscallX(f.dataCreate, 0, uintptr(unsafe.Pointer(&der[0])), uintptr(len(der)), 0, 0, 0)
		data := own(r)
		if data == 0 {
			return 0, false
		}
		r, _, _ = syscall_syscallX(f.certCreate, 0, data, 0, 0, 0, 0)
		cert := own(r)
		if cert == 0 {
			return 0, false
		}
		_, _, _ = syscall_syscallX(f.arrayAppend, list, cert, 0, 0, 0, 0) // the array keeps it too
	}
	const utf8 = 0x08000100 // kCFStringEncodingUTF8
	text := []byte(name)
	r, _, _ = syscall_syscallX(f.stringCreate, 0, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)), utf8, 0, 0)
	host := own(r)
	if host == 0 {
		return 0, false
	}
	r, _, _ = syscall_syscallX(f.policyCreate, 1, host, 0, 0, 0, 0) // 1: the policy for a server
	policy := own(r)
	if policy == 0 {
		return 0, false
	}
	var trust, failure uintptr
	status, _, _ := syscall_syscallX(f.trustCreate, list, policy, uintptr(unsafe.Pointer(&trust)), 0, 0, 0)
	if own(trust) == 0 || int32(status) != 0 {
		return 0, false
	}
	r, _, _ = syscall_syscallX(f.trustEvaluate, trust, uintptr(unsafe.Pointer(&failure)), 0, 0, 0, 0)
	if byte(r) != 0 {
		return 0, true
	}
	if own(failure) == 0 {
		return 0, false
	}
	r, _, _ = syscall_syscallX(f.errorCode, failure, 0, 0, 0, 0, 0)
	return int(r), r != 0
}
