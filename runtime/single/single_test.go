//go:build unix

package single

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A record lock is not seen by the process that holds it, so other processes hold
// it here: this test binary, started with helperEnv.
const helperEnv = "CMT_TEST_SINGLE" // "<what to do>:<run directory>"

func TestMain(m *testing.M) {
	what, dir, ok := strings.Cut(os.Getenv(helperEnv), ":")
	if !ok {
		os.Exit(m.Run())
	}
	if what == "read" {
		readLock(dir)
	}
	l, err := Hold(context.Background(), dir, 0, nil)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	switch what {
	case "exec", "exec into an agent":
		l.PassOn(true)
	case "exec without":
		l.PassOn(true)
		l.PassOn(false)
	}
	l = nil
	for range 3 {
		runtime.GC() // must not close the file
		time.Sleep(5 * time.Millisecond)
	}
	fmt.Println("holds")
	if what == "exec into an agent" {
		l = nil
		exe, _ := os.Executable()
		_ = syscall.Exec(exe, []string{exe}, []string{helperEnv + "=hold:" + dir})
	}
	if strings.HasPrefix(what, "exec") {
		// A program that knows nothing of the lock, as an older agent.
		_ = syscall.Exec("/bin/sh", []string{"sh", "-c", "echo became; exec sleep 60"}, []string{"PATH=/bin:/usr/bin"})
	}
	time.Sleep(time.Minute)
}

// readLock does what any account may that can read the file: it holds a lock for reading.
func readLock(dir string) {
	f, err := os.Open(filepath.Join(dir, FileName))
	if err == nil {
		err = syscall.FcntlFlock(f.Fd(), syscall.F_SETLK, &syscall.Flock_t{Type: syscall.F_RDLCK})
	}
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fmt.Println("holds")
	time.Sleep(time.Minute)
	runtime.KeepAlive(f)
	os.Exit(0)
}

// holder starts a process that holds dir's lock and waits until it does.
func holder(t *testing.T, what, dir string, lines ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe)
	cmd.Env = append(os.Environ(), helperEnv+"="+what+":"+dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	r := bufio.NewScanner(out)
	for _, want := range append([]string{"holds"}, lines...) {
		if !r.Scan() || r.Text() != want {
			t.Fatalf("the other process says %q, want %q", r.Text(), want)
		}
	}
	return cmd
}

func look(t *testing.T, dir string, running, known bool) {
	t.Helper()
	if r, k := Look(dir); r != running || k != known {
		t.Fatalf("Look = running %v, known %v; want %v, %v", r, k, running, known)
	}
}

func TestOneAtATime(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	look(t, dir, false, false)
	other := holder(t, "hold", dir)
	look(t, dir, true, true)

	var told []int
	start := time.Now()
	if _, err := Hold(t.Context(), dir, 500*time.Millisecond, func(pid int) { told = append(told, pid) }); !errors.Is(err, ErrHeld) {
		t.Fatalf("a second one: %v", err)
	}
	if d := time.Since(start); d < 500*time.Millisecond || len(told) != 1 || told[0] != other.Process.Pid {
		t.Fatalf("after %v, told %v of process %d", d, told, other.Process.Pid)
	}
	look(t, dir, true, true) // asking and trying took nothing from it

	ctx, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	if _, err := Hold(ctx, dir, time.Minute, nil); !errors.Is(err, ErrHeld) {
		t.Fatalf("told to stop while it waits: %v", err)
	}

	// The next one waits for the end of the first, however that comes.
	time.AfterFunc(300*time.Millisecond, func() { _ = other.Process.Kill() })
	if _, err := Hold(t.Context(), dir, 20*time.Second, nil); err != nil {
		t.Fatalf("after its end: %v", err)
	}
}

