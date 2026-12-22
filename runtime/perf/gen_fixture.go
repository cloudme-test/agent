//go:build ignore

// gen_fixture writes the certificate chain of the self-test (fixture/): a
// self-signed RSA-2048 root, an RSA-2048 intermediate, an ECDSA P-256 leaf for
// perf.cloudme-test.invalid, all valid from 2026 to 2046, and the leaf's
// signature over the fixture digest (cv.sig). The private keys are thrown
// away. Run from this directory: go run gen_fixture.go
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"log"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

func main() {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2046, 1, 1, 0, 0, 0, 0, time.UTC)
	rootKey := must(rsa.GenerateKey(rand.Reader, 2048))
	interKey := must(rsa.GenerateKey(rand.Reader, 2048))
	leafKey := must(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	ca := func(serial int64, cn string) *x509.Certificate {
		return &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: cn, Organization: []string{"Cloud.me Test"}},
			NotBefore: from, NotAfter: to, IsCA: true, BasicConstraintsValid: true,
			KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, SignatureAlgorithm: x509.SHA256WithRSA}
	}
	root := ca(1, "Cloud.me Test self-test root (not trusted)")
	rootDER := must(x509.CreateCertificate(rand.Reader, root, root, &rootKey.PublicKey, rootKey))
	inter := ca(2, "Cloud.me Test self-test intermediate (not trusted)")
	inter.MaxPathLenZero = true
	interDER := must(x509.CreateCertificate(rand.Reader, inter, root, &interKey.PublicKey, rootKey))
	leaf := &x509.Certificate{SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "perf.cloudme-test.invalid"},
		DNSNames: []string{"perf.cloudme-test.invalid"}, NotBefore: from, NotAfter: to,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		SignatureAlgorithm: x509.SHA256WithRSA}
	leafDER := must(x509.CreateCertificate(rand.Reader, leaf, inter, &leafKey.PublicKey, interKey))
	digest := sha256.Sum256([]byte("cloudme-test perf fixture: CertificateVerify"))
	sig := must(ecdsa.SignASN1(rand.Reader, leafKey, digest[:]))
	for name, b := range map[string][]byte{"root.der": rootDER, "inter.der": interDER, "leaf.der": leafDER, "cv.sig": sig} {
		if err := os.WriteFile(filepath.Join("fixture", name), b, 0o644); err != nil {
			log.Fatal(err)
		}
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return v
}
