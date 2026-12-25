// Package store keeps everything in one SQLite database plus image files:
//
//	<data>/database.sqlite
//	<data>/prompts/<prompt id>/<uuid>.png     (+ <uuid>.thumb.jpg)
//	<data>/sources/<prompt id>/<uuid>.png     (the same)
//	<data>/archives/<archive id>/<uuid>.png   (the same)
//
// The schema is schema.sql. A database made by an older build is upgraded
// when it is opened (upgrade.go), after a backup; one made by a newer build
// is refused.
package store

import (
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

var ErrNotFound = errors.New("not found")

// Store is the open database and the stash it is in.
type Store struct {
	DB  *sql.DB
	Dir string
	New bool // Open has just created the database
}

// Open opens (creating if needed) the database in dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "database.sqlite")
	db, err := sql.Open("sqlite", "file:"+path+
		"?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	var version int // 0 before the schema is there
	err = db.QueryRow(`PRAGMA user_version`).Scan(&version)
	if err == nil {
		err = initSchema(db, path, schema, upgrades)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{DB: db, Dir: dir, New: version == 0}, nil
}

// initSchema creates the schema in an empty database, or runs the upgrade
// steps an existing one still needs.
func initSchema(db *sql.DB, path, schema string, steps []string) error {
	target := firstVersion + len(steps)
	var version, tables, mark int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table'`).Scan(&tables); err != nil {
		return err
	}
	if err := db.QueryRow(`PRAGMA application_id`).Scan(&mark); err != nil {
		return err
	}
	switch {
	case version > 0 && (mark != appID || version < firstVersion):
		return fmt.Errorf("%s: %w; nothing was changed. Start a new stash with --stash=FOLDER, or rename the folder of this one", path, errOldBuild)
	case version == target:
		return nil
	case version == 0 && tables == 0:
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.Exec(schema); err != nil {
			return fmt.Errorf("schema: %w", err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA application_id = %d; PRAGMA user_version = %d`, appID, target)); err != nil {
			return err
		}
		return tx.Commit()
	case version > 0 && version < target:
		return upgrade(db, path, version, steps)
	case version > target:
		return fmt.Errorf("%s was made by a newer sloppator (database version %d, this one knows %d); update sloppator", path, version, target)
	default:
		return fmt.Errorf("%s is not a sloppator database (it has tables but no version)", path)
	}
}

func (s *Store) Close() error { return s.DB.Close() }

// now is the timestamp format used in every table: RFC 3339, UTC.
func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// querier is satisfied by *sql.DB and *sql.Tx.
type querier interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// indexSearch adds text to the full-text index.
func indexSearch(q querier, kind string, refID int64, text string) error {
	_, err := q.Exec(`INSERT INTO search (kind, ref_id, text) VALUES (?, ?, ?)`, kind, refID, text)
	return err
}

// reindexSearch replaces the indexed text of a mutable row (title, name).
func reindexSearch(q querier, kind string, refID int64, text string) error {
	if _, err := q.Exec(`DELETE FROM search WHERE kind = ? AND ref_id = ?`, kind, refID); err != nil {
		return err
	}
	if text == "" {
		return nil
	}
	return indexSearch(q, kind, refID, text)
}