// What every account of the computer can do keeps no agent from starting: a lock for
// reading, and another name for a file. The next one still waits for the agent, and status
// is told of it.
func TestOnlyAnAgentIsInTheWay(t *testing.T) {
	dir := t.TempDir()
	path, own := filepath.Join(dir, FileName), filepath.Join(dir, ownName)
	for _, f := range []string{path, own} {
		if err := os.WriteFile(f, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(f, f+".2"); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.Stat(own)
	if err != nil {
		t.Fatal(err)
	}
	holder(t, "read", dir)
	look(t, dir, false, true)
	holder(t, "hold", dir) // it says "holds" only when it does
	look(t, dir, true, true)
	if st, err := os.Stat(path); err != nil || st.Mode() != 0o644 {
		t.Errorf("the file for status: %v, %v", st, err)
	}
	if st, err := os.Stat(own); err != nil || st.Mode() != 0o600 || !os.SameFile(st, before) {
		t.Errorf("the file that decides: %v, %v; it is never replaced for its names or rights", st, err)
	}
	told := 0
	if _, err := Hold(t.Context(), dir, 300*time.Millisecond, func(int) { told++ }); !errors.Is(err, ErrHeld) || told != 1 {
		t.Errorf("a second agent: %v, told %d times", err, told)
	}
}

// Of agents that start at the same moment one runs, also while somebody holds a lock for
// reading, and status is told so.
func TestOneOfManyRuns(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for round := range 16 {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, FileName), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if round%2 == 0 {
			holder(t, "read", dir)
		}
		says := make(chan string)
		const many = 6
		for range many {
			cmd := exec.CommandContext(t.Context(), exe)
			cmd.Env = append(os.Environ(), helperEnv+"=hold:"+dir)
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
			go func() {
				line := bufio.NewScanner(out)
				line.Scan()
				says <- line.Text()
			}()
		}
		runs := 0
		for range many {
			switch s := <-says; s {
			case "holds":
				runs++
			case ErrHeld.Error():
			default:
				t.Errorf("round %d: %q", round, s)
			}
		}
		if runs != 1 {
			t.Errorf("round %d: %d agents run", round, runs)
		}
		look(t, dir, true, true)
	}
}

// ENOLCK may only mean that the system's table of locks is full: an agent that holds its
// lock is seen all the same, and its file stays.
func TestARefusalDoesNotHideAnAgent(t *testing.T) {
	dir := t.TempDir()
	holder(t, "hold", dir)
	real := setLock
	t.Cleanup(func() { setLock = real })
	setLock = func(*os.File) error { return syscall.ENOLCK }
	if _, err := Hold(t.Context(), dir, 300*time.Millisecond, nil); !errors.Is(err, ErrHeld) {
		t.Errorf("Hold: %v", err)
	}
	look(t, dir, true, true)
	// Each of the two files is enough to see it.
	if err := os.Rename(filepath.Join(dir, FileName), filepath.Join(dir, "away")); err != nil {
		t.Fatal(err)
	}
	if _, err := Hold(t.Context(), dir, 300*time.Millisecond, nil); !errors.Is(err, ErrHeld) {
		t.Errorf("Hold, by the file that decides alone: %v", err)
	}
	if err := os.Rename(filepath.Join(dir, "away"), filepath.Join(dir, FileName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, ownName)); err != nil {
		t.Fatal(err)
	}
	if _, err := Hold(t.Context(), dir, 300*time.Millisecond, nil); !errors.Is(err, ErrHeld) {
		t.Errorf("Hold, by the file for status alone: %v", err)
	}
}

// A lock the system refuses says nothing about another agent: Hold gives up at once, and
// leaves no file that would say that nothing runs.
func TestALockTheSystemRefuses(t *testing.T) {
	real := setLock
	t.Cleanup(func() { setLock = real })
	for _, no := range []syscall.Errno{syscall.EACCES, syscall.EPERM, syscall.ENOLCK, syscall.EOPNOTSUPP, syscall.EINVAL, syscall.EAGAIN} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, FileName), nil, 0o644); err != nil { // of an earlier run
			t.Fatal(err)
		}
		setLock = func(*os.File) error { return no }
		start := time.Now()
		l, err := Hold(t.Context(), dir, 10*time.Second, func(int) { t.Errorf("%v: says that another one runs", no) })
		if l != nil || !errors.Is(err, no) || errors.Is(err, ErrHeld) || time.Since(start) > 5*time.Second {
			t.Errorf("%v: lock %v, error %v after %v", no, l, err, time.Since(start))
		}
		look(t, dir, false, false)
	}
}

