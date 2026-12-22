package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// `licenses` prints the license texts built into the binary, exactly the files
// of the repository (gemini review D6: a bare binary from /dl or a
// self-upgrade carries its notices too).
func TestLicensesPrintsTheEmbeddedFiles(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := realMain([]string{"cloudme-test-agent", "licenses"}, func(string) string { return "" }, &out, &errOut); code != exitOK {
		t.Fatalf("licenses: code %d, stderr %q", code, errOut.String())
	}
	got := out.String()
	for _, name := range []string{"LICENSE", "NOTICE", "THIRD_PARTY_NOTICES"} {
		want, err := os.ReadFile("../../" + name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(got, string(want)) {
			t.Errorf("the output lacks %s as it is in the repository", name)
		}
	}
	for _, want := range []string{"Apache License", "Cloud.me Test 运营团队", "github.com/miekg/dns", "Mozilla Public License"} {
		if !strings.Contains(got, want) {
			t.Errorf("the output lacks %q", want)
		}
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr: %q", errOut.String())
	}
	out.Reset()
	if code := realMain([]string{"cloudme-test-agent", "licenses", "extra"}, func(string) string { return "" }, &out, &errOut); code != exitConfig || out.Len() != 0 {
		t.Fatalf("licenses with an argument: code %d, stdout %d bytes; want %d and nothing", code, out.Len(), exitConfig)
	}
}

// The output of `licenses` is byte for byte the three files of the repository
// under their headings, as before the texts were embedded gzipped.
func TestLicensesOutputIsTheFilesExactly(t *testing.T) {
	var want strings.Builder
	for i, name := range []string{"LICENSE", "NOTICE", "THIRD_PARTY_NOTICES"} {
		b, err := os.ReadFile("../../" + name)
		if err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			want.WriteString("\n")
		}
		want.WriteString("==> " + name + " <==\n" + string(b))
		if !strings.HasSuffix(string(b), "\n") {
			want.WriteString("\n")
		}
	}
	var out, errOut bytes.Buffer
	if code := realMain([]string{"cloudme-test-agent", "licenses"}, func(string) string { return "" }, &out, &errOut); code != exitOK {
		t.Fatalf("licenses: code %d, stderr %q", code, errOut.String())
	}
	if out.String() != want.String() {
		t.Errorf("licenses printed %d bytes, want the %d bytes of the three files", out.Len(), want.Len())
	}
}
