package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// VM is one running QEMU guest.
type VM struct {
	cmd  *exec.Cmd
	Con  *Console
	done chan struct{}
	rd   *os.File // read end of the console pipe
	log  io.Writer
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// startVM boots img. A disk image goes into the run's work directory first (unpacked when it
// is the .gz OpenWrt publishes), so every run starts clean and the shared cache only ever holds
// the checked downloads.
func startVM(tg Target, img, work string, log io.Writer, more ...string) (*VM, error) {
	if tg.Disk {
		disk := filepath.Join(work, "disk.img")
		cp := copyFile
		if strings.HasSuffix(img, ".gz") {
			cp = gunzipTo
		}
		if err := cp(img, disk); err != nil {
			return nil, err
		}
		img = disk
	}
	return launch(exec.Command(tg.QEMU, append(tg.Args(img), more...)...), log)
}

// again starts the same guest once more, with more arguments.
func (v *VM) again(more ...string) (*VM, error) {
	return launch(exec.Command(v.cmd.Path, append(v.cmd.Args[1:len(v.cmd.Args):len(v.cmd.Args)], more...)...), v.log)
}

// launch starts cmd with its standard input and output as the serial console.
// The output goes through a pipe of our own, not StdoutPipe: Wait closes the read
// end of a StdoutPipe as soon as the process has exited, and what the guest said last
// (often the reason for the failure) would be lost when the reader had not yet got it.
// Here the reader runs to the end of the stream, whenever Wait returns.
func launch(cmd *exec.Cmd, log io.Writer) (*VM, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	rd, wr, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout = wr
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		rd.Close()
		wr.Close()
		return nil, err
	}
	wr.Close() // the child has its own copy; the reader sees the end when the child is gone
	v := &VM{cmd: cmd, Con: NewConsole(rd, stdin, log), done: make(chan struct{}), rd: rd, log: log}
	go func() { _ = cmd.Wait(); close(v.done) }()
	return v, nil
}

// Kill ends QEMU at once.
func (v *VM) Kill() { _ = v.cmd.Process.Kill() }

// Stop powers the guest off, killing QEMU after 60 s.
func (v *VM) Stop() {
	_ = v.Con.Send("poweroff\n")
	select {
	case <-v.done:
	case <-time.After(60 * time.Second):
		v.Kill()
		<-v.done
	}
	// The console reads what is left of the output, then reports its end.
	for i := 0; i < 50 && !v.Con.Closed(); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	_ = v.rd.Close()
}
