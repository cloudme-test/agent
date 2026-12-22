package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// execTimeout bounds one command of an -exec-dir run: a test program under
// software emulation of a MIPS CPU is slow.
const execTimeout = 20 * time.Minute

// runExec is the -exec-dir mode: boot the image, bring the network up and run
// the commands of o.probe, with @FILES@/exec/ serving o.execDir (programs and
// data built for the target, such as test binaries). No package and no fake
// center are involved, so no dist is needed. Every command runs, and the run
// fails when any of them exits non-zero.
func runExec(ctx context.Context, o options, tg Target) error {
	if o.probe == "" {
		return errors.New("-exec-dir needs -probe (the commands to run)")
	}
	if st, err := os.Stat(o.execDir); err != nil || !st.IsDir() {
		return fmt.Errorf("-exec-dir %s is not a directory", o.execDir)
	}
	cmds, err := os.ReadFile(o.probe)
	if err != nil {
		return err
	}
	if o.work == "" {
		if o.work, err = os.MkdirTemp("", "owrt-exec-"+o.target+"-"); err != nil {
			return err
		}
		defer os.RemoveAll(o.work)
	}
	var log io.Writer = io.Discard
	if o.logPath != "" {
		f, err := os.Create(o.logPath)
		if err != nil {
			return err
		}
		defer f.Close()
		log = f
	}
	lock, err := parseImageLock(imageLockText)
	if err != nil {
		return err
	}
	im, err := resolveImage(ctx, newHTTPClient(), lock, o.cache, o.series, o.release, o.target, os.Stdout)
	if err != nil {
		return err
	}
	fmt.Println(im)
	img := im.Path

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	files := http.NewServeMux()
	files.Handle("/exec/", http.StripPrefix("/exec/", http.FileServer(http.Dir(o.execDir))))
	fsrv := &http.Server{Handler: files, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = fsrv.Serve(ln) }()
	defer fsrv.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())

	vm, err := startVM(tg, img, o.work, log)
	if err != nil {
		return err
	}
	defer vm.Stop()
	go func() {
		<-ctx.Done()
		vm.Kill()
	}()
	// No packages here: the guest's official feeds point nowhere (feedsURL empty).
	s := &scenario{o: o, tg: tg, vm: vm, filesURL: "http://" + net.JoinHostPort(hostAddr, port)}
	if err := s.boot(); err != nil {
		return err
	}
	if err := s.stepNetwork(); err != nil {
		return err
	}
	var failed []string
	for _, line := range strings.Split(string(cmds), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.ReplaceAll(line, "@FILES@", s.filesURL)
		out, code, err := vm.Con.Run(line, execTimeout)
		fmt.Printf("$ %s\n%s\n[exit %d]\n", line, out, code)
		if err != nil {
			return fmt.Errorf("%s: %w", line, err)
		}
		if code != 0 {
			failed = append(failed, line)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d command(s) failed: %s", len(failed), strings.Join(failed, "; "))
	}
	return nil
}
