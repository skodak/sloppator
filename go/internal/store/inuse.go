package store

import (
	"database/sql"
	"path/filepath"
	"strings"
)

// InUse tells whether another program has the database of a stash open. Leaving WAL needs it alone, which is
// how that shows; Open goes back to WAL.
func InUse(dir string) bool {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "database.sqlite")+"?mode=rw&_pragma=busy_timeout(500)")
	if err != nil {
		return false
	}
	defer db.Close()
	var mode string
	err = db.QueryRow(`PRAGMA journal_mode = DELETE`).Scan(&mode)
	return err != nil && (strings.Contains(err.Error(), "locked") || strings.Contains(err.Error(), "BUSY"))
}
