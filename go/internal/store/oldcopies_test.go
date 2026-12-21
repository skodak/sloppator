package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOldCopies(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"database.sqlite", "database.v8-20261221-125027.451.bak", "database.v9-20261221-172058.337.bak", "config.json", "config.json.bak", "other.bak"} {
		os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600)
	}
	os.Mkdir(filepath.Join(dir, "database.v1-dir.bak"), 0o700)
	got, err := OldCopies(dir)
	if err != nil || len(got) != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	if n, err := PurgeOldCopies(dir); n != 3 || err != nil {
		t.Fatal(n, err)
	}
	for _, n := range []string{"database.sqlite", "config.json", "other.bak", "database.v1-dir.bak"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
	if got, _ := OldCopies(dir); len(got) != 0 {
		t.Errorf("left %+v", got)
	}
}

func TestCompact(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, _, _ := st.CreatePrompt(f.ID, "zebraquokka secret words", "edit")
	if err := st.DeletePrompt(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.Compact(); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"database.sqlite", "database.sqlite-wal"} {
		b, _ := os.ReadFile(filepath.Join(st.Dir, n))
		if strings.Contains(string(b), "zebraquokka") {
			t.Errorf("deleted text left in %s", n)
		}
	}
}
