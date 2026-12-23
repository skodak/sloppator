package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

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

// --stash: everything in that folder, nothing in the home folder.
func TestStash(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	defer func() { stashDir = "" }()
	open := func(args ...string) error {
		rest, err := stashArg(args)
		if err != nil {
			return err
		}
		return withStore(func(_ *config.Config, st *store.Store) error {
			_, err := st.CreateFolder(0, rest[0])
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
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err != nil {
		t.Error(err)
	}
	es, _ := os.ReadDir(home)
	if len(es) != 1 { // a
		t.Errorf("home has %v", es)
	}
	for _, args := range [][]string{{"--stash"}, {"--stash="}, {"--stash", "--web"}} {
		if err := run(args); err == nil || !strings.Contains(err.Error(), "needs a folder") {
			t.Errorf("%v: %v", args, err)
		}
	}
}
