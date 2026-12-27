//go:build !darwin

package tlsx

import "crypto/x509"

// refusal is Verify's error for a certificate that did not verify against the
// system's roots.
func refusal(err error, _ []*x509.Certificate, _ string, _ *x509.CertPool) error { return err }
