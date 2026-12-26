// Command notices writes THIRD_PARTY_NOTICES: the license texts of the
// third-party software in the published agent binaries, packages and image.
// Their licenses (BSD, MIT, ISC, MPL-2.0) require the notices to travel with
// binary distributions. Run from agent/:
//
//	go run ./tools/notices -targets FILE          # rewrite THIRD_PARTY_NOTICES and legal.gz
//	go run ./tools/notices -targets FILE -check   # exit 1 when either is out of date
//
// legal.gz is what the agent embeds (package legal): LICENSE, NOTICE and
// THIRD_PARTY_NOTICES joined with NUL bytes and gzipped (legal.Pack). It is
// rewritten only when its content differs, so its bytes do not change with the
// Go release that runs this tool. This tool keeps its own copy of the format
// rather than importing package legal, which can not build without legal.gz.
//
// FILE ("-" for stdin) lists the release builds, one per line: flavor, arch,
// tier, build tags ("-" for none) and the pinned build environment
// (space-separated VAR=value), tab-separated, as the release tool prints them
// (`cmt-release targets -env`). What a binary links is taken from the build
// itself, not from go.mod: for every listed build it runs `go list -deps
// -json` on ./cmd/cloudme-test-agent with that build's tags and environment
// (and GOENV=off, so no go env file can change it). Every module a package of these builds comes from is
// listed with every license file found from the package's directory up to the
// module's root. The Go standard library and runtime (linked into every
// binary) are listed with the toolchain's LICENSE and PATENTS. A module with
// no license file at all is an error, not a silent omission.
//
// The Docker image adds /etc/ssl/certs/ca-certificates.crt from Alpine's
// ca-certificates-bundle (MPL-2.0); its Alpine release is read from the FROM
// line of packaging/docker/Dockerfile, so a change of the base image makes
// -check fail too, and so does any COPY or ADD of the image's final stage that
// is not in imageCopies: whatever else the image ships needs its notice here
// first.
//
// Only modules in the local module cache are read: go list downloads nothing
// when the cache already holds the modules of go.sum (GOFLAGS=-mod=readonly and
// GOPROXY=off work). The output depends on the module graph and the license
// files, not on the toolchain version or the host.
package main

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

//go:embed extra/MPL-2.0.txt
var mplText string

//go:embed extra/ca-certificates.txt
var caCertsText string

const (
	mainModule = "go.cloud.me/test-agent"
	mainPkg    = "./cmd/cloudme-test-agent"
	// caCertsVersion is the version of the Alpine package
	// ca-certificates-bundle the certificates came from when
	// THIRD_PARTY_NOTICES was last written (apk info in the image's certificate
	// stage). An image build takes the then-current package of the same Alpine
	// branch; the license (MPL-2.0) is the same.
	caCertsVersion = "20261020-r0"
)

// imageCopies are the only COPY lines the final stage of the Dockerfile may
// have (white space collapsed): the certificates, the agent binary (with its
// file capability, from the first stage), the empty /data of the agent's user
// and the license files. Anything else the image would ship needs its notice first.
var imageCopies = []string{
	"COPY --from=certs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt",
	"COPY --from=certs /out/cloudme-test-agent /usr/bin/cloudme-test-agent",
	"COPY --from=certs --chown=377:377 /out/data/ /data/",
	"COPY LICENSE NOTICE THIRD_PARTY_NOTICES /usr/share/doc/cloudme-test-agent/",
}

func main() {
	dir := flag.String("dir", ".", "the agent module (agent/)")
	out := flag.String("out", "THIRD_PARTY_NOTICES", "file to write, relative to -dir")
	check := flag.Bool("check", false, "compare with -out instead of writing it; exit 1 when it differs")
	targets := flag.String("targets", "", "the release builds (`cmt-release targets -env`), - for stdin (required)")
	flag.Parse()
	if err := run(*dir, *out, *targets, *check, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		var stale staleError
		if errors.As(err, &stale) {
			os.Exit(1)
		}
		os.Exit(2)
	}
}

type staleError struct{ msg string }

func (e staleError) Error() string { return e.msg }

