package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Folder is one node of the folder tree.
type Folder struct {
	ID         int64
	ParentID   sql.NullInt64
	Position   int
	Name       string
	ConfigName sql.NullString
}

// ValidName reports whether s is a valid folder name: one line of any text, without
// the slash that stands between the names of a path.
func ValidName(s string) bool {
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= 64 && s == strings.TrimSpace(s) &&
		!strings.Contains(s, "/") && !strings.ContainsFunc(s, unicode.IsControl)
}

// SplitPath splits "a/b/c" into validated segments. A leading or trailing
// slash is allowed; empty segments in the middle are not.
func SplitPath(path string) ([]string, error) {
	p := strings.Trim(path, "/")
	if p == "" {
		return nil, fmt.Errorf("empty folder path")
	}
	segs := strings.Split(p, "/")
	for _, s := range segs {
		if !ValidName(s) {
			return nil, fmt.Errorf("bad folder name %q in %q: %w", s, path, ErrBadName)
		}
	}
	return segs, nil
}

const folderCols = `id, parent_id, position, name, config_name`

func scanFolder(r interface{ Scan(...any) error }) (Folder, error) {
	var f Folder
	err := r.Scan(&f.ID, &f.ParentID, &f.Position, &f.Name, &f.ConfigName)
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrNotFound
	}
	return f, err
}

func childFolder(q querier, parent sql.NullInt64, name string) (Folder, error) {
	return scanFolder(q.QueryRow(`SELECT `+folderCols+` FROM folders
		WHERE ifnull(parent_id, 0) = ifnull(?, 0) AND name = ? COLLATE NOCASE`, parent, name))
}

// FolderByPath resolves "a/b/c" (names compared ignoring case).
func (s *Store) FolderByPath(path string) (Folder, error) {
	segs, err := SplitPath(path)
	if err != nil {
		return Folder{}, err
	}
	var f Folder
	for _, name := range segs {
		f, err = childFolder(s.DB, nullID(f.ID), name)
		if errors.Is(err, ErrNotFound) {
			return Folder{}, fmt.Errorf("folder %q: %w", path, ErrNotFound)
		}
		if err != nil {
			return Folder{}, err
		}
	}
	return f, nil
}

// MakeFolderPath creates the folders of path that do not exist yet (like
// mkdir -p) and returns the last one.
func (s *Store) MakeFolderPath(path string) (Folder, error) {
	segs, err := SplitPath(path)
	if err != nil {
		return Folder{}, err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return Folder{}, err
	}
	defer tx.Rollback()
	var f Folder
	for _, name := range segs {
		parent := nullID(f.ID)
		f, err = childFolder(tx, parent, name)
		if errors.Is(err, ErrNotFound) {
			f, err = createFolder(tx, parent, name)
		}
		if err != nil {
			return Folder{}, err
		}
	}
	return f, tx.Commit()
}

