package store

import (
	"database/sql"
	"errors"
	"fmt"
	"image/png"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Report is what Examine found in a stash.
type Report struct {
	Folders, Prompts, Revisions, Images, Waiting int

	Problems []string
}

func (r *Report) add(format string, args ...any) {
	r.Problems = append(r.Problems, fmt.Sprintf(format, args...))
}

// Examine looks for damage in the stash in dir and changes nothing, so it may
// run beside the web UI. hasPreset tells whether config.json has a model preset
// of that name. An error means that it could not look at all.
func Examine(dir string, hasPreset func(name string) bool) (*Report, error) {
	path := filepath.Join(dir, "database.sqlite")
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	// The files first: an image saved meanwhile is then in both lists or only
	// in the database, where its file is looked for again.
	files, err := imageFiles(dir, "prompts")
	if err != nil {
		return nil, err
	}
	archived, err := imageFiles(dir, "archives")
	if err != nil {
		return nil, err
	}
	sources, err := imageFiles(dir, "sources")
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", OmitHost: true, Path: path}).String()+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	defer db.Close()

	r := &Report{}
	damage, err := stringList(db, `SELECT integrity_check FROM pragma_integrity_check WHERE integrity_check <> 'ok'`)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for _, d := range damage {
		r.add("database: %s", d)
	}
	var version, mark int
	if err := db.QueryRow(`SELECT user_version, application_id FROM pragma_user_version, pragma_application_id`).Scan(&version, &mark); err != nil {
		return nil, err
	}
	if version > 0 && (mark != appID || version < firstVersion) {
		r.add("database: %v; the rest was not checked", errOldBuild)
		return r, nil
	}
	if version != SchemaVersion {
		r.add("database: version %d, this sloppator has %d (an older one is upgraded at the next start); the rest was not checked", version, SchemaVersion)
		return r, nil
	}
	if err := r.rows(db, hasPreset); err != nil {
		return nil, err
	}
	if err := r.images(db, dir, files, "drips", "prompt"); err != nil {
		return nil, err
	}
	if err := r.images(db, dir, sources, "sources", "prompt"); err != nil {
		return nil, err
	}
	return r, r.images(db, dir, archived, "archive_files", "archive")
}

// Check reads the whole database and tells about the first damage. Examine looks at much more.
func (s *Store) Check() error {
	var found string
	err := s.DB.QueryRow(`PRAGMA integrity_check(1)`).Scan(&found)
	if err == nil && found != "ok" {
		err = errors.New(strings.ReplaceAll(found, "\n", " "))
	}
	return err
}

// words are the columns that hold one of a few words, with the words known. They have no CHECK
// in schema.sql, as a new word would then mean to rebuild the table: it only gets added here.
var words = []struct{ table, column, known string }{
	{"asks", "kind", strings.Join([]string{AskPrompt, AskEdit, AskSong}, " ")},
	{"asks", "task", "write improve describe"},
	{"asks", "outcome", strings.Join([]string{AskWaiting, AskAccepted, AskDiscarded, AskRetried, AskOwn, AskFailed}, " ")},
	{"prompt_revisions", "source", "edit ai describe copy"},
	{"drips", "origin", "generate regenerate redraw edit"},
	{"search", "kind", "revision note drip title folder collection archive archivefile source chat chattitle part"},
	{"folder_presets", "media", mediaWords},
	{"prompts", "media", mediaWords},
	{"drips", "media", mediaWords},
	{"sources", "media", mediaWords},
	{"archive_files", "media", mediaWords},
	{"asks", "media", mediaWords},
}

const mediaWords = "image video audio music speech"

// rows checks what the rows of the database say about each other.
func (r *Report) rows(db *sql.DB, hasPreset func(string) bool) error {
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM folders), (SELECT count(*) FROM prompts),
		(SELECT count(*) FROM prompt_revisions), (SELECT count(*) FROM drips),
		(SELECT count(*) FROM jobs WHERE state = 'queued')`).
		Scan(&r.Folders, &r.Prompts, &r.Revisions, &r.Images, &r.Waiting); err != nil {
		return err
	}
	for _, c := range []struct{ what, query string }{
		{"database: %s", `SELECT "table" || ' row ' || ifnull(rowid, '?') || ' points at a missing row of ' || parent FROM pragma_foreign_key_check`},
		{"folder %s is inside itself, so it is not shown", `WITH RECURSIVE seen(id) AS (SELECT id FROM folders WHERE parent_id IS NULL
			UNION SELECT f.id FROM folders f JOIN seen ON f.parent_id = seen.id)
			SELECT '#' || id || ' ' || name FROM folders WHERE id NOT IN seen`},
		{"waiting job %s: the image it starts from is gone; cancel it", `SELECT '#' || id FROM jobs WHERE state = 'queued'
			AND json_extract(params, '$.source_drip_id') > 0 AND json_extract(params, '$.source_drip_id') NOT IN (SELECT id FROM drips)`},
		{"waiting job %s: a source of it is gone; cancel it", `SELECT '#' || id FROM jobs WHERE state = 'queued' AND lane <> 'chat'
			AND EXISTS (SELECT 1 FROM (SELECT json_extract(params, '$.source_id') AS id UNION ALL SELECT json_extract(params, '$.last_source_id')
				UNION ALL SELECT value FROM json_each(params, '$.picture_source_ids')
				UNION ALL SELECT value FROM json_each(params, '$.video_source_ids')
				UNION ALL SELECT value FROM json_each(params, '$.audio_source_ids')) x WHERE x.id > 0 AND x.id NOT IN (SELECT id FROM sources))`},
		{"search: %s of deleted things in the index; harmless, search leaves them out", `SELECT count(*) || ' ' || kind || ' rows' FROM search
			WHERE CASE kind WHEN 'revision' THEN ref_id NOT IN (SELECT id FROM prompt_revisions)
				WHEN 'note' THEN ref_id NOT IN (SELECT id FROM prompt_revisions)
				WHEN 'drip' THEN ref_id NOT IN (SELECT id FROM drips)
				WHEN 'title' THEN ref_id NOT IN (SELECT id FROM prompts)
				WHEN 'folder' THEN ref_id NOT IN (SELECT id FROM folders)
				WHEN 'collection' THEN ref_id NOT IN (SELECT id FROM collections)
				WHEN 'archive' THEN ref_id NOT IN (SELECT id FROM archives)
				WHEN 'source' THEN ref_id NOT IN (SELECT id FROM sources)
				WHEN 'archivefile' THEN ref_id NOT IN (SELECT id FROM archive_files)
				WHEN 'part' THEN ref_id NOT IN (SELECT id FROM prompt_parts)
				WHEN 'chat' THEN ref_id NOT IN (SELECT id FROM chat_messages)
				WHEN 'chattitle' THEN ref_id NOT IN (SELECT id FROM chats) END
			GROUP BY kind`},
		{"search: %s not in the index, so search does not find them", `SELECT n || ' ' || what FROM (
			SELECT count(*) AS n, 'revisions' AS what FROM prompt_revisions WHERE text <> ''
				AND id NOT IN (SELECT ref_id FROM search WHERE kind = 'revision')
			UNION ALL SELECT count(*), 'notes of revisions' FROM prompt_revisions WHERE note <> ''
				AND id NOT IN (SELECT ref_id FROM search WHERE kind = 'note')
			UNION ALL SELECT count(*), 'folder names' FROM folders WHERE id NOT IN (SELECT ref_id FROM search WHERE kind = 'folder')
			UNION ALL SELECT count(*), 'names of archive items' FROM archive_files WHERE name <> ''
				AND id NOT IN (SELECT ref_id FROM search WHERE kind = 'archivefile')
			UNION ALL SELECT count(*), 'names of source media' FROM sources WHERE name || label <> ''
				AND id NOT IN (SELECT ref_id FROM search WHERE kind = 'source')
			UNION ALL SELECT count(*), 'chat messages' FROM chat_messages WHERE text <> ''
				AND id NOT IN (SELECT ref_id FROM search WHERE kind = 'chat'))
			WHERE n > 0`},
		{"prompt %s has no part, so it cannot be opened", `SELECT '#' || id FROM prompts WHERE id NOT IN (SELECT prompt_id FROM prompt_parts)`},
		{"revision %s belongs to the part of another prompt", `SELECT '#' || v.id FROM prompt_revisions v JOIN prompt_parts t ON t.id = v.part_id WHERE t.prompt_id <> v.prompt_id`},
		{"waiting job %s: its revision is gone; cancel it", `SELECT '#' || id FROM jobs WHERE state = 'queued'
			AND json_extract(params, '$.revision_id') NOT IN (SELECT id FROM prompt_revisions)`},
	} {
		found, err := stringList(db, c.query)
		if err != nil {
			return err
		}
		for _, f := range found {
			r.add(c.what, f)
		}
	}

	for _, w := range words {
		found, err := stringList(db, `SELECT count(*) || ' × "' || ifnull(`+w.column+`, '') || '"' FROM `+w.table+`
			WHERE instr(' `+w.known+` ', ' ' || `+w.column+` || ' ') = 0 GROUP BY `+w.column)
		if err != nil {
			return err
		}
		for _, f := range found {
			r.add("database: unknown word in %s.%s: %s; a bug of sloppator, please report it", w.table, w.column, f)
		}
	}

	rows, err := db.Query(`SELECT 'folder ' || f.name, p.preset_name FROM folder_presets p JOIN folders f ON f.id = p.folder_id
		UNION ALL SELECT 'prompt #' || id, preset_name FROM prompts WHERE preset_name <> ''
		UNION ALL SELECT 'waiting job #' || id, json_extract(params, '$.preset_name') FROM jobs
			WHERE state = 'queued' AND json_extract(params, '$.preset_name') <> ''`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var what, name string
		if err := rows.Scan(&what, &name); err != nil {
			return err
		}
		if !hasPreset(name) {
			r.add("%s uses the model preset %q, which is not in Settings", what, name)
		}
	}
	return rows.Err()
}

// imageFiles lists the files under top (prompts/, sources/ or archives/), as the rows name them.
func imageFiles(dir, top string) (map[string]time.Time, error) {
	files := map[string]time.Time{}
	err := filepath.WalkDir(filepath.Join(dir, top), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == ".DS_Store" {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // deleted meanwhile, or no images yet
			}
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if fi, err := d.Info(); err == nil {
			files[filepath.ToSlash(rel)] = fi.ModTime()
		}
		return nil
	})
	return files, err
}

// images compares the pictures of a table (images, archive_files) with the files
// on the disk; owner names what a file without a row belongs to.
func (r *Report) images(db *sql.DB, dir string, files map[string]time.Time, table, owner string) error {
	names, err := stringList(db, `SELECT file FROM `+table+` WHERE file <> '' ORDER BY id`)
	if err != nil {
		return err
	}
	for _, name := range names {
		thumb := ThumbFile(name)
		for _, f := range allFiles(name) {
			delete(files, f)
		}
		abs := filepath.Join(dir, filepath.FromSlash(name))
		for _, f := range frameFiles(abs) {
			delete(files, path.Join(path.Dir(name), filepath.Base(f)))
		}
		pngErr := checkPNG(StillFile(abs))
		if pngErr == nil && StillFile(abs) != abs {
			_, pngErr = os.Stat(abs) // a video
		}
		_, thumbErr := os.Stat(ThumbFile(abs))
		if pngErr == nil && thumbErr == nil {
			continue
		}
		var still bool // not deleted meanwhile
		if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM `+table+` WHERE file = ?)`, name).Scan(&still); err != nil {
			return err
		}
		switch {
		case !still:
		case errors.Is(pngErr, fs.ErrNotExist):
			r.add("%s is missing", name)
		case pngErr != nil:
			r.add("%s cannot be read: %v", name, pngErr)
		default:
			r.add("%s is missing", thumb)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if time.Since(files[name]) < time.Minute {
			continue // perhaps being saved just now
		}
		if strings.HasPrefix(filepath.Base(name), ".tmp-") {
			r.add("%s is left from an interrupted save; it can be deleted", name)
		} else {
			r.add("%s belongs to no %s", name, owner)
		}
	}
	return nil
}

func checkPNG(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = png.DecodeConfig(f)
	return err
}