func run(dir, out, targetsFile string, check bool, stdout io.Writer) error {
	if err := checkModule(dir); err != nil {
		return err
	}
	if targetsFile == "" {
		return errors.New("-targets is required: the release builds, as `cmt-release targets -env` prints them")
	}
	var r io.Reader = os.Stdin
	if targetsFile != "-" {
		f, err := os.Open(targetsFile)
		if err != nil {
			return err
		}
		defer f.Close()
		r = f
	}
	builds, err := readTargets(r)
	if err != nil {
		return fmt.Errorf("-targets %s: %w", targetsFile, err)
	}
	alpine, err := alpineRelease(filepath.Join(dir, "packaging", "docker", "Dockerfile"))
	if err != nil {
		return err
	}
	lists := make([][]listedPackage, len(builds))
	errs := make([]error, len(builds))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, b := range builds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			lists[i], errs[i] = goListDeps(dir, b)
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	goroot, err := goEnv(dir, "GOROOT")
	if err != nil {
		return err
	}
	inv, err := collect(builds, lists)
	if err != nil {
		return err
	}
	stdFiles, err := readLicenseFiles(goroot, []string{"LICENSE", "PATENTS"})
	if err != nil {
		return fmt.Errorf("Go toolchain at %s: %w", goroot, err)
	}
	text := render(inv, stdFiles, alpine)
	path := filepath.Join(dir, out)
	if check {
		old, err := os.ReadFile(path)
		if err != nil {
			return staleError{fmt.Sprintf("%s: %v; regenerate it (go run ./tools/notices -targets FILE) and commit it", out, err)}
		}
		if !bytes.Equal(old, []byte(text)) {
			msg := out + " is out of date: regenerate it (go run ./tools/notices -targets FILE) and commit it with " + legalGzName
			if d := headingDiff(string(old), text); d != "" {
				msg += "\n" + d
			}
			return staleError{msg}
		}
		if err := syncLegalGz(dir, text, true); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s and %s are up to date (%d modules)\n", out, legalGzName, len(inv.modules))
		return nil
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return err
	}
	if err := syncLegalGz(dir, text, false); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wrote %s (%d modules, %d builds) and %s\n", out, len(inv.modules), len(builds), legalGzName)
	return nil
}

// legalGzName is the file of package legal (the module root) that holds the
// gzipped license texts the agent embeds.
const legalGzName = "legal.gz"

// legalFiles are the texts of legal.gz in their order (legal.Files); the last
// one is THIRD_PARTY_NOTICES, the text this tool renders.
var legalFiles = [3]string{"LICENSE", "NOTICE", "THIRD_PARTY_NOTICES"}

// syncLegalGz compares dir/legal.gz with LICENSE and NOTICE of dir and notices
// (THIRD_PARTY_NOTICES as rendered). With check it returns a staleError when the
// content differs; otherwise it rewrites the file then, and leaves it alone
// when the content is the same.
func syncLegalGz(dir, notices string, check bool) error {
	var want [3]string
	for i, name := range legalFiles[:2] {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		want[i] = string(b)
	}
	want[2] = notices
	path := filepath.Join(dir, legalGzName)
	if old, err := os.ReadFile(path); err == nil {
		if got, err := unpackLegal(old); err == nil && got == want {
			return nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if check {
		return staleError{legalGzName + " does not hold the current LICENSE, NOTICE and THIRD_PARTY_NOTICES: regenerate it (go run ./tools/notices -targets FILE) and commit it"}
	}
	gz, err := packLegal(want)
	if err != nil {
		return err
	}
	return os.WriteFile(path, gz, 0o644)
}

// packLegal is legal.Pack: the texts joined with NUL bytes, gzipped at the best
// compression with an empty header (no name, no time).
func packLegal(texts [3]string) ([]byte, error) {
	for i, t := range texts {
		if strings.IndexByte(t, 0) >= 0 {
			return nil, fmt.Errorf("%s contains a NUL byte", legalFiles[i])
		}
	}
	var b bytes.Buffer
	zw, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write([]byte(strings.Join(texts[:], "\x00"))); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// unpackLegal is legal.Unpack.
func unpackLegal(gz []byte) ([3]string, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return [3]string{}, err
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return [3]string{}, err
	}
	parts := strings.Split(string(raw), "\x00")
	if len(parts) != len(legalFiles) {
		return [3]string{}, fmt.Errorf("%s holds %d texts, want %d", legalGzName, len(parts), len(legalFiles))
	}
	return [3]string(parts), nil
}

func checkModule(dir string) error {
	b, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return fmt.Errorf("run in agent/ (or pass -dir): %w", err)
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) == 2 && f[0] == "module" {
			if f[1] != mainModule {
				return fmt.Errorf("%s is module %s, not %s", dir, f[1], mainModule)
			}
			return nil
		}
	}
	return fmt.Errorf("%s/go.mod has no module line", dir)
}

