// Command genchainvec writes the shared test vectors of the release key chain to
// standard output. From agent/:
//
//	go run ./keys/internal/chainvec/genchainvec > keys/testdata/chain-vectors.json
//
// keys' TestChainVectorsUpToDate fails until the committed file is what this
// prints.
package main

import (
	"fmt"
	"os"

	"go.cloud.me/test-agent/keys/internal/chainvec"
)

func main() {
	b, err := chainvec.Build()
	if err != nil {
		fmt.Fprintln(os.Stderr, "genchainvec:", err)
		os.Exit(1)
	}
	if _, err := os.Stdout.Write(b); err != nil {
		fmt.Fprintln(os.Stderr, "genchainvec:", err)
		os.Exit(1)
	}
}
