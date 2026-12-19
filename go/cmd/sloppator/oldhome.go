package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/skodak/sloppator/go/internal/config"
)

// oldName is what this program was called until December 2026.
const oldName = "migwebui"

// moveOldHome renames the old program's folder, ~/.migwebui, to the new one
// if that does not exist yet. Nothing is copied or deleted.
func moveOldHome() error {
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	old := filepath.Join(filepath.Dir(dir), "."+oldName)
	if _, err := os.Stat(old); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if _, err := os.Lstat(dir); err == nil {
		return nil // moved already, or both are in use on purpose
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := notInUse(filepath.Join(old, "database.sqlite")); err != nil {
		return err
	}
	// The config first: should the rename not happen, the next start does it.
	if err := fixDataDir(filepath.Join(old, "config.json"), old, dir); err != nil {
		return err
	}
	if err := os.Rename(old, dir); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "%s is now called sloppator: moved %s to %s\n", oldName, old, dir)
	return nil
}

// notInUse fails while another process has the database open: it would go on
// writing to the old place. SQLite leaves WAL mode only for its last user,
// so asking for that is the test; opening the store turns WAL on again.
func notInUse(path string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(1000)")
	if err != nil {
		return err
	}
	defer db.Close()
	var mode string
	if err := db.QueryRow(`PRAGMA journal_mode = DELETE`).Scan(&mode); err != nil || mode != "delete" {
		return fmt.Errorf("%s is still running (or something else has %s open): stop it, then start sloppator again; nothing was changed", oldName, path)
	}
	return nil
}

// fixDataDir points a data_dir in the old folder to the new one, leaving the
// rest of the file as the user wrote it.
func fixDataDir(file, old, dir string) error {
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	re := regexp.MustCompile(`("data_dir"\s*:\s*")(~/\.` + oldName + `|` + regexp.QuoteMeta(old) + `)(["/])`)
	out := re.ReplaceAllFunc(b, func(m []byte) []byte {
		p := re.FindSubmatch(m)
		to := "~/" + filepath.Base(dir)
		if p[2][0] != '~' {
			to = dir
		}
		return []byte(string(p[1]) + to + string(p[3]))
	})
	if string(out) == string(b) {
		return nil
	}
	tmp := file + ".new"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}