// An agent that cannot have the lock for status runs all the same, and leaves no file that
// would say it does not.
func TestStatusIsNotToldAnythingWrong(t *testing.T) {
	real, n := setLock, 0
	t.Cleanup(func() { setLock = real })
	setLock = func(f *os.File) error {
		if n++; n > 1 { // the first is the one that decides
			return syscall.EACCES
		}
		return real(f)
	}
	dir := t.TempDir()
	if _, err := Hold(t.Context(), dir, 0, nil); err != nil {
		t.Fatal(err)
	}
	look(t, dir, false, false)
}

func TestGoneWithoutAWord(t *testing.T) {
	dir := t.TempDir()
	other := holder(t, "hold", dir)
	_ = other.Process.Kill()
	_ = other.Wait()
	look(t, dir, false, true)
	for name, mode := range map[string]os.FileMode{FileName: 0o644, ownName: 0o600} {
		if st, err := os.Stat(filepath.Join(dir, name)); err != nil || st.Mode() != mode || st.Size() != 0 {
			t.Fatalf("%s: %v, %v", name, st, err)
		}
	}
}

// The launcher becomes another program, and that one is held to be running.
func TestTheLockStaysOverAnExec(t *testing.T) {
	dir := t.TempDir()
	other := holder(t, "exec", dir, "became")
	look(t, dir, true, true)
	if _, err := Hold(t.Context(), dir, 0, nil); !errors.Is(err, ErrHeld) {
		t.Errorf("beside a program that knows nothing of the lock: %v", err)
	}
	_ = other.Process.Kill()
	_ = other.Wait()
	look(t, dir, false, true)

	dir = t.TempDir()
	holder(t, "exec without", dir, "became")
	look(t, dir, false, true)

	// One that knows the lock takes it again, and does not lose it by that.
	dir = t.TempDir()
	holder(t, "exec into an agent", dir, "holds")
	look(t, dir, true, true)
	if _, err := Hold(t.Context(), dir, 0, nil); !errors.Is(err, ErrHeld) {
		t.Errorf("beside the one after an exec: %v", err)
	}
}

// Nobody is led elsewhere. What is in the way at the name for status is replaced; at the
// name that decides it is an error that says nothing about other agents.
func TestAStrangeFile(t *testing.T) {
	for _, name := range []string{FileName, ownName} {
		for what, put := range map[string]func(path, target string) error{
			"a link":      func(path, target string) error { return os.Symlink(target, path) },
			"a FIFO":      func(path, _ string) error { return syscall.Mkfifo(path, 0o644) },
			"a directory": func(path, _ string) error { return os.Mkdir(path, 0o755) },
		} {
			dir := t.TempDir()
			target := filepath.Join(t.TempDir(), "target")
			if err := os.WriteFile(target, []byte("text"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := put(filepath.Join(dir, name), target); err != nil {
				t.Fatal(err)
			}
			look(t, dir, false, false)
			if name == FileName {
				holder(t, "hold", dir)
				look(t, dir, true, true)
			} else if l, err := Hold(t.Context(), dir, time.Minute, nil); l != nil || err == nil || errors.Is(err, ErrHeld) {
				t.Errorf("%s at %s: %v", what, name, err)
			}
			if b, err := os.ReadFile(target); err != nil || string(b) != "text" {
				t.Errorf("%s at %s: the target: %q, %v", what, name, b, err)
			}
		}
	}
	(*Lock)(nil).PassOn(true) // no lock, nothing to pass on
}

// The files of another account, as after a start as root, make way when nobody runs, and
// are respected when somebody does. It takes root to try.
func TestFilesOfAnotherAccount(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	give := func(dir string) {
		t.Helper()
		for _, name := range []string{FileName, ownName} {
			if err := os.Chown(filepath.Join(dir, name), 499, 499); err != nil {
				t.Fatal(err)
			}
		}
	}
	dir := t.TempDir()
	other := holder(t, "hold", dir)
	give(dir)
	told := 0
	if _, err := Hold(t.Context(), dir, 500*time.Millisecond, func(int) { told++ }); !errors.Is(err, ErrHeld) || told != 1 {
		t.Fatalf("while the other account's agent runs: %v, told %d times", err, told)
	}
	look(t, dir, true, true)
	_ = other.Process.Kill()
	_ = other.Wait()
	holder(t, "hold", dir)
	look(t, dir, true, true)
	for _, name := range []string{FileName, ownName} {
		if foreign(filepath.Join(dir, name)) {
			t.Errorf("%s is still the other account's", name)
		}
	}
}
