package tlsx

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"

	"go.cloud.me/test-agent/internal/libsystem"
)

// errSecCreateChainFailed is the system's error for a certificate whose issuer
// it cannot find.
const errSecCreateChainFailed = -25318

// refusal is Verify's error for a certificate that did not verify against the
// system's roots. On a Mac the system decides that, and nothing here changes it:
// refusal only finds the reason. The system names one of several, and not the one
// Go's checks name on the other systems: an expired certificate of an unknown
// issuer is an unknown issuer to it. For a missing issuer crypto/x509 has the
// system's text alone, in the language of the computer. So the reason is, in
// this order:
//
//   - what is wrong with the server's own certificate by Go's checks: it has
//     expired, or is for another name;
//   - for an issuer that is unknown or missing, what Go's checks say of the
//     others that were sent (one has expired), else that;
//   - any other error of the system, marked as one of the certificate.
func refusal(err error, certs []*x509.Certificate, name string, inter *x509.CertPool) error {
	leaf := certs[0]
	_, own := leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: x509.NewCertPool(), Intermediates: inter})
	var (
		he x509.HostnameError
		ci x509.CertificateInvalidError
		ua x509.UnknownAuthorityError
	)
	invalid := errors.As(own, &ci)
	if errors.As(own, &he) || invalid && ci.Cert == leaf {
		return own
	}
	switch {
	case errors.As(err, &ua) || selfSigned(leaf) || issuerMissing(certs, name):
		if invalid {
			return own
		}
		return x509.UnknownAuthorityError{Cert: leaf}
	case errors.As(err, &he) || errors.As(err, &ci):
		return err
	}
	return &tls.CertificateVerificationError{UnverifiedCertificates: certs, Err: err}
}

func selfSigned(c *x509.Certificate) bool {
	return bytes.Equal(c.RawIssuer, c.RawSubject) && c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature) == nil
}

func issuerMissing(certs []*x509.Certificate, name string) bool {
	ders := make([][]byte, len(certs))
	for i, c := range certs {
		ders[i] = c.Raw
	}
	code, ok := libsystem.TrustCode(ders, name)
	return ok && code == errSecCreateChainFailed
}
