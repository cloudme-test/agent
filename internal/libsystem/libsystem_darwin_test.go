package libsystem

import (
	"syscall"
	"testing"
	"unsafe"
)

// A function that is gone is no address, and no crash.
func TestLookup(t *testing.T) {
	if lookup("malloc_size") == 0 {
		t.Error("a function every program has was not found")
	}
	if p := lookup("cloudme_test_no_such_function"); p != 0 {
		t.Errorf("an unknown function has the address %#x", p)
	}
	if get, free := dnsFunctions(); get == 0 || free == 0 {
		t.Errorf("dns_configuration_copy %#x, dns_configuration_free %#x", get, free)
	}
}

// Many answers in a row are taken and given back.
func TestDNSConfiguration(t *testing.T) {
	for range 2000 {
		b, base, ok := DNSConfiguration()
		if !ok || base == 0 || len(b) < 12 {
			t.Fatalf("%d bytes at %#x, %v", len(b), base, ok)
		}
	}
}

func TestNTPAdjtime(t *testing.T) {
	if state, tx, err := NTPAdjtime(); err != nil || state < 0 || state > 5 || tx.Modes != 0 || tx.Tolerance == 0 {
		t.Errorf("%d, %+v, %v", state, tx, err)
	}
}

// A refusal has its reason: the number, not "errno 0". The text begins with the mode
// 0, which asks for nothing that needs rights.
func TestNTPAdjtimeRefused(t *testing.T) {
	const text = "\x00\x00\x00\x00 read-only memory of this program, which the kernel cannot write to, and long enough for a struct timex of any system, with some more to spare."
	var tx Timex
	if _, _, err := ntpAdjtimeInto(unsafe.Pointer(unsafe.StringData(text)), &tx); err != syscall.EFAULT {
		t.Errorf("%v (%[1]T), want %v", err, syscall.EFAULT)
	}
}
