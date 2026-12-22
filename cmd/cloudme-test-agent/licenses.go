package main

import (
	"fmt"
	"io"
	"strings"

	legal "go.cloud.me/test-agent"
)

// cmdLicenses prints the license texts built into the binary: the agent's
// LICENSE and NOTICE, then THIRD_PARTY_NOTICES (gemini review D6). It takes no
// arguments.
func cmdLicenses(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintf(stderr, "licenses: unexpected argument %q\n", args[0])
		return exitConfig
	}
	for i, f := range []struct{ name, text string }{
		{"LICENSE", legal.License()}, {"NOTICE", legal.Notice()}, {"THIRD_PARTY_NOTICES", legal.ThirdPartyNotices()},
	} {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		fmt.Fprintf(stdout, "==> %s <==\n%s", f.name, f.text)
		if !strings.HasSuffix(f.text, "\n") {
			fmt.Fprintln(stdout)
		}
	}
	return exitOK
}
