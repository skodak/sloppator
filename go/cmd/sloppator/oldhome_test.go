package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

func oldHome(t *testing.T, dataDir string) (home string, st *store.Store) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	old := filepath.Join(home, ".migwebui")
	st, err := store.Open(old)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateFolder(0, "Comic"); err != nil {
		t.Fatal(err)
	}
	cfg := `{"endpoint": "http://mac:1",   "data_dir" : "` + strings.ReplaceAll(dataDir, "HOME", home) + `", "sizes": [[512, 512]], "configs": {"default": {"model": "migwebui/x"}}}`
	if err := os.WriteFile(filepath.Join(old, "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return home, st
}

func folders(t *testing.T) (n int) {
	t.Helper()
	if err := withStore(func(_ *config.Config, st *store.Store) error {
		fs, err := st.AllFolders()
		n = len(fs)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMoveOldHome(t *testing.T) {
	for _, dataDir := range []string{"~/.migwebui", "HOME/.migwebui", ""} {
		home, st := oldHome(t, dataDir)
		st.Close()
		if n := folders(t); n != 1 {
			t.Errorf("%q: %d folders after the move", dataDir, n)
		}
		if _, err := os.Stat(filepath.Join(home, ".migwebui")); !os.IsNotExist(err) {
			t.Errorf("%q: old folder: %v", dataDir, err)
		}
		b, _ := os.ReadFile(filepath.Join(home, ".sloppator", "config.json"))
		if s := string(b); !strings.Contains(s, `"http://mac:1",   "data_dir" : "`) || !strings.Contains(s, "migwebui/x") || strings.Contains(s, ".migwebui") {
			t.Errorf("%q: config %s", dataDir, s)
		}
		if n := folders(t); n != 1 { // the second start finds it in place
			t.Errorf("%q: %d folders at the second start", dataDir, n)
		}
	}
}

// While the old program runs, nothing moves.
func TestMoveOldHomeInUse(t *testing.T) {
	home, st := oldHome(t, "~/.migwebui")
	err := withStore(func(*config.Config, *store.Store) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".sloppator")); !os.IsNotExist(err) {
		t.Error("new folder made")
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".migwebui", "config.json")); !strings.Contains(string(b), "~/.migwebui") {
		t.Error("config changed")
	}
	st.Close()
	if n := folders(t); n != 1 {
		t.Errorf("%d folders", n)
	}
}

// An existing new folder wins: the old one is left alone.
func TestMoveOldHomeKeeps(t *testing.T) {
	home, st := oldHome(t, "")
	st.Close()
	folders(t)
	if err := os.Mkdir(filepath.Join(home, ".migwebui"), 0o700); err != nil {
		t.Fatal(err)
	}
	folders(t)
	if _, err := os.Stat(filepath.Join(home, ".migwebui")); err != nil {
		t.Errorf("second old folder touched: %v", err)
	}
}

// --stash: everything in that folder, nothing in the home folder.
func TestStash(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	defer func() { stashDir = "" }()
	if err := os.Mkdir(filepath.Join(home, ".migwebui"), 0o700); err != nil {
		t.Fatal(err)
	}
	open := func(args ...string) error {
		rest, err := stashArg(args)
		if err != nil {
			return err
		}
		return withStore(func(_ *config.Config, st *store.Store) error {
			_, err := st.MakeFolderPath(rest[0])
			return err
		})
	}
	for _, args := range [][]string{{"--stash=~/a/b", "X"}, {"Y", "--stash", filepath.Join(home, "a", "b")}} {
		if err := open(args...); err != nil {
			t.Fatal(args, err)
		}
	}
	dir := filepath.Join(home, "a", "b")
	if n := folders(t); n != 2 || stashDir != dir {
		t.Errorf("%d folders in %s", n, stashDir)
	}
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil || strings.Contains(string(b), "data_dir") {
		t.Errorf("config %s %v", b, err)
	}
	es, _ := os.ReadDir(home)
	if len(es) != 2 { // a and the old folder
		t.Errorf("home has %v", es)
	}
	for _, args := range [][]string{{"--stash"}, {"--stash="}, {"--stash", "--web"}} {
		if err := run(args); err == nil || !strings.Contains(err.Error(), "needs a folder") {
			t.Errorf("%v: %v", args, err)
		}
	}
	// A data_dir left in the file: the old default is harmless, others are refused.
	for dd, ok := range map[string]bool{"~/.sloppator": true, dir: true, "~/pictures": false} {
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"endpoint": "http://mac:1", "data_dir": "`+dd+`", "configs": {"default": {"model": "x"}}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		err := open("--stash="+dir, "X")
		if ok != (err == nil) || !ok && !strings.Contains(err.Error(), "no longer a setting") {
			t.Errorf("data_dir %s: %v", dd, err)
		}
	}
}
