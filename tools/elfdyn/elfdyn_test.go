package elfdyn

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// The targets of the agent's builds, one per ELF class, byte order and machine.
var targets = []struct{ goarch, env string }{
	{"amd64", "GOAMD64=v1"},
	{"arm64", "GOARM64=v8.0"},
	{"arm", "GOARM=7"},
	{"mips", "GOMIPS=softfloat"},
	{"mipsle", "GOMIPS=softfloat"},
	{"mips64", "GOMIPS64=hardfloat"},
	{"mips64le", "GOMIPS64=hardfloat"},
	{"riscv64", "GORISCV64=rva20u64"},
	{"386", "GO386=sse2"},
}

const helloSrc = `package main

import (
	"fmt"
	"os"
)

func main() { fmt.Println("hello", len(os.Args)) }
`

var (
	buildOnce sync.Once
	buildDir  string
	buildErr  error
)

// built returns the directory with a static hello program per target (name: the
// GOARCH), plus amd64-pie, built the way the agent is (CGO_ENABLED=0, -trimpath,
// -s -w).
func built(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("cross builds")
	}
	buildOnce.Do(func() {
		buildDir, buildErr = os.MkdirTemp("", "elfdyn-test-")
		if buildErr != nil {
			return
		}
		src := filepath.Join(buildDir, "src")
		if buildErr = os.MkdirAll(src, 0o755); buildErr != nil {
			return
		}
		if buildErr = os.WriteFile(filepath.Join(src, "go.mod"), []byte("module hello\n\ngo 1.27\n"), 0o644); buildErr != nil {
			return
		}
		if buildErr = os.WriteFile(filepath.Join(src, "main.go"), []byte(helloSrc), 0o644); buildErr != nil {
			return
		}
		build := func(name, goarch, env string, extra ...string) error {
			args := append([]string{"build", "-trimpath", "-ldflags", "-s -w"}, extra...)
			args = append(args, "-o", filepath.Join(buildDir, name), ".")
			cmd := exec.Command("go", args...)
			cmd.Dir = src
			cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+goarch, "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=", env)
			if out, err := cmd.CombinedOutput(); err != nil {
				return &buildError{name, string(out), err}
			}
			return nil
		}
		for _, tg := range targets {
			if buildErr = build(tg.goarch, tg.goarch, tg.env); buildErr != nil {
				return
			}
		}
		buildErr = build("amd64-pie", "amd64", "GOAMD64=v1", "-buildmode=pie")
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return buildDir
}

type buildError struct {
	name, out string
	err       error
}

func (e *buildError) Error() string {
	return "go build " + e.name + ": " + e.err.Error() + "\n" + e.out
}

