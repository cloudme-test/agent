//go:build !unix

package dnsprobe

import "errors"

// trustedUID exists so tests build everywhere; without Unix file ownership no
// /tmp resolver file can be trusted.
var trustedUID uint32

func readTrusted(string) ([]byte, error) {
	return nil, errors.New("dnsprobe: resolver files under /tmp cannot be verified on this system")
}