// build is one release binary.
type build struct {
	name string   // flavor-arch, e.g. "server-amd64"
	tags string   // comma-separated go build tags, "" for none
	env  []string // the environment the build pins, VAR=value
}

// readTargets parses the release builds: flavor, arch, tier, tags ("-" for
// none) and the space-separated pinned environment, tab-separated. Every build
// must pin GOOS and GOARCH.
func readTargets(r io.Reader) ([]build, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	var bs []build
	seen := map[string]bool{}
	for i, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		f := strings.Split(l, "\t")
		if len(f) != 5 || f[0] == "" || f[1] == "" || f[3] == "" {
			return nil, fmt.Errorf("line %d: want flavor, arch, tier, tags and environment, tab-separated (cmt-release targets -env), got %q", i+1, l)
		}
		bd := build{name: f[0] + "-" + f[1], env: strings.Fields(f[4])}
		if f[3] != "-" {
			bd.tags = f[3]
		}
		vars := map[string]bool{}
		for _, kv := range bd.env {
			k, _, ok := strings.Cut(kv, "=")
			if !ok || k == "" {
				return nil, fmt.Errorf("line %d: %q is not VAR=value", i+1, kv)
			}
			vars[k] = true
		}
		if !vars["GOOS"] || !vars["GOARCH"] {
			return nil, fmt.Errorf("line %d: the environment of %s pins no GOOS or GOARCH", i+1, bd.name)
		}
		if seen[bd.name] {
			return nil, fmt.Errorf("line %d: %s listed twice", i+1, bd.name)
		}
		seen[bd.name] = true
		bs = append(bs, bd)
	}
	if len(bs) == 0 {
		return nil, errors.New("no release build listed")
	}
	return bs, nil
}

// codegenVars are dropped from the caller's environment before a build's own
// are set, as the release build does: none of them may leak from the shell.
var codegenVars = []string{"GOFLAGS", "GOOS", "GOARCH", "GOARM", "GOARM64", "GOAMD64", "GO386", "GOMIPS", "GOMIPS64",
	"GORISCV64", "GOPPC64", "GOWASM", "GOEXPERIMENT", "GOFIPS140", "CGO_ENABLED", "GOWORK", "GOENV"}

// buildEnv is the caller's environment without codegenVars and without the
// build's own variables, then the build's environment, then GOENV=off (also
// when the build does not pin it: no go env file may change the package list).
func buildEnv(b build) []string {
	drop := map[string]bool{}
	for _, k := range codegenVars {
		drop[k] = true
	}
	for _, kv := range b.env {
		k, _, _ := strings.Cut(kv, "=")
		drop[k] = true
	}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !drop[k] {
			env = append(env, kv)
		}
	}
	env = append(env, b.env...)
	if !slices.Contains(b.env, "GOENV=off") {
		env = append(env, "GOENV=off")
	}
	return env
}

type module struct {
	Path    string
	Version string
	Dir     string
	Main    bool
	Replace *module
}

type listedPackage struct {
	ImportPath string
	Dir        string
	Standard   bool
	Module     *module
}

func goListDeps(dir string, b build) ([]listedPackage, error) {
	args := []string{"list", "-deps", "-json=ImportPath,Dir,Standard,Module"}
	if b.tags != "" {
		args = append(args, "-tags", b.tags)
	}
	args = append(args, mainPkg)
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = buildEnv(b)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list for %s: %v\n%s", b.name, err, stderr.String())
	}
	var ps []listedPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p listedPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("go list for %s: %w", b.name, err)
		}
		ps = append(ps, p)
	}
	if len(ps) == 0 {
		return nil, fmt.Errorf("go list for %s listed no package", b.name)
	}
	return ps, nil
}

func goEnv(dir, key string) (string, error) {
	cmd := exec.Command("go", "env", key)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go env %s: %w", key, err)
	}
	v := strings.TrimSpace(string(out))
	if v == "" {
		return "", fmt.Errorf("go env %s is empty", key)
	}
	return v, nil
}

