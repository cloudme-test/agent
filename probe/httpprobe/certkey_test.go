package httpprobe

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"go.cloud.me/test-agent/internal/testcert"
	"go.cloud.me/test-agent/probe/core"
	"go.cloud.me/test-agent/proto"
)

// leafKey is what TLSInfo.LeafSPKI must say of cert: the SHA-256 of its leaf's
// SubjectPublicKeyInfo, unpadded base64url.
func leafKey(t *testing.T, cert tls.Certificate) string {
	t.Helper()
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// An HTTPS result says whether the chain verified and carries the leaf's key,
// which the center compares across nodes before it shows the certificate's
// subject, issuer and names (certificate privacy). Both are there also in the
// partial result of a chain that did not verify; a plain HTTP result has no
// TLS session at all.
func TestHTTPSReportsVerifiedAndLeafKey(t *testing.T) {
	ca := testcert.NewCA(t)
	cert := ca.Leaf(t, time.Time{}, time.Time{}, "site.test", "127.0.0.1")
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, page) }))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"h2", "http/1.1"}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	port := netip.MustParseAddrPort(srv.Listener.Addr().String()).Port()
	want := leafKey(t, cert)
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}, "other.test": {"127.0.0.1"}})

	for _, version := range []string{"auto", "1.1", "2"} {
		p := params(fmt.Sprintf("https://site.test:%d/", port))
		p.HTTPVersion = version
		res, err := Run(context.Background(), testEnv(t, r, ca.Pool), p)
		if err != nil {
			t.Fatalf("%s: %v", version, err)
		}
		if res.TLS == nil || res.TLS.Verified == nil || !*res.TLS.Verified || res.TLS.LeafSPKI != want {
			t.Fatalf("%s: tls %+v, want verified and leaf key %s", version, res.TLS, want)
		}
		valid(t, "result-http.json", res)
	}

	for _, c := range []struct {
		name  string
		host  string
		roots *x509.CertPool
	}{
		{"unknown authority", "site.test", x509.NewCertPool()},
		{"wrong host", "other.test", ca.Pool},
	} {
		res, err := Run(context.Background(), testEnv(t, r, c.roots), params(fmt.Sprintf("https://%s:%d/", c.host, port)))
		var f *core.Failure
		if !errors.As(err, &f) || f.Code != proto.CodeTLSFailed {
			t.Fatalf("%s: err = %v, want tls_failed", c.name, err)
		}
		if res == nil || res.TLS == nil || res.TLS.Verified == nil || *res.TLS.Verified || res.TLS.LeafSPKI != want {
			t.Fatalf("%s: partial result %+v, want not verified with the leaf key", c.name, res)
		}
		valid(t, "result-http.json", res)
	}

	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, page) }))
	t.Cleanup(plain.Close)
	res, err := Run(context.Background(), testEnv(t, r, ca.Pool), params(plain.URL))
	if err != nil || res.TLS != nil {
		t.Fatalf("plain HTTP: %+v, %v", res, err)
	}
}
