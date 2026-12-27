package tlsx

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"testing"
	"time"

	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// made is a certificate with its key.
type made struct {
	*x509.Certificate
	key *ecdsa.PrivateKey
}

// issue makes a certificate that is valid from and to that many days from now;
// by nil: signed by itself.
func issue(t *testing.T, by *made, ca bool, name string, from, to int, change func(*x509.Certificate)) *made {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	c := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: name}, BasicConstraintsValid: true, IsCA: ca,
		NotBefore: time.Now().AddDate(0, 0, from), NotAfter: time.Now().AddDate(0, 0, to), KeyUsage: x509.KeyUsageDigitalSignature}
	if ca {
		c.KeyUsage = x509.KeyUsageCertSign
	} else {
		c.DNSNames, c.ExtKeyUsage = []string{name}, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	}
	if change != nil {
		change(c)
	}
	parent, signer := c, key
	if by != nil {
		parent, signer = by.Certificate, by.key
	}
	der, err := x509.CreateCertificate(rand.Reader, c, parent, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &made{cert, key}
}

// The reason a Mac gives for a certificate it refuses is the one the other
// systems give, except where only a Mac refuses it, and it is always a reason of
// the certificate.
func TestRefusal(t *testing.T) {
	const name = "test.example.com"
	root := issue(t, nil, true, "Some Unknown Root", -1, 3000, nil)
	inter := issue(t, root, true, "Some Intermediate", -1, 1000, nil)
	oldInter := issue(t, root, true, "Old Intermediate", -900, -3, nil)
	leaf := func(by *made, name string, from, to int) *made { return issue(t, by, false, name, from, to, nil) }
	noSAN := issue(t, nil, false, name, -1, 80, func(c *x509.Certificate) { c.DNSNames = nil })
	noUse := issue(t, nil, false, name, -1, 80, func(c *x509.Certificate) { c.ExtKeyUsage = nil })
	for _, c := range []struct {
		what  string
		chain []*made
		want  string
	}{
		{"its own issuer", []*made{leaf(nil, name, -1, 80)}, proto.VerifyUnknownAuthority},
		{"its own issuer, ten years", []*made{leaf(nil, name, -1, 3650)}, proto.VerifyUnknownAuthority},
		{"its own issuer, no names", []*made{noSAN}, proto.VerifyNameMismatch},
		{"its own issuer, not for servers", []*made{noUse}, proto.VerifyUnknownAuthority},
		{"its own issuer, expired", []*made{leaf(nil, name, -90, -1)}, proto.VerifyExpired},
		{"its own issuer, not yet valid", []*made{leaf(nil, name, 5, 80)}, proto.VerifyExpired},
		{"its own issuer, another name", []*made{leaf(nil, "other.example.com", -1, 80)}, proto.VerifyNameMismatch},
		{"unknown root", []*made{leaf(inter, name, -1, 80), inter, root}, proto.VerifyUnknownAuthority},
		{"unknown root, not sent", []*made{leaf(inter, name, -1, 80), inter}, proto.VerifyUnknownAuthority},
		{"issuer not sent", []*made{leaf(inter, name, -1, 80)}, proto.VerifyUnknownAuthority},
		{"unknown root, expired", []*made{leaf(inter, name, -90, -1), inter, root}, proto.VerifyExpired},
		{"unknown root, issuer expired", []*made{leaf(oldInter, name, -1, 80), oldInter, root}, proto.VerifyExpired},
		{"unknown root, another name", []*made{leaf(inter, "other.example.com", -1, 80), inter, root}, proto.VerifyNameMismatch},
		// The system does not say here whether it would trust the root.
		{"unknown root, ten years", []*made{leaf(inter, name, -1, 3650), inter, root}, proto.VerifyInvalid},
		{"unknown root, ten years, an expired issuer besides", []*made{leaf(inter, name, -1, 3650), inter, root, oldInter}, proto.VerifyInvalid},
	} {
		cs := tls.ConnectionState{Version: tls.VersionTLS13}
		pool := x509.NewCertPool()
		for i, m := range c.chain {
			cs.PeerCertificates = append(cs.PeerCertificates, m.Certificate)
			if i > 0 {
				pool.AddCert(m.Certificate)
			}
		}
		if _, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{DNSName: name, Intermediates: pool}); err == nil {
			t.Fatalf("%s: the system trusts it", c.what)
		}
		err := Verify(cs, name, nil)
		if got := VerifyError(err); got != c.want {
			t.Errorf("%s: %q (%v), want %q", c.what, got, err, c.want)
		}
		if st, code, reason := core.Explain(context.Background(), err, proto.CodeInternal); st != proto.StatusFailed || code != proto.CodeTLSFailed || reason != proto.ReasonTLSCertInvalid {
			t.Errorf("%s: a test ends %s, %s, %q", c.what, st, code, reason)
		}
	}
}

// Whatever the system's error and the certificate are, a refused certificate
// stays refused; and Verify asks for a reason only after the system refused one.
func TestRefusalNeverTrusts(t *testing.T) {
	const name = "test.example.com"
	root := issue(t, nil, true, "Some Unknown Root", -1, 3000, nil)
	pool := x509.NewCertPool()
	pool.AddCert(root.Certificate)
	for _, days := range []int{80, 3650} {
		for _, by := range []*made{nil, root} {
			c := issue(t, by, false, name, -1, days, nil).Certificate
			for _, err := range []error{errors.New("x509: any text"), x509.UnknownAuthorityError{Cert: c}, x509.HostnameError{Certificate: c, Host: name},
				x509.CertificateInvalidError{Cert: c, Reason: x509.Expired}, x509.CertificateInvalidError{Cert: c, Reason: x509.IncompatibleUsage}} {
				for _, certs := range [][]*x509.Certificate{{c}, {c, root.Certificate}} {
					if refusal(err, certs, name, pool) == nil {
						t.Errorf("%d days, %v: trusted", days, err)
					}
				}
			}
		}
	}
}
