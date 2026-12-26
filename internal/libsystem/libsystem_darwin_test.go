package libsystem

import "testing"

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
