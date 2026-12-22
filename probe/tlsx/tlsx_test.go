package tlsx

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/proto"
)

func state(t *testing.T, cert tls.Certificate) tls.ConnectionState {
	t.Helper()
	var chain []*x509.Certificate
	for _, der := range cert.Certificate {
		c, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		chain = append(chain, c)
	}
	return tls.ConnectionState{Version: tls.VersionTLS13, CipherSuite: tls.TLS_AES_128_GCM_SHA256, PeerCertificates: chain}
}

// TestVerifyAndClassify: names and IP literals are checked against the
// certificate, and every failure gets its proto.Verify* value.
func TestVerifyAndClassify(t *testing.T) {
	ca, other := testcert.NewCA(t), testcert.NewCA(t)
	good := state(t, ca.Leaf(t, time.Time{}, time.Time{}, "dns.test", "192.0.2.53"))
	expired := state(t, ca.Leaf(t, time.Now().Add(-48*time.Hour), time.Now().Add(-24*time.Hour), "dns.test"))
	for _, c := range []struct {
		name  string
		cs    tls.ConnectionState
		host  string
		roots *x509.CertPool
		want  string
	}{
		{"name", good, "dns.test", ca.Pool, ""},
		{"ip literal", good, "192.0.2.53", ca.Pool, ""},
		{"other ip", good, "192.0.2.54", ca.Pool, proto.VerifyNameMismatch},
		{"other name", good, "other.test", ca.Pool, proto.VerifyNameMismatch},
		{"unknown authority", good, "dns.test", other.Pool, proto.VerifyUnknownAuthority},
		{"expired", expired, "dns.test", ca.Pool, proto.VerifyExpired},
		{"no certificate", tls.ConnectionState{}, "dns.test", ca.Pool, proto.VerifyInvalid},
	} {
		err := Verify(c.cs, c.host, c.roots)
		if got := VerifyError(err); got != c.want {
			t.Errorf("%s: VerifyError(%v) = %q, want %q", c.name, err, got, c.want)
		}
	}
	if VerifyError(fmt.Errorf("wrapped: %w", errors.New("x"))) != proto.VerifyInvalid {
		t.Error("an unknown error must be invalid")
	}
	info := Info(good)
	if info.Version != "TLS 1.3" || len(info.Certs) != 2 || info.Certs[0].SANs[0] != "dns.test" || info.Certs[0].SANs[1] != "192.0.2.53" {
		t.Errorf("info = %+v", info)
	}
}

func TestLeafSPKI(t *testing.T) {
	ca := testcert.NewCA(t)
	cs := state(t, ca.Leaf(t, time.Time{}, time.Time{}, "dns.test"))
	sum := sha256.Sum256(cs.PeerCertificates[0].RawSubjectPublicKeyInfo)
	if got, want := LeafSPKI(cs), base64.RawURLEncoding.EncodeToString(sum[:]); got != want || len(got) != 43 {
		t.Errorf("LeafSPKI = %q, want %q", got, want)
	}
	if LeafSPKI(tls.ConnectionState{}) != "" {
		t.Error("no certificate: want an empty hash")
	}
}