func TestMain(m *testing.M) {
	code := m.Run()
	if buildDir != "" {
		os.RemoveAll(buildDir)
	}
	os.Exit(code)
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAddEmptyDynamic(t *testing.T) {
	dir := built(t)
	for _, tg := range targets {
		t.Run(tg.goarch, func(t *testing.T) {
			in := read(t, filepath.Join(dir, tg.goarch))
			if err := Check(in); err == nil {
				t.Fatal("Check passes the unpatched static program")
			}
			out, err := AddEmptyDynamic(in)
			if err != nil {
				t.Fatal(err)
			}
			if len(out) != len(in) {
				t.Fatalf("size changed: %d -> %d", len(in), len(out))
			}
			if err := Check(out); err != nil {
				t.Fatal(err)
			}
			again, err := AddEmptyDynamic(in)
			if err != nil || !bytes.Equal(again, out) {
				t.Fatal("the result is not a pure function of the input")
			}
			if _, err := AddEmptyDynamic(out); err == nil {
				t.Fatal("a second AddEmptyDynamic succeeded")
			}
			// Only the first page changes: the ELF header, the program headers and the
			// padding after them.
			for i := range in {
				if in[i] != out[i] && i >= 0x1000 {
					t.Fatalf("byte %#x changed outside the first page", i)
				}
			}
			checkWithDebugElf(t, in, out)
		})
	}
}

// checkWithDebugElf reads both files with debug/elf: the same segments plus one
// PT_DYNAMIC, no interpreter, the same sections, a dynamic array of exactly
// DT_STRTAB (pointing at a NUL byte inside the first PT_LOAD), DT_STRSZ 1 and
// DT_NULL.
func checkWithDebugElf(t *testing.T, in, out []byte) {
	t.Helper()
	fi, err := elf.NewFile(bytes.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	fo, err := elf.NewFile(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if fo.Type != elf.ET_EXEC || fo.Entry != fi.Entry || fo.Machine != fi.Machine {
		t.Fatalf("header changed: %v %#x %v", fo.Type, fo.Entry, fo.Machine)
	}
	if len(fo.Progs) != len(fi.Progs)+1 {
		t.Fatalf("%d program headers, want %d", len(fo.Progs), len(fi.Progs)+1)
	}
	for i, p := range fi.Progs {
		q := fo.Progs[i].ProgHeader
		if i == 0 {
			if q.Type != elf.PT_PHDR || q.Filesz != p.Filesz+uint64(len(fi.Progs[0:1]))*phentsize(fo) {
				t.Fatalf("PT_PHDR %+v", q)
			}
			continue
		}
		if q != p.ProgHeader {
			t.Fatalf("program header %d changed: %+v -> %+v", i, p.ProgHeader, q)
		}
	}
	d := fo.Progs[len(fo.Progs)-1]
	if d.Type != elf.PT_DYNAMIC || d.Flags != elf.PF_R {
		t.Fatalf("new program header %+v", d.ProgHeader)
	}
	for _, p := range fo.Progs {
		if p.Type == elf.PT_INTERP {
			t.Fatal("PT_INTERP")
		}
	}
	if len(fo.Sections) != len(fi.Sections) {
		t.Fatal("sections changed")
	}
	for i, sec := range fi.Sections {
		if fo.Sections[i].SectionHeader != sec.SectionHeader {
			t.Fatalf("section %d changed: %+v -> %+v", i, sec.SectionHeader, fo.Sections[i].SectionHeader)
		}
	}
	raw := make([]byte, d.Filesz)
	if _, err := d.ReadAt(raw, 0); err != nil {
		t.Fatal(err)
	}
	var tags []elf.DynTag
	var strtab uint64
	w := 4
	if fo.Class == elf.ELFCLASS64 {
		w = 8
	}
	for at := 0; at < len(raw); at += 2 * w {
		var tag, val uint64
		if w == 8 {
			tag, val = fo.ByteOrder.Uint64(raw[at:]), fo.ByteOrder.Uint64(raw[at+w:])
		} else {
			tag, val = uint64(fo.ByteOrder.Uint32(raw[at:])), uint64(fo.ByteOrder.Uint32(raw[at+w:]))
		}
		tags = append(tags, elf.DynTag(tag))
		if elf.DynTag(tag) == elf.DT_STRTAB {
			strtab = val
		}
	}
	if len(tags) != 3 || tags[0] != elf.DT_STRTAB || tags[1] != elf.DT_STRSZ || tags[2] != elf.DT_NULL {
		t.Fatalf("dynamic array %v", tags)
	}
	var load *elf.Prog
	for _, p := range fo.Progs {
		if p.Type == elf.PT_LOAD {
			load = p
			break
		}
	}
	off := strtab - (load.Vaddr - load.Off)
	if off >= load.Off+load.Filesz || out[off] != 0 {
		t.Fatalf("DT_STRTAB %#x (offset %#x) is not a NUL byte of the first PT_LOAD", strtab, off)
	}
}

func phentsize(f *elf.File) uint64 {
	if f.Class == elf.ELFCLASS64 {
		return 56
	}
	return 32
}

// TestPatchedRuns runs the patched program for the machine the test runs on.
func TestPatchedRuns(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Fatal("needs Linux: the tests run on the Linux CI hosts")
	}
	dir := built(t)
	out, err := AddEmptyDynamic(read(t, filepath.Join(dir, runtime.GOARCH)))
	if err != nil {
		t.Fatalf("no build for %s (targets lists every architecture the CI hosts have): %v", runtime.GOARCH, err)
	}
	p := filepath.Join(t.TempDir(), "hello")
	if err := os.WriteFile(p, out, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := exec.Command(p, "a", "b").CombinedOutput()
	if err != nil || strings.TrimSpace(string(got)) != "hello 3" {
		t.Fatalf("patched program: %q, %v", got, err)
	}
}

func TestRefuses(t *testing.T) {
	dir := built(t)
	pie := read(t, filepath.Join(dir, "amd64-pie"))
	if _, err := AddEmptyDynamic(pie); err == nil {
		t.Error("a PIE (ET_DYN with an interpreter) was patched")
	}
	if err := Check(pie); err == nil {
		t.Error("Check passes a program with an interpreter")
	}
	if _, err := AddEmptyDynamic([]byte("#!/bin/sh\necho no elf here, but long enough for a header.........\n")); err == nil {
		t.Error("a script was patched")
	}
	in := read(t, filepath.Join(dir, "amd64"))
	// Something in the padding the section header table moves into: refused, not overwritten.
	shoff := binary.LittleEndian.Uint64(in[40:])
	shnum := uint64(binary.LittleEndian.Uint16(in[60:]))
	dirty := bytes.Clone(in)
	dirty[shoff+shnum*64+70] = 1
	if _, err := AddEmptyDynamic(dirty); err == nil || !strings.Contains(err.Error(), "not zero padding") {
		t.Errorf("non-zero padding: %v", err)
	}
	// A section with contents where the new program header goes: refused.
	f, err := elf.NewFile(bytes.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	phoff := binary.LittleEndian.Uint64(in[32:])
	phnum := uint64(binary.LittleEndian.Uint16(in[56:]))
	moved := bytes.Clone(in)
	note := f.Section(".note.go.buildid")
	binary.LittleEndian.PutUint64(moved[shoff+uint64(slices.Index(f.Sections, note))*64+24:], phoff+phnum*56+8)
	if _, err := AddEmptyDynamic(moved); err == nil || !strings.Contains(err.Error(), "in the way") {
		t.Errorf("a section in the way: %v", err)
	}
	// A truncated file.
	if _, err := AddEmptyDynamic(in[:100]); err == nil {
		t.Error("a truncated file was patched")
	}
}

// TestCheckRefusesNeeded: a dynamic array that names a library or a library path
// does not pass.
func TestCheckRefusesNeeded(t *testing.T) {
	dir := built(t)
	out, err := AddEmptyDynamic(read(t, filepath.Join(dir, "amd64")))
	if err != nil {
		t.Fatal(err)
	}
	f, err := elf.NewFile(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	d := f.Progs[len(f.Progs)-1]
	for _, tag := range []elf.DynTag{elf.DT_NEEDED, elf.DT_RPATH, elf.DT_RUNPATH} {
		bad := bytes.Clone(out)
		binary.LittleEndian.PutUint64(bad[d.Off+16:], uint64(tag)) // the DT_STRSZ entry
		if err := Check(bad); err == nil {
			t.Errorf("Check passes a dynamic array with %v", tag)
		}
	}
	noNull := bytes.Clone(out)
	binary.LittleEndian.PutUint64(noNull[d.Off+32:], uint64(elf.DT_STRSZ))
	if err := Check(noNull); err == nil {
		t.Error("Check passes a dynamic array without DT_NULL")
	}
	// ujail reads every entry of the segment, also those after DT_NULL.
	afterNull := bytes.Clone(out)
	binary.LittleEndian.PutUint64(afterNull[d.Off+16:], uint64(elf.DT_NULL))
	binary.LittleEndian.PutUint64(afterNull[d.Off+32:], uint64(elf.DT_NEEDED))
	if err := Check(afterNull); err == nil {
		t.Error("Check passes a DT_NEEDED after DT_NULL")
	}
	// Program headers that point past the end of the file are refused, not read.
	huge := bytes.Clone(out)
	binary.LittleEndian.PutUint64(huge[32:], ^uint64(0)-8)
	if _, err := AddEmptyDynamic(huge); err == nil {
		t.Error("a program header offset near 2^64 was accepted")
	}
	if err := Check(huge); err == nil {
		t.Error("Check accepts a program header offset near 2^64")
	}
}