// licenseFile is one license file of a module, Rel relative to the module root.
type licenseFile struct {
	Rel  string
	Text string
}

type thirdParty struct {
	path, version string
	builds        map[string]bool
	files         map[string]licenseFile
}

type inventory struct {
	builds  []string // every build name
	modules []*thirdParty
	// own holds license files below the agent's own packages (copied
	// third-party code), keyed by their path relative to agent/.
	own map[string]licenseFile
}

var licenseName = regexp.MustCompile(`(?i)^(licen[cs]e|copying|copyright|notice|patents|unlicense)([._-][^/]*)?$`)

// collect turns the package lists of the builds into the list of modules with
// their license files.
func collect(builds []build, lists [][]listedPackage) (inventory, error) {
	inv := inventory{own: map[string]licenseFile{}}
	byPath := map[string]*thirdParty{}
	for i, b := range builds {
		inv.builds = append(inv.builds, b.name)
		for _, p := range lists[i] {
			if p.Standard {
				continue
			}
			if p.Module == nil {
				return inv, fmt.Errorf("%s: package %s belongs to no module", b.name, p.ImportPath)
			}
			m := *p.Module
			if m.Main {
				if m.Path != mainModule {
					return inv, fmt.Errorf("%s: main module is %s, want %s", b.name, m.Path, mainModule)
				}
				// Licence files below the module root mark copied code; the
				// root's own LICENSE is the project's.
				fs, err := walkLicenses(p.Dir, m.Dir, false)
				if err != nil {
					return inv, err
				}
				for _, f := range fs {
					inv.own[f.Rel] = f
				}
				continue
			}
			if m.Replace != nil {
				m.Version, m.Dir = m.Replace.Version, m.Replace.Dir
				if m.Version == "" {
					m.Version = "(replaced by " + m.Replace.Path + ")"
				}
			}
			if m.Dir == "" || p.Dir == "" {
				return inv, fmt.Errorf("%s: module %s is not in the module cache (run go mod download)", b.name, m.Path)
			}
			tp := byPath[m.Path]
			if tp == nil {
				tp = &thirdParty{path: m.Path, version: m.Version, builds: map[string]bool{}, files: map[string]licenseFile{}}
				byPath[m.Path] = tp
			} else if tp.version != m.Version {
				return inv, fmt.Errorf("module %s has version %s in one build and %s in another", m.Path, tp.version, m.Version)
			}
			tp.builds[b.name] = true
			fs, err := walkLicenses(p.Dir, m.Dir, true)
			if err != nil {
				return inv, err
			}
			for _, f := range fs {
				tp.files[f.Rel] = f
			}
		}
	}
	for _, tp := range byPath {
		if len(tp.files) == 0 {
			return inv, fmt.Errorf("module %s %s has no license file in the directories of the packages the agent links", tp.path, tp.version)
		}
		inv.modules = append(inv.modules, tp)
	}
	sort.Slice(inv.modules, func(i, j int) bool { return inv.modules[i].path < inv.modules[j].path })
	return inv, nil
}

// walkLicenses returns the license files of pkgDir and of every directory above
// it up to modDir (included when withRoot).
func walkLicenses(pkgDir, modDir string, withRoot bool) ([]licenseFile, error) {
	pkgDir, modDir = filepath.Clean(pkgDir), filepath.Clean(modDir)
	rel, err := filepath.Rel(modDir, pkgDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("package directory %s is not inside its module %s", pkgDir, modDir)
	}
	var out []licenseFile
	for d := pkgDir; ; d = filepath.Dir(d) {
		if d == modDir && !withRoot {
			break
		}
		names, err := licenseNames(d)
		if err != nil {
			return nil, err
		}
		fs, err := readLicenseFiles(d, names)
		if err != nil {
			return nil, err
		}
		for _, f := range fs {
			r, _ := filepath.Rel(modDir, filepath.Join(d, f.Rel))
			out = append(out, licenseFile{Rel: filepath.ToSlash(r), Text: f.Text})
		}
		if d == modDir {
			break
		}
	}
	return out, nil
}

