package safefile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.json")
	for _, text := range []string{"one", "two, longer", ""} {
		if err := Write(f, []byte(text)); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(f); err != nil || string(b) != text {
			t.Errorf("%q %v", b, err)
		}
	}
	if fi, err := os.Stat(f); err != nil || fi.Mode().Perm() != 0o600 {
		t.Error(fi.Mode(), err)
	}
	if err := Write(filepath.Join(dir, "no", "b"), nil); err == nil {
		t.Error("no folder, no error")
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Errorf("left behind: %v", es)
	}
}
