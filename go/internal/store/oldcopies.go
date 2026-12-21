package store

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// OldCopy is a file the stash keeps from before a change: the database before an
// upgrade (upgrade), config.json before Settings saved it (config.Update). They hold
// what was deleted since, so About lists them and can purge them.
type OldCopy struct {
	Name string // in the stash folder
	What string // what it is, for people
	Size int64
	Time time.Time
}

// oldCopyPatterns are the names of old copies, with what they are.
var oldCopyPatterns = []struct{ glob, what string }{
	{"database.v*.bak", "the database before an upgrade"},
	{"config.json.bak", "the settings before the last change"},
}

// OldCopies lists the old copies in the stash in dir, oldest first.
func OldCopies(dir string) ([]OldCopy, error) {
	var out []OldCopy
	for _, p := range oldCopyPatterns {
		names, err := filepath.Glob(filepath.Join(dir, p.glob))
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			info, err := os.Lstat(n)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			out = append(out, OldCopy{Name: filepath.Base(n), What: p.what, Size: info.Size(), Time: info.ModTime()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out, nil
}

// Compact rewrites the database without the space of what was deleted, where SQLite
// leaves the old content until it is reused: the search index is merged first, which
// drops the words of deleted rows, then VACUUM, then the WAL file is emptied.
func (s *Store) Compact() error {
	for _, q := range []string{`INSERT INTO search (search) VALUES ('optimize')`, `VACUUM`, `PRAGMA wal_checkpoint(TRUNCATE)`} {
		if _, err := s.DB.Exec(q); err != nil {
			return fmt.Errorf("%s: %w", q, err)
		}
	}
	return nil
}

// FreeSpace is the size of the free pages of the database, where SQLite leaves what
// was deleted until the space is reused or Compact runs.
func (s *Store) FreeSpace() (int64, error) {
	var n int64
	err := s.DB.QueryRow(`SELECT (SELECT freelist_count FROM pragma_freelist_count) * (SELECT page_size FROM pragma_page_size)`).Scan(&n)
	return n, err
}

// PurgeOldCopies deletes the old copies in the stash in dir and returns how many.
func PurgeOldCopies(dir string) (int, error) {
	copies, err := OldCopies(dir)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range copies {
		if err := os.Remove(filepath.Join(dir, c.Name)); err != nil && !os.IsNotExist(err) {
			return n, err
		}
		n++
	}
	return n, nil
}
