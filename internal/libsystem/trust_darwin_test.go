package libsystem

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"runtime"
	"sync"
	"testing"
	"time"
)

func issue(t *testing.T, name string, days int, ca bool, parent *x509.Certificate, by *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(0, 0, days), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: ca}
	if ca {
		c.KeyUsage, c.ExtKeyUsage, c.DNSNames = x509.KeyUsageCertSign, nil, nil
	}
	if parent == nil {
		parent, by = c, key
	}
	der, err := x509.CreateCertificate(rand.Reader, c, parent, &key.PublicKey, by)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key
}

// The numbers tell apart what crypto/x509 gives only as a text in the language
// of the computer, and asking leaves nothing behind.
func TestTrustCode(t *testing.T) {
	const name = "test.example.com"
	root, rootKey := issue(t, "Some Unknown Root", 800, true, nil, nil)
	leaf, _ := issue(t, name, 80, false, root, rootKey)
	long, _ := issue(t, name, 3650, false, root, rootKey)
	for _, c := range []struct {
		what  string
		certs [][]byte
		want  int
		ok    bool
	}{
		{"an unknown root", [][]byte{leaf.Raw, root.Raw}, -67843, true},
		{"no issuer", [][]byte{leaf.Raw}, -25318, true},
		{"valid for ten years", [][]byte{long.Raw, root.Raw}, -67901, true},
		{"no certificate", nil, 0, false},
		{"an empty one", [][]byte{{}}, 0, false},
		{"none that reads", [][]byte{leaf.Raw[:20]}, 0, false},
	} {
		if code, ok := TrustCode(c.certs, name); code != c.want || ok != c.ok {
			t.Errorf("%s: %d, %v; want %d, %v", c.what, code, ok, c.want, c.ok)
		}
	}
	if _, ok := TrustCode([][]byte{leaf.Raw}, ""); ok {
		t.Error("asked without a name")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for i := range 50 {
				if code, ok := TrustCode([][]byte{leaf.Raw, root.Raw}, name); code != -67843 || !ok {
					t.Errorf("round %d: %d, %v", i, code, ok)
					return
				}
				if i%10 == 0 {
					runtime.GC()
				}
			}
		})
	}
	wg.Wait()
}