func licenseNames(dir string) ([]string, error) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range es {
		if e.Type().IsRegular() && licenseName.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// readLicenseFiles reads the named files of dir (each must exist) as
// normalized text, Rel being the bare name.
func readLicenseFiles(dir string, names []string) ([]licenseFile, error) {
	var out []licenseFile
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			return nil, err
		}
		t, err := normalize(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Join(dir, n), err)
		}
		out = append(out, licenseFile{Rel: n, Text: t})
	}
	return out, nil
}

// normalize makes a license text stable across checkouts: LF line ends, no
// trailing white space, no blank lines at either end.
func normalize(b []byte) (string, error) {
	if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return "", errors.New("not UTF-8 text")
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimPrefix(s, "\ufeff")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	s = strings.Trim(strings.Join(lines, "\n"), "\n")
	if s == "" {
		return "", errors.New("empty")
	}
	return s, nil
}

var alpineFrom = regexp.MustCompile(`(?m)^FROM\s+(?:--platform=\S+\s+)?alpine:([0-9]+\.[0-9]+)(?:\.[0-9]+)?@sha256:[0-9a-f]{64}\b`)

// alpineRelease returns the Alpine release (e.g. "3.22") whose
// ca-certificates the Dockerfile copies into the image. The final stage (from
// the last FROM on) must copy exactly imageCopies and add nothing else.
func alpineRelease(dockerfile string) (string, error) {
	b, err := os.ReadFile(dockerfile)
	if err != nil {
		return "", err
	}
	if err := checkFinalStage(string(b)); err != nil {
		return "", fmt.Errorf("%s: %w", dockerfile, err)
	}
	ms := alpineFrom.FindAllSubmatch(b, -1)
	if len(ms) != 1 {
		return "", fmt.Errorf("%s: want exactly one FROM alpine:<X.Y>@sha256:... line (the certificate stage), found %d: update tools/notices", dockerfile, len(ms))
	}
	return string(ms[0][1]), nil
}

// checkFinalStage requires the last stage to start FROM scratch and compares its
// COPY and ADD instructions with imageCopies (lines joined at a trailing
// backslash, white space collapsed).
func checkFinalStage(dockerfile string) error {
	var lines []string
	cur := ""
	for _, l := range strings.Split(dockerfile, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "#") && cur == "" {
			continue
		}
		if cont, ok := strings.CutSuffix(t, "\\"); ok {
			cur += cont + " "
			continue
		}
		lines = append(lines, strings.Join(strings.Fields(cur+t), " "))
		cur = ""
	}
	last := -1
	for i, l := range lines {
		if strings.HasPrefix(strings.ToUpper(l), "FROM ") {
			last = i
		}
	}
	if last < 0 {
		return errors.New("no FROM line")
	}
	// The final stage starts from scratch: any other base (an image, or an
	// earlier stage) would ship files the notices do not cover.
	base := ""
	for _, f := range strings.Fields(lines[last])[1:] {
		if !strings.HasPrefix(f, "--") {
			base = f
			break
		}
	}
	if base != "scratch" {
		return fmt.Errorf("the image's final stage is FROM %q, not scratch: whatever that base holds would ship without its notices", base)
	}
	var got []string
	for _, l := range lines[last+1:] {
		u := strings.ToUpper(l)
		if strings.HasPrefix(u, "COPY ") || strings.HasPrefix(u, "ADD ") {
			got = append(got, l)
		}
	}
	if !slices.Equal(got, imageCopies) {
		return fmt.Errorf("the image's final stage copies %q, tools/notices knows %q: check the licenses of what the image ships, "+
			"add their notices and update imageCopies (agent/tools/notices)", got, imageCopies)
	}
	return nil
}

const rule = "================================================================================"
const thin = "--------------------------------------------------------------------------------"

