package main

import (
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	legal "go.cloud.me/test-agent"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNormalize(t *testing.T) {
	got, err := normalize([]byte("\ufeff\r\n\nCopyright X  \r\nline\t\r\n\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got != "Copyright X\nline" {
		t.Fatalf("normalize = %q", got)
	}
	for _, bad := range []string{"", " \n\n", "a\x00b", "\xff\xfe"} {
		if _, err := normalize([]byte(bad)); err == nil {
			t.Errorf("normalize(%q) accepted", bad)
		}
	}
}

// A sample of `cmt-release targets -env` (two of its 16 lines).
const sampleTargets = "server\tamd64\tmain\thttp3\tGOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOWORK=off GOFLAGS= GOFIPS140=off GOENV=off GOAMD64=v1\n" +
	"router\tmipsle_softfloat\tmain\t-\tGOOS=linux GOARCH=mipsle CGO_ENABLED=0 GOWORK=off GOFLAGS= GOFIPS140=off GOENV=off GOMIPS=softfloat\n"

func TestReadTargets(t *testing.T) {
	bs, err := readTargets(strings.NewReader(sampleTargets + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(bs) != 2 || bs[0].name != "server-amd64" || bs[0].tags != "http3" || bs[1].name != "router-mipsle_softfloat" || bs[1].tags != "" ||
		!slices.Contains(bs[1].env, "GOMIPS=softfloat") || !slices.Contains(bs[0].env, "GOFLAGS=") {
		t.Fatalf("%+v", bs)
	}
	for _, bad := range []string{
		"",
		"server\tamd64\tmain\thttp3\n", // no environment column
		"server amd64 main http3 GOOS=linux GOARCH=amd64\n",          // not tab-separated
		"server\tamd64\tmain\t\tGOOS=linux GOARCH=amd64\n",           // empty tags column ("-" means none)
		"server\tamd64\tmain\thttp3\tGOARCH=amd64\n",                 // no GOOS
		"server\tamd64\tmain\thttp3\tGOOS=linux GOARCH=amd64 junk\n", // not VAR=value
		sampleTargets + sampleTargets,                                // a build twice
	} {
		if _, err := readTargets(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestBuildEnv(t *testing.T) {
	t.Setenv("GOARM", "5")
	t.Setenv("GOFLAGS", "-tags=cmt_testkey")
	t.Setenv("GOEXPERIMENT", "x")
	bs, err := readTargets(strings.NewReader("router\tarmv7\tmain\t-\tGOOS=linux GOARCH=arm CGO_ENABLED=0 GOFLAGS= GOARM=7\n"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, kv := range buildEnv(bs[0]) {
		k, v, _ := strings.Cut(kv, "=")
		got[k] = append(got[k], v)
	}
	for k, want := range map[string]string{"GOOS": "linux", "GOARCH": "arm", "GOARM": "7", "CGO_ENABLED": "0", "GOFLAGS": "", "GOENV": "off"} {
		if len(got[k]) != 1 || got[k][0] != want {
			t.Errorf("%s = %q, want exactly %q", k, got[k], want)
		}
	}
	if _, ok := got["GOEXPERIMENT"]; ok {
		t.Error("GOEXPERIMENT leaked from the caller's environment")
	}
}

func TestAlpineRelease(t *testing.T) {
	real, err := alpineRelease("../../packaging/docker/Dockerfile")
	if err != nil || real == "" {
		t.Fatalf("the repository's Dockerfile: %q, %v", real, err)
	}
	sum := strings.Repeat("a", 64)
	final := "FROM scratch\n# a comment\n" + strings.Join(imageCopies, "\n") + "\nENTRYPOINT [\"/usr/bin/cloudme-test-agent\"]\n"
	for body, want := range map[string]string{
		"FROM --platform=$BUILDPLATFORM alpine:3.22@sha256:" + sum + " AS certs\nRUN apk add ca-certificates\n" + final: "3.22",
		"FROM alpine:3.23.1@sha256:" + sum + " AS certs\n" + final:                                                      "3.23",
		// a continuation line counts as one instruction
		"FROM alpine:3.22@sha256:" + sum + " AS certs\n" + strings.Replace(final, "COPY --from=certs /out/cloudme-test-agent ", "COPY --from=certs /out/cloudme-test-agent \\\n  ", 1): "3.22",
		"FROM alpine:3.22 AS certs\n" + final:                                                                       "", // not pinned
		"FROM debian@sha256:" + sum + " AS certs\n" + final:                                                         "",
		"FROM alpine:3.22@sha256:" + sum + " AS certs\nFROM scratch\n" + imageCopies[1] + "\n":                      "", // no certificates
		"FROM alpine:3.22@sha256:" + sum + " AS certs\n" + final + "COPY --from=certs /usr/lib/libz.so /usr/lib/\n": "", // ships more
		"FROM alpine:3.22@sha256:" + sum + " AS certs\n" + final + "ADD https://example.com/x /x\n":                 "",
		// the final stage must start from scratch: any other base ships more than the notices cover
		"FROM alpine:3.22@sha256:" + sum + " AS certs\n" + strings.Replace(final, "FROM scratch", "FROM busybox:1.37", 1):                                "",
		"FROM alpine:3.22@sha256:" + sum + " AS certs\n" + strings.Replace(final, "FROM scratch", "FROM certs", 1):                                       "",
		"FROM alpine:3.22@sha256:" + sum + " AS certs\n" + strings.Replace(final, "FROM scratch", "FROM --platform=$TARGETPLATFORM scratch AS final", 1): "3.22",
	} {
		f := filepath.Join(t.TempDir(), "Dockerfile")
		writeFile(t, f, body)
		got, err := alpineRelease(f)
		if want == "" {
			if err == nil {
				t.Errorf("accepted %q (%q)", body, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("%q: %q, %v, want %q", body, got, err, want)
		}
	}
}

// A package's license files are those from its directory up to the module root;
// a sibling directory's are not.
func TestWalkLicenses(t *testing.T) {
	mod := t.TempDir()
	writeFile(t, filepath.Join(mod, "LICENSE"), "root license\n")
	writeFile(t, filepath.Join(mod, "COPYRIGHT"), "root copyright\n")
	writeFile(t, filepath.Join(mod, "README.md"), "not a license\n")
	writeFile(t, filepath.Join(mod, "a", "b", "LICENSE.md"), "nested\n")
	writeFile(t, filepath.Join(mod, "a", "b", "x.go"), "package b\n")
	writeFile(t, filepath.Join(mod, "other", "NOTICE"), "sibling\n")
	if err := os.MkdirAll(filepath.Join(mod, "a", "LICENSES"), 0o755); err != nil { // a directory, not a file
		t.Fatal(err)
	}
	fs, err := walkLicenses(filepath.Join(mod, "a", "b"), mod, true)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range fs {
		got[f.Rel] = f.Text
	}
	want := map[string]string{"LICENSE": "root license", "COPYRIGHT": "root copyright", "a/b/LICENSE.md": "nested"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	// Without the root (the agent's own module): only the nested file.
	fs, err = walkLicenses(filepath.Join(mod, "a", "b"), mod, false)
	if err != nil || len(fs) != 1 || fs[0].Rel != "a/b/LICENSE.md" {
		t.Fatalf("%v, %v", fs, err)
	}
	if _, err := walkLicenses(t.TempDir(), mod, true); err == nil {
		t.Fatal("a package outside its module was accepted")
	}
}

func TestCollect(t *testing.T) {
	agent, lib, nolic, repl := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(agent, "LICENSE"), "own license\n")
	writeFile(t, filepath.Join(agent, "cmd", "main.go"), "package main\n")
	writeFile(t, filepath.Join(agent, "third", "LICENSE"), "copied code\n")
	writeFile(t, filepath.Join(lib, "LICENSE"), "MIT text\n")
	writeFile(t, filepath.Join(repl, "COPYING"), "replacement\n")
	builds := []build{{name: "server-amd64", tags: "http3"}, {name: "router-amd64"}}
	own := &module{Path: mainModule, Dir: agent, Main: true}
	libMod := &module{Path: "example.com/lib", Version: "v1.0.0", Dir: lib}
	replMod := &module{Path: "example.com/orig", Version: "v0.1.0", Replace: &module{Path: "example.com/fork", Version: "v0.1.1", Dir: repl}}
	lists := [][]listedPackage{
		{{ImportPath: "fmt", Standard: true}, {ImportPath: mainModule + "/cmd", Dir: filepath.Join(agent, "cmd"), Module: own},
			{ImportPath: mainModule + "/third", Dir: filepath.Join(agent, "third"), Module: own},
			{ImportPath: "example.com/lib", Dir: lib, Module: libMod}, {ImportPath: "example.com/orig", Dir: repl, Module: replMod}},
		{{ImportPath: "example.com/lib", Dir: lib, Module: libMod}},
	}
	inv, err := collect(builds, lists)
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.modules) != 2 || inv.modules[0].path != "example.com/lib" || inv.modules[1].path != "example.com/orig" || inv.modules[1].version != "v0.1.1" {
		t.Fatalf("modules %+v", inv.modules)
	}
	if got := linkedInto(inv.builds, inv.modules[0].builds); got != "every binary" {
		t.Errorf("lib linked into %q", got)
	}
	if got := linkedInto(inv.builds, inv.modules[1].builds); got != "server builds only" {
		t.Errorf("orig linked into %q", got)
	}
	if len(inv.own) != 1 || inv.own["third/LICENSE"].Text != "copied code" {
		t.Errorf("own %v", inv.own)
	}

	// A module without any license file is an error.
	bad := &module{Path: "example.com/nolicense", Version: "v1.0.0", Dir: nolic}
	if _, err := collect(builds[:1], [][]listedPackage{{{ImportPath: "example.com/nolicense", Dir: nolic, Module: bad}}}); err == nil ||
		!strings.Contains(err.Error(), "no license file") {
		t.Fatalf("collect: %v", err)
	}
	// A module missing from the module cache is an error.
	gone := &module{Path: "example.com/gone", Version: "v1.0.0"}
	if _, err := collect(builds[:1], [][]listedPackage{{{ImportPath: "example.com/gone", Module: gone}}}); err == nil {
		t.Fatal("a module without a directory was accepted")
	}
}

func TestLinkedInto(t *testing.T) {
	all := []string{"server-amd64", "router-amd64", "router-mips", "macos-amd64", "macos-arm64"}
	for want, in := range map[string][]string{
		"every binary":                 all,
		"server builds only":           {"server-amd64"},
		"router builds only":           {"router-amd64", "router-mips"},
		"macOS builds only":            {"macos-amd64", "macos-arm64"},
		"server and macOS builds only": {"server-amd64", "macos-amd64", "macos-arm64"},
		"server-amd64, router-mips":    {"server-amd64", "router-mips"},
		"router-amd64":                 {"router-amd64"},
		"server-amd64, macos-arm64":    {"server-amd64", "macos-arm64"},
	} {
		m := map[string]bool{}
		for _, b := range in {
			m[b] = true
		}
		if got := linkedInto(all, m); got != want {
			t.Errorf("%v: %q, want %q", in, got, want)
		}
	}
}

func TestRenderAndHeadingDiff(t *testing.T) {
	inv := inventory{builds: []string{"server-amd64", "router-amd64"}, own: map[string]licenseFile{},
		modules: []*thirdParty{{path: "example.com/lib", version: "v1.0.0", builds: map[string]bool{"server-amd64": true, "router-amd64": true},
			files: map[string]licenseFile{"sub/LICENSE": {Rel: "sub/LICENSE", Text: "sub"}, "LICENSE": {Rel: "LICENSE", Text: "MIT text"}}}}}
	std := []licenseFile{{Rel: "LICENSE", Text: "Go license"}}
	a := render(inv, std, "3.22")
	if a != render(inv, std, "3.22") {
		t.Fatal("render is not deterministic")
	}
	for _, want := range []string{"Go license", "example.com/lib v1.0.0", "MIT text", "aports/-/tree/3.22-stable", caCertsVersion, "Mozilla Public License Version 2.0", "Docker image only"} {
		if !strings.Contains(a, want) {
			t.Errorf("render lacks %q", want)
		}
	}
	if strings.Index(a, "\nLICENSE\n") > strings.Index(a, "\nsub/LICENSE\n") {
		t.Error("the module root's license must come before a nested one")
	}
	if strings.Contains(a, "{{") || strings.Contains(a, "\r") {
		t.Error("placeholder or CR left in the output")
	}
	inv2 := inv
	inv2.modules = append([]*thirdParty{{path: "example.com/new", version: "v2.0.0", builds: map[string]bool{"server-amd64": true},
		files: map[string]licenseFile{"LICENSE": {Rel: "LICENSE", Text: "ISC"}}}}, inv.modules...)
	d := headingDiff(a, render(inv2, std, "3.22"))
	if !strings.Contains(d, "+ example.com/new v2.0.0") || strings.Contains(d, "example.com/lib") {
		t.Errorf("headingDiff %q", d)
	}
	if d := headingDiff(a, render(inv, std, "3.23")); !strings.Contains(d, "same modules") {
		t.Errorf("headingDiff %q", d)
	}
}

// The tool refuses to run outside the agent module.
func TestCheckModule(t *testing.T) {
	if err := checkModule("../.."); err != nil {
		t.Fatal(err)
	}
	d := t.TempDir()
	writeFile(t, filepath.Join(d, "go.mod"), "module example.com/other\n")
	if err := checkModule(d); err == nil {
		t.Fatal("another module was accepted")
	}
}

// legal.gz (the texts the agent embeds) is written next to THIRD_PARTY_NOTICES
// from LICENSE, NOTICE and the notices text; -check reports it stale when its
// content differs, and a rewrite leaves a file with the right content alone (the
// bytes of a gzip stream may change with the Go release).
func TestSyncLegalGz(t *testing.T) {
	d := t.TempDir()
	writeFile(t, filepath.Join(d, "LICENSE"), "license text\n")
	writeFile(t, filepath.Join(d, "NOTICE"), "notice text\n")
	gzPath := filepath.Join(d, "legal.gz")
	if err := syncLegalGz(d, "notices v1\n", true); !isStale(err) {
		t.Fatalf("-check without legal.gz: %v, want a stale error", err)
	}
	if err := syncLegalGz(d, "notices v1\n", false); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(gzPath)
	if err != nil {
		t.Fatal(err)
	}
	// The agent reads it with legal.Unpack: the two agree on the format.
	got, err := legal.Unpack(b)
	if want := [3]string{"license text\n", "notice text\n", "notices v1\n"}; err != nil || got != want {
		t.Fatalf("legal.Unpack = %q, %v; want %q", got, err, want)
	}
	if err := syncLegalGz(d, "notices v1\n", true); err != nil {
		t.Fatalf("-check of a fresh legal.gz: %v", err)
	}
	for name, change := range map[string]func(){
		"notices": func() {},
		"LICENSE": func() { writeFile(t, filepath.Join(d, "LICENSE"), "license text 2\n") },
		"NOTICE":  func() { writeFile(t, filepath.Join(d, "NOTICE"), "notice text 2\n") },
	} {
		if err := os.WriteFile(gzPath, b, 0o644); err != nil {
			t.Fatal(err)
		}
		notices := "notices v1\n"
		if name == "notices" {
			notices = "notices v2\n"
		}
		change()
		if err := syncLegalGz(d, notices, true); !isStale(err) || !strings.Contains(err.Error(), "legal.gz") {
			t.Errorf("%s changed: -check says %v", name, err)
		}
		writeFile(t, filepath.Join(d, "LICENSE"), "license text\n")
		writeFile(t, filepath.Join(d, "NOTICE"), "notice text\n")
	}
	// Same content in other gzip bytes (another compression level): kept as it is.
	var other bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&other, gzip.BestSpeed)
	zw.Write([]byte("license text\n\x00notice text\n\x00notices v1\n"))
	zw.Close()
	if err := os.WriteFile(gzPath, other.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syncLegalGz(d, "notices v1\n", false); err != nil {
		t.Fatal(err)
	}
	if kept, _ := os.ReadFile(gzPath); !bytes.Equal(kept, other.Bytes()) {
		t.Error("an up-to-date legal.gz was rewritten")
	}
	// A text with a NUL byte can not be packed.
	if err := syncLegalGz(d, "a\x00b", false); err == nil {
		t.Error("a notices text with a NUL byte was packed")
	}
}

func isStale(err error) bool {
	var s staleError
	return errors.As(err, &s)
}
