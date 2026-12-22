// Command cmt-elfdyn gives static agent executables the empty dynamic segment the
// ujail of OpenWrt 21.02 and 22.03 needs to start them (package elfdyn). The
// router builds of a release get it right after go build; the packaging tests'
// builds use this command for the same step.
//
//	cmt-elfdyn FILE...          add the segment to every FILE, in place
//	cmt-elfdyn -check FILE...   exit 1 unless every FILE has it
//
// A FILE is replaced only after the whole result has been written next to it, and
// keeps its mode. Exit status: 0 done, 1 a FILE failed, 2 bad usage.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"go.cloud.me/test-agent/tools/elfdyn"
)

func main() {
	check := flag.Bool("check", false, "only check that every FILE has the empty dynamic segment")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: cmt-elfdyn [-check] FILE...")
	}
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	fail := false
	for _, f := range flag.Args() {
		var err error
		if *check {
			err = checkFile(f)
		} else {
			err = patchFile(f)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "cmt-elfdyn: %s: %v\n", f, err)
			fail = true
		}
	}
	if fail {
		os.Exit(1)
	}
}

func checkFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return elfdyn.Check(b)
}

func patchFile(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	out, err := elfdyn.AddEmptyDynamic(b)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".elfdyn-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(out)
	if err == nil {
		err = tmp.Chmod(st.Mode().Perm())
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}