func render(inv inventory, stdFiles []licenseFile, alpine string) string {
	var w strings.Builder
	p := func(format string, a ...any) { fmt.Fprintf(&w, format, a...) }
	p("THIRD-PARTY NOTICES\n\n")
	p("The Cloud.me Test agent is licensed under the Apache License 2.0 (see LICENSE\n")
	p("and NOTICE). Its binaries, deb, rpm, apk and opkg packages and Docker image\n")
	p("contain the third-party software listed below, which is distributed under the\n")
	p("licenses reproduced here.\n\n")
	p("Generated by tools/notices from what every release build links (its GOOS,\n")
	p("GOARCH, build tags and pinned variables); do not edit. Regenerate with\n")
	p("`go run ./tools/notices -targets FILE` in the agent's directory, FILE listing\n")
	p("the release builds.\n\n")
	p("Contents\n\n")
	p("  Go standard library and runtime            every binary\n")
	for _, m := range inv.modules {
		p("  %-42s %s\n", m.path+" "+m.version, linkedInto(inv.builds, m.builds))
	}
	if len(inv.own) > 0 {
		p("  %-42s %s\n", "code copied into the agent's own packages", "see that section")
	}
	p("  %-42s %s\n", "Mozilla CA certificates (ca-certificates)", "Docker image only")
	p("\n")

	section := func(title, sub string, files []licenseFile) {
		p("%s\n%s\n", rule, title)
		if sub != "" {
			p("%s\n", sub)
		}
		for _, f := range files {
			p("%s\n%s\n\n%s\n\n", thin, f.Rel, f.Text)
		}
	}
	section("Go standard library and runtime", "https://go.dev/ -- statically linked into every binary", stdFiles)
	for _, m := range inv.modules {
		section(m.path+" "+m.version, "https://pkg.go.dev/"+m.path+"@"+m.version+" -- linked into "+linkedInto(inv.builds, m.builds), sortedFiles(m.files))
	}
	if len(inv.own) > 0 {
		section("Code copied into the agent's own packages", "", sortedFiles(inv.own))
	}
	ca := strings.TrimRight(strings.NewReplacer("{{ALPINE}}", alpine, "{{PACKAGE}}", caCertsVersion).Replace(caCertsText), "\n")
	mpl, _ := normalize([]byte(mplText))
	section("Mozilla CA certificates (ca-certificates)", "Docker image only", []licenseFile{{Rel: "About this file", Text: ca}, {Rel: "Mozilla Public License 2.0", Text: mpl}})
	return strings.TrimRight(w.String(), "\n") + "\n"
}

// sortedFiles orders license files by depth (module root first), then path.
func sortedFiles(m map[string]licenseFile) []licenseFile {
	out := make([]licenseFile, 0, len(m))
	for _, f := range m {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		di, dj := strings.Count(out[i].Rel, "/"), strings.Count(out[j].Rel, "/")
		if di != dj {
			return di < dj
		}
		return out[i].Rel < out[j].Rel
	})
	return out
}

// flavorNames are the flavors as the notices write them.
var flavorNames = map[string]string{"server": "server", "router": "router", "macos": "macOS"}

// linkedInto says which builds link a module: every build, every build of one
// or more flavors, or, when only some builds of a flavor do, the list.
func linkedInto(all []string, in map[string]bool) string {
	var flavors, whole, got []string
	missing := map[string]bool{} // flavors with a build that does not link it
	for _, b := range all {
		f, _, _ := strings.Cut(b, "-")
		if !slices.Contains(flavors, f) {
			flavors = append(flavors, f)
		}
		if in[b] {
			got = append(got, b)
		} else {
			missing[f] = true
		}
	}
	n := 0 // the builds of the flavors that link it throughout
	for _, f := range flavors {
		if missing[f] {
			continue
		}
		name, ok := flavorNames[f]
		if !ok {
			name = f
		}
		whole = append(whole, name)
		for _, b := range all {
			if strings.HasPrefix(b, f+"-") {
				n++
			}
		}
	}
	switch {
	case len(got) == len(all):
		return "every binary"
	case len(got) == n:
		return strings.Join(whole, " and ") + " builds only"
	}
	return strings.Join(got, ", ")
}

// headingDiff lists the section headings that only one of two notice files has
// (the module list changed), for the -check message.
func headingDiff(old, cur string) string {
	heads := func(s string) map[string]bool {
		m := map[string]bool{}
		ls := strings.Split(s, "\n")
		for i := 0; i+1 < len(ls); i++ {
			if ls[i] == rule {
				m[ls[i+1]] = true
			}
		}
		return m
	}
	o, c := heads(old), heads(cur)
	var lines []string
	for h := range o {
		if !c[h] {
			lines = append(lines, "  - "+h)
		}
	}
	for h := range c {
		if !o[h] {
			lines = append(lines, "  + "+h)
		}
	}
	sort.Strings(lines)
	if len(lines) == 0 {
		return "(the same modules; a license text or the header changed)"
	}
	return strings.Join(lines, "\n")
}
