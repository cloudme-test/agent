// Package tlsx holds the TLS helpers the probes that speak TLS share (HTTP,
// DoH, DoT): the session summary of a result, certificate verification done
// by the probe itself, so that the chain is recorded even when it does not
// verify, and what the encrypted DNS results add to it.
package tlsx

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net"

	"go.cloud.me/test-agent/proto"
)

const (
	maxCerts = 10
	maxSANs  = 200
)

// alertNoApplicationProtocol is the TLS alert (RFC 7301) a strict server
// answers an ALPN offer it cannot meet with, for example Go and nginx
// >= 1.21.4 when the client offers only h2.
const alertNoApplicationProtocol = tls.AlertError(120)

// Groups returns the key exchange groups a probe offers: Chrome's, and P-521,
// which Firefox offers as well. crypto/tls sends two key shares for them, as
// Chrome does: X25519MLKEM768 and, with it, plain X25519. A server that takes
// either answers in one round trip.
//
// A client without a list follows the defaults of the Go release it is built
// with, and those change: Go 1.27.5 sends a P-384 share in place of the X25519
// one. A server that takes neither that nor X25519MLKEM768 then asks for another
// hello, and the TLS time of the result holds a round trip no browser waits for.
//
// The list is a set: crypto/tls has an order of its own.
func Groups() []tls.CurveID {
	return []tls.CurveID{tls.X25519MLKEM768, tls.X25519, tls.CurveP256, tls.CurveP384, tls.CurveP521}
}

// Info summarizes cs for a result: version, cipher, ALPN and at most
// maxCerts certificates of the chain the server sent, each with at most
// maxSANs names and addresses.
func Info(cs tls.ConnectionState) *proto.TLSInfo {
	ti := &proto.TLSInfo{
		Version: tls.VersionName(cs.Version),
		Cipher:  tls.CipherSuiteName(cs.CipherSuite),
		ALPN:    cs.NegotiatedProtocol,
		Certs:   []proto.CertInfo{},
	}
	for i, c := range cs.PeerCertificates {
		if i == maxCerts {
			break
		}
		ci := proto.CertInfo{Subject: c.Subject.String(), Issuer: c.Issuer.String(),
			NotBefore: c.NotBefore.Unix(), NotAfter: c.NotAfter.Unix()}
		for _, n := range c.DNSNames {
			ci.SANs = append(ci.SANs, n)
		}
		for _, ip := range c.IPAddresses {
			ci.SANs = append(ci.SANs, ip.String())
		}
		if len(ci.SANs) > maxSANs {
			ci.SANs = ci.SANs[:maxSANs]
		}
		ti.Certs = append(ti.Certs, ci)
	}
	return ti
}

// Verify checks the chain the server sent against roots (nil: the system
// roots) and name. name is a host name or an IP literal; x509 checks an IP
// literal against the certificate's IP addresses.
func Verify(cs tls.ConnectionState, name string, roots *x509.CertPool) error {
	if len(cs.PeerCertificates) == 0 {
		return errors.New("tls: server sent no certificate")
	}
	inter := x509.NewCertPool()
	for _, c := range cs.PeerCertificates[1:] {
		inter.AddCert(c)
	}
	_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{DNSName: name, Roots: roots, Intermediates: inter})
	if err != nil && roots == nil {
		return refusal(err, cs.PeerCertificates, name, inter)
	}
	return err
}

// LeafSPKI is the SHA-256 of the leaf certificate's SubjectPublicKeyInfo,
// unpadded base64url ("" without a certificate): the key a server presents,
// whichever certificate carries it, comparable across nodes.
func LeafSPKI(cs tls.ConnectionState) string {
	if len(cs.PeerCertificates) == 0 {
		return ""
	}
	sum := sha256.Sum256(cs.PeerCertificates[0].RawSubjectPublicKeyInfo)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// VerifyError classifies an error of Verify into a proto.Verify* value, ""
// for nil.
func VerifyError(err error) string {
	var (
		ua x509.UnknownAuthorityError
		he x509.HostnameError
		ci x509.CertificateInvalidError
	)
	switch {
	case err == nil:
		return ""
	case errors.As(err, &ua):
		return proto.VerifyUnknownAuthority
	case errors.As(err, &he):
		return proto.VerifyNameMismatch
	case errors.As(err, &ci) && ci.Reason == x509.Expired:
		return proto.VerifyExpired
	}
	return proto.VerifyInvalid
}

// IsNoApplicationProtocol reports whether err carries the TLS alert
// no_application_protocol sent by the server. Over TCP crypto/tls reports a
// received alert as a *net.OpError{Op: "remote error"} around its unexported
// alert type, not as tls.AlertError (which only QUIC uses), so the alert is
// recognised by its text, which tls.AlertError prints identically.
func IsNoApplicationProtocol(err error) bool {
	for e := err; e != nil; e = errors.Unwrap(e) {
		if op, ok := e.(*net.OpError); ok && op.Op == "remote error" && op.Err != nil &&
			op.Err.Error() == alertNoApplicationProtocol.Error() {
			return true
		}
	}
	return false
}
