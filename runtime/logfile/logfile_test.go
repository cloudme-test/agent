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
