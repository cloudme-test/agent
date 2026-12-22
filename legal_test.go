package legal

import (
	"bytes"
	"compress/gzip"
	"os"
	"strings"
	"testing"
)

// legal.gz holds LICENSE, NOTICE and THIRD_PARTY_NOTICES exactly as they are in
// the repository: tools/notices rewrites it with THIRD_PARTY_NOTICES, and this
// test catches a LICENSE or NOTICE edited without regenerating it.
func TestLegalGzMatchesTheFiles(t *testing.T) {
	for name, got := range map[string]string{"LICENSE": License(), "NOTICE": Notice(), "THIRD_PARTY_NOTICES": ThirdPartyNotices()} {
		want, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s: legal.gz is stale: run go run ./tools/notices", name)
		}
	}
}

// The texts are not embedded a second time uncompressed: legal.gz is the only
// copy, and it is much smaller than the three files.
func TestLegalGzIsCompressed(t *testing.T) {
	var plain int
	for _, name := range Files {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		plain += len(b)
	}
	if len(legalGz)*3 > plain {
		t.Errorf("legal.gz is %d bytes for %d bytes of text", len(legalGz), plain)
	}
}

func TestPackRoundTripsAndIsDeterministic(t *testing.T) {
	in := [3]string{"license\n", "", "notices ü\r\n"}
	a, err := Pack(in)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Pack(in)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("Pack is not deterministic")
	}
	zr, err := gzip.NewReader(bytes.NewReader(a))
	if err != nil {
		t.Fatal(err)
	}
	if zr.Name != "" || !zr.ModTime.IsZero() || zr.Comment != "" || zr.Extra != nil {
		t.Errorf("gzip header carries name %q, time %v, comment %q, extra %q", zr.Name, zr.ModTime, zr.Comment, zr.Extra)
	}
	out, err := Unpack(a)
	if err != nil || out != in {
		t.Fatalf("Unpack(Pack(%q)) = %q, %v", in, out, err)
	}
	if _, err := Pack([3]string{"a\x00b", "", ""}); err == nil {
		t.Error("a text with a NUL byte was packed")
	}
	for name, bad := range map[string][]byte{"not gzip": []byte("LICENSE"), "two parts": gz(t, "a\x00b"), "four parts": gz(t, "a\x00b\x00c\x00d"),
		"truncated": a[:len(a)-4]} {
		if _, err := Unpack(bad); err == nil {
			t.Errorf("%s: Unpack accepted it", name)
		}
	}
}

func gz(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// The texts are unpacked on first use only, and every call returns the same.
func TestTextsAreUnpackedOnce(t *testing.T) {
	if License() != License() || !strings.Contains(License(), "Apache License") || !strings.Contains(ThirdPartyNotices(), "THIRD-PARTY NOTICES") {
		t.Fatal("unexpected texts")
	}
}