func createFolder(tx querier, parent sql.NullInt64, name string) (Folder, error) {
	var pos int
	if err := tx.QueryRow(`SELECT ifnull(max(position), -1) + 1 FROM folders
		WHERE ifnull(parent_id, 0) = ifnull(?, 0)`, parent).Scan(&pos); err != nil {
		return Folder{}, err
	}
	t := now()
	res, err := tx.Exec(`INSERT INTO folders (parent_id, position, name, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)`, parent, pos, name, t, t)
	if err != nil {
		return Folder{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Folder{}, err
	}
	if err := indexSearch(tx, "folder", id, name); err != nil {
		return Folder{}, err
	}
	return Folder{ID: id, ParentID: parent, Position: pos, Name: name}, nil
}

// ChildFolders lists the folders directly under parent (0 = top level) in
// their manual order.
func (s *Store) ChildFolders(parent int64) ([]Folder, error) {
	rows, err := s.DB.Query(`SELECT `+folderCols+` FROM folders
		WHERE ifnull(parent_id, 0) = ? ORDER BY position, id`, parent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Folder
	for rows.Next() {
		f, err := scanFolder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// AllFolders lists every folder, each parent's children in their manual
// order (callers build the tree from ParentID).
func (s *Store) AllFolders() ([]Folder, error) {
	rows, err := s.DB.Query(`SELECT ` + folderCols + ` FROM folders ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Folder
	for rows.Next() {
		f, err := scanFolder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// FolderPath returns the full "a/b/c" path of a folder.
func (s *Store) FolderPath(id int64) (string, error) {
	var segs []string
	for id != 0 {
		f, err := scanFolder(s.DB.QueryRow(`SELECT `+folderCols+` FROM folders WHERE id = ?`, id))
		if err != nil {
			return "", err
		}
		segs = append([]string{f.Name}, segs...)
		id = f.ParentID.Int64
	}
	return strings.Join(segs, "/"), nil
}

// nullID maps 0 (no folder / top level) to SQL NULL.
func nullID(id int64) sql.NullInt64 { return sql.NullInt64{Int64: id, Valid: id != 0} }

// ErrNameTaken is returned when a sibling folder already has the name.
var ErrNameTaken = errors.New("a folder with that name is already there")

// ErrBadName is returned for a name that is not a ValidName.
var ErrBadName = errors.New("a folder name has 1 to 64 characters and no slash")

// Folder returns one folder.
func (s *Store) Folder(id int64) (Folder, error) {
	return scanFolder(s.DB.QueryRow(`SELECT `+folderCols+` FROM folders WHERE id = ?`, id))
}

// nameFree reports an error unless name is free under parent (except for
// the folder self, which may keep its own name with another case).
func nameFree(q querier, parent sql.NullInt64, name string, self int64) error {
	f, err := childFolder(q, parent, name)
	switch {
	case errors.Is(err, ErrNotFound):
		return nil
	case err != nil:
		return err
	case f.ID == self:
		return nil
	}
	return ErrNameTaken
}

// CreateFolder appends a folder named name under parent (0 = top level).
func (s *Store) CreateFolder(parent int64, name string) (Folder, error) {
	if !ValidName(name) {
		return Folder{}, ErrBadName
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return Folder{}, err
	}
	defer tx.Rollback()
	if parent != 0 {
		if _, err := scanFolder(tx.QueryRow(`SELECT `+folderCols+` FROM folders WHERE id = ?`, parent)); err != nil {
			return Folder{}, err
		}
	}
	if err := nameFree(tx, nullID(parent), name, 0); err != nil {
		return Folder{}, err
	}
	f, err := createFolder(tx, nullID(parent), name)
	if err != nil {
		return Folder{}, err
	}
	return f, tx.Commit()
}

// UpdateFolder renames a folder and sets its config name ("" = inherit).
func (s *Store) UpdateFolder(id int64, name, configName string) error {
	if !ValidName(name) {
		return ErrBadName
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	f, err := scanFolder(tx.QueryRow(`SELECT `+folderCols+` FROM folders WHERE id = ?`, id))
	if err != nil {
		return err
	}
	if err := nameFree(tx, f.ParentID, name, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE folders SET name = ?, config_name = ?, updated_at = ? WHERE id = ?`,
		name, nullString(configName), now(), id); err != nil {
		return err
	}
	if err := reindexSearch(tx, "folder", id, name); err != nil {
		return err
	}
	return tx.Commit()
}

// MoveFolder puts a folder under parent (0 = top level) at index among its
// new siblings. A folder cannot go inside itself.
func (s *Store) MoveFolder(id, parent int64, index int) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	f, err := scanFolder(tx.QueryRow(`SELECT `+folderCols+` FROM folders WHERE id = ?`, id))
	if err != nil {
		return err
	}
	for p := parent; p != 0; {
		if p == id {
			return errors.New("a folder cannot go inside itself")
		}
		up, err := scanFolder(tx.QueryRow(`SELECT `+folderCols+` FROM folders WHERE id = ?`, p))
		if err != nil {
			return err
		}
		p = up.ParentID.Int64
	}
	if err := nameFree(tx, nullID(parent), f.Name, id); err != nil {
		return err
	}
	ids, err := idList(tx, `SELECT id FROM folders WHERE ifnull(parent_id, 0) = ? AND id <> ? ORDER BY position, id`, parent, id)
	if err != nil {
		return err
	}
	ids = insertAt(ids, index, id)
	if _, err := tx.Exec(`UPDATE folders SET parent_id = ?, updated_at = ? WHERE id = ?`, nullID(parent), now(), id); err != nil {
		return err
	}
	if err := renumber(tx, "folders", ids); err != nil {
		return err
	}
	return tx.Commit()
}

// Contents counts what deleting a folder takes with it.
type Contents struct {
	Folders, Prompts, Images int
	Collections              int
	Archives, ArchiveFiles   int // archives and the pictures in them
	// Placed is how many of the images are in collections that stay.
	Placed int
}

// subtreeCTE selects the folder ?1 and every folder below it as sub(id).
const subtreeCTE = `WITH RECURSIVE sub(id) AS (
		SELECT ?1 UNION ALL SELECT f.id FROM folders f JOIN sub ON f.parent_id = sub.id)`

// FolderContents counts the folders (not counting id itself), prompts and
// images in and below a folder.
func (s *Store) FolderContents(id int64) (Contents, error) {
	var c Contents
	err := s.DB.QueryRow(subtreeCTE+` SELECT
		(SELECT count(*) - 1 FROM sub),
		(SELECT count(*) FROM prompts WHERE folder_id IN sub),
		(SELECT count(*) FROM images WHERE prompt_id IN (SELECT id FROM prompts WHERE folder_id IN sub)),
		(SELECT count(*) FROM collections WHERE folder_id IN sub),
		(SELECT count(*) FROM archives WHERE folder_id IN sub),
		(SELECT count(*) FROM archive_files WHERE archive_id IN (SELECT id FROM archives WHERE folder_id IN sub)),
		(SELECT count(DISTINCT ci.image_id) FROM collection_images ci
			JOIN images i ON i.id = ci.image_id JOIN prompts p ON p.id = i.prompt_id
			JOIN collections c ON c.id = ci.collection_id
			WHERE p.folder_id IN sub AND c.folder_id NOT IN sub)`,
		id).Scan(&c.Folders, &c.Prompts, &c.Images, &c.Collections, &c.Archives, &c.ArchiveFiles, &c.Placed)
	return c, err
}

// DeleteFolder deletes a folder with everything in it, image and archive files included.
func (s *Store) DeleteFolder(id int64) error {
	if _, err := s.Folder(id); err != nil {
		return err
	}
	return s.deleteWithImages(subtreeCTE+` SELECT file FROM images
		WHERE prompt_id IN (SELECT id FROM prompts WHERE folder_id IN sub)
		UNION ALL SELECT file FROM archive_files WHERE archive_id IN (SELECT id FROM archives WHERE folder_id IN sub)`, id, func(tx querier) error {
		for _, q := range []string{
			subtreeCTE + ` DELETE FROM search WHERE kind = 'image' AND ref_id IN
				(SELECT id FROM images WHERE prompt_id IN (SELECT id FROM prompts WHERE folder_id IN sub))`,
			subtreeCTE + ` DELETE FROM search WHERE kind IN ('version', 'note') AND ref_id IN
				(SELECT id FROM prompt_versions WHERE prompt_id IN (SELECT id FROM prompts WHERE folder_id IN sub))`,
			subtreeCTE + ` DELETE FROM search WHERE kind = 'title' AND ref_id IN
				(SELECT id FROM prompts WHERE folder_id IN sub)`,
			subtreeCTE + ` DELETE FROM search WHERE kind = 'collection' AND ref_id IN
				(SELECT id FROM collections WHERE folder_id IN sub)`,
			subtreeCTE + ` DELETE FROM search WHERE kind = 'archive' AND ref_id IN
				(SELECT id FROM archives WHERE folder_id IN sub)`,
			subtreeCTE + ` DELETE FROM search WHERE kind = 'archivefile' AND ref_id IN
				(SELECT id FROM archive_files WHERE archive_id IN (SELECT id FROM archives WHERE folder_id IN sub))`,
			subtreeCTE + ` DELETE FROM search WHERE kind = 'folder' AND ref_id IN sub`,
			`DELETE FROM folders WHERE id = ?1`,
		} {
			if _, err := tx.Exec(q, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// deleteWithImages lists image files with listQ, runs del in a transaction,
// and removes the files once the rows are gone.
func (s *Store) deleteWithImages(listQ string, arg any, del func(querier) error) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	files, err := stringList(tx, listQ, arg)
	if err != nil {
		return err
	}
	if err := del(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, f := range files {
		abs := filepath.Join(s.Dir, filepath.FromSlash(f))
		os.Remove(abs)
		os.Remove(ThumbFile(abs))
		if strings.HasPrefix(f, "archive/") {
			os.Remove(filepath.Dir(abs)) // the archive's folder, once empty
		}
	}
	return nil
}

// FolderCounts are what a folder row shows, for the folder itself only
// (the tree view adds up its children).
type FolderCounts struct {
	Unseen int
}

// AllFolderCounts returns the direct counts of every folder that has any.
func (s *Store) AllFolderCounts() (map[int64]FolderCounts, error) {
	rows, err := s.DB.Query(`SELECT p.folder_id, count(*) FROM images i JOIN prompts p ON p.id = i.prompt_id
		WHERE i.seen = 0 GROUP BY p.folder_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]FolderCounts{}
	for rows.Next() {
		var id int64
		var c FolderCounts
		if err := rows.Scan(&id, &c.Unseen); err != nil {
			return nil, err
		}
		if c != (FolderCounts{}) {
			out[id] = c
		}
	}
	return out, rows.Err()
}

func idList(q querier, query string, args ...any) ([]int64, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func stringList(q querier, query string, args ...any) ([]string, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// insertAt inserts id into ids at index, clamped to the ends.
func insertAt[T any](ids []T, index int, id T) []T {
	index = max(0, min(index, len(ids)))
	return append(ids[:index], append([]T{id}, ids[index:]...)...)
}

// renumber sets position = order in ids.
func renumber(tx querier, table string, ids []int64) error {
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE `+table+` SET position = ? WHERE id = ?`, i, id); err != nil {
			return err
		}
	}
	return nil
}

func nullString(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }
