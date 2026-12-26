package logfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "agent.log")
	w, err := Open(p, 100)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Repeat("x", 39) + "\n"
	for i := 0; i < 10; i++ {
		if _, err := w.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	_ = w.Close()
	cur, _ := os.Stat(p)
	old, err := os.Stat(p + ".1")
	if err != nil || cur.Size() > 100 || old.Size() > 100 {
		t.Fatalf("sizes: cur=%v old=%v err=%v", cur.Size(), old, err)
	}
	w2, _ := Open(p, 100) // reopen appends and keeps counting
	_, _ = w2.Write([]byte(line))
	_ = w2.Close()
	cur2, _ := os.Stat(p)
	if cur2.Size() != cur.Size()+40 && cur2.Size() != 40 {
		t.Fatalf("reopen size %d", cur2.Size())
	}
}

// The file cannot be opened just when it is rotated (here because its directory is gone for a moment): the log goes on with
// the first line that can be written, and the older part is not rotated away once more.
func TestTheLogGoesOnAfterAFailedRotation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	p := filepath.Join(dir, "agent.log")
	w, err := Open(p, 100)
	if err != nil {
		t.Fatal(err)
	}
	line := []byte(strings.Repeat("x", 39) + "\n")
	for range 2 {
		if _, err := w.Write(line); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(dir, dir+".away"); err != nil {
		t.Fatal(err)
	}
	// A long line asks for the rotation; the short ones after it would still have fitted into the old file.
	short := []byte("short\n")
	for _, l := range [][]byte{line, short, short} {
		if _, err := w.Write(l); err == nil {
			t.Fatal("a line was written to a file that cannot be opened")
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p+".1", []byte("older\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if n, err := w.Write(short); err != nil || n != len(short) {
		t.Fatalf("after it can be opened again: %d, %v", n, err)
	}
	if b, _ := os.ReadFile(p); string(b) != string(short) {
		t.Fatalf("log %q", b)
	}
	if b, _ := os.ReadFile(p + ".1"); string(b) != "older\n" {
		t.Fatalf("the older part is now %q", b)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}
