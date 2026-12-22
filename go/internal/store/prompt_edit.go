package store

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

// CreateEmptyPrompt appends a prompt with no text yet (no versions).
func (s *Store) CreateEmptyPrompt(folderID int64) (Prompt, error) {
	if _, err := s.Folder(folderID); err != nil {
		return Prompt{}, err
	}
	pos, err := nextPosition(s.DB, folderID)
	if err != nil {
		return Prompt{}, err
	}
	t := now()
	res, err := s.DB.Exec(`INSERT INTO prompts (folder_id, position, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		folderID, pos, t, t)
	if err != nil {
		return Prompt{}, err
	}
	id, err := res.LastInsertId()
	return Prompt{ID: id, FolderID: folderID, Position: pos, Kind: KindGenerate}, err
}

// latestText is the prompt's current version text ("" with no version).
func latestText(q querier, promptID int64) (string, bool, error) {
	v, err := latestVersion(q, promptID)
	if errors.Is(err, ErrNotFound) {
		return "", false, nil
	}
	return v.Text, err == nil, err
}

// SaveDraft stores the editor text as the prompt's draft; text equal to the
// current version clears the draft. dirty reports whether a draft remains.
func (s *Store) SaveDraft(promptID int64, text string) (dirty bool, err error) {
	latest, _, err := latestText(s.DB, promptID)
	if err != nil {
		return false, err
	}
	dirty = text != latest
	res, err := s.DB.Exec(`UPDATE prompts SET draft_text = ? WHERE id = ?`, nullStringIf(text, dirty), promptID)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, ErrNotFound
	}
	return dirty, nil
}

// DiscardDraft drops a prompt's draft and returns the current version's
// text, which the editor goes back to.
func (s *Store) DiscardDraft(promptID int64) (string, error) {
	latest, _, err := latestText(s.DB, promptID)
	if err != nil {
		return "", err
	}
	res, err := s.DB.Exec(`UPDATE prompts SET draft_text = NULL WHERE id = ?`, promptID)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return latest, nil
}

func nullStringIf(s string, valid bool) any {
	if !valid {
		return nil
	}
	return s
}

// SaveText makes text the prompt's new version (unless it is the current one
// already) and clears the draft. created reports whether a version was added.
func (s *Store) SaveText(promptID int64, text, source, note string) (v Version, created bool, err error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Version{}, false, err
	}
	defer tx.Rollback()
	if v, created, err = saveText(tx, promptID, text, source, note); err != nil {
		return Version{}, false, err
	}
	return v, created, tx.Commit()
}

func saveText(tx querier, promptID int64, text, source, note string) (v Version, created bool, err error) {
	p, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, promptID))
	if err != nil {
		return Version{}, false, err
	}
	cur, err := latestVersion(tx, promptID)
	switch {
	case p.Edits() && errors.Is(err, ErrNotFound):
		return Version{}, false, errors.New("choose the image to edit first")
	case err == nil && cur.Text == text:
		v = cur
	case err == nil || errors.Is(err, ErrNotFound):
		if v, err = addVersion(tx, promptID, text, source, note); err != nil {
			return Version{}, false, err
		}
		created = true
	default:
		return Version{}, false, err
	}
	if _, err := tx.Exec(`UPDATE prompts SET draft_text = NULL WHERE id = ?`, promptID); err != nil {
		return Version{}, false, err
	}
	return v, created, nil
}

// SetPromptConfig sets a prompt's config name ("" = inherit).
func (s *Store) SetPromptConfig(id int64, name string) error {
	res, err := s.DB.Exec(`UPDATE prompts SET config_name = ?, updated_at = ? WHERE id = ?`, nullString(name), now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdatePrompt sets a prompt's title.
func (s *Store) UpdatePrompt(id int64, title string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE prompts SET title = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(title), now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := reindexSearch(tx, "title", id, strings.TrimSpace(title)); err != nil {
		return err
	}
	return tx.Commit()
}

// MovePrompt puts a prompt into folderID at index among its items (the prompts
// and collections).
func (s *Store) MovePrompt(id, folderID int64, index int) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, id)); err != nil {
		return err
	}
	if err := moveItem(tx, item{"prompts", id}, folderID, index); err != nil {
		return err
	}
	return tx.Commit()
}

// CopyPrompt forks a prompt right after itself: the current text as v1
// (source copy), its draft, title and settings; no images but the start image of
// an edit.
func (s *Store) CopyPrompt(id int64) (np Prompt, err error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Prompt{}, err
	}
	defer tx.Rollback()
	p, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, id))
	if err != nil {
		return Prompt{}, err
	}
	t := now()
	res, err := tx.Exec(`INSERT INTO prompts (folder_id, position, title, draft_text, config_name, kind, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, p.FolderID, p.Position, p.Title, p.DraftText, p.ConfigName, p.Kind, t, t)
	if err != nil {
		return Prompt{}, err
	}
	nid, err := res.LastInsertId()
	if err != nil {
		return Prompt{}, err
	}
	if p.Title != "" {
		if err := indexSearch(tx, "title", nid, p.Title); err != nil {
			return Prompt{}, err
		}
	}
	if undo, err := s.copyStart(tx, id, nid); err != nil {
		return Prompt{}, err
	} else if undo != nil {
		defer func() {
			if err != nil || np.ID == 0 {
				undo()
			}
		}()
	}
	cur, err := latestVersion(tx, id)
	if err == nil && cur.Number > 0 {
		if _, err := addVersion(tx, nid, cur.Text, "copy", "copy of #"+itoa(id)+" rev"+itoa(int64(cur.Number))); err != nil {
			return Prompt{}, err
		}
	} else if err != nil && !errors.Is(err, ErrNotFound) {
		return Prompt{}, err
	}
	if err := placeAfter(tx, p.FolderID, nid, id); err != nil {
		return Prompt{}, err
	}
	if np, err = scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, nid)); err != nil {
		return Prompt{}, err
	}
	return np, tx.Commit()
}

// placeAfter puts a new prompt right after another one of the folder.
func placeAfter(tx querier, folderID, id, after int64) error {
	placed := item{"prompts", id}
	items, err := folderItems(tx, folderID, placed)
	if err != nil {
		return err
	}
	return renumberItems(tx, insertAt(items, slices.Index(items, item{"prompts", after})+1, placed))
}

// PromptFromImage makes a new prompt with the text an image was made from, exactly as it
// is, right after the prompt of the image. config is its image model, "" the inherited one.
func (s *Store) PromptFromImage(img Image, config string) (Prompt, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Prompt{}, err
	}
	defer tx.Rollback()
	from, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, img.PromptID))
	if err != nil {
		return Prompt{}, err
	}
	var number int64
	if err := tx.QueryRow(`SELECT number FROM prompt_versions WHERE id = ?`, img.VersionID).Scan(&number); err != nil {
		return Prompt{}, err
	}
	t := now()
	res, err := tx.Exec(`INSERT INTO prompts (folder_id, position, config_name, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)`, from.FolderID, from.Position, nullString(config), t, t)
	if err != nil {
		return Prompt{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Prompt{}, err
	}
	if _, err := addVersion(tx, id, img.Prompt, "copy", "from an image of #"+itoa(from.ID)+" rev"+itoa(number)); err != nil {
		return Prompt{}, err
	}
	if err := placeAfter(tx, from.FolderID, id, from.ID); err != nil {
		return Prompt{}, err
	}
	p, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, id))
	if err != nil {
		return Prompt{}, err
	}
	return p, tx.Commit()
}

// PromptContents counts what deleting a prompt takes with it.
func (s *Store) PromptContents(id int64) (versions, images int, err error) {
	err = s.DB.QueryRow(`SELECT (SELECT count(*) FROM prompt_versions WHERE prompt_id = ?1),
		(SELECT count(*) FROM images WHERE prompt_id = ?1)`, id).Scan(&versions, &images)
	return
}

// DeletePrompt deletes a prompt with its versions and images.
func (s *Store) DeletePrompt(id int64) error {
	if _, err := s.Prompt(id); err != nil {
		return err
	}
	return s.deleteWithImages(`SELECT file FROM images WHERE prompt_id = ?`, id, func(tx querier) error {
		for _, q := range []string{
			`DELETE FROM search WHERE kind = 'image' AND ref_id IN (SELECT id FROM images WHERE prompt_id = ?1)`,
			`DELETE FROM search WHERE kind IN ('version', 'note') AND ref_id IN (SELECT id FROM prompt_versions WHERE prompt_id = ?1)`,
			`DELETE FROM search WHERE kind = 'title' AND ref_id = ?1`,
			`DELETE FROM prompts WHERE id = ?1`,
		} {
			if _, err := tx.Exec(q, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// Versions lists a prompt's versions, newest first.
func (s *Store) Versions(promptID int64) ([]Version, error) {
	rows, err := s.DB.Query(`SELECT `+versionCols+` FROM prompt_versions WHERE prompt_id = ? ORDER BY number DESC`, promptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Version
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Version returns one version.
func (s *Store) Version(id int64) (Version, error) {
	return scanVersion(s.DB.QueryRow(`SELECT `+versionCols+` FROM prompt_versions WHERE id = ?`, id))
}

// MarkImageSeen marks one image as seen; n is 1 if it was new.
func (s *Store) MarkImageSeen(id int64) (n int64, err error) {
	res, err := s.DB.Exec(`UPDATE images SET seen = 1 WHERE id = ? AND seen = 0`, id)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// MarkSeen marks a prompt's images as seen; n is how many were new.
func (s *Store) MarkSeen(promptID int64) (n int64, err error) {
	res, err := s.DB.Exec(`UPDATE images SET seen = 1 WHERE prompt_id = ? AND seen = 0`, promptID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// UnseenTotal counts new images everywhere.
func (s *Store) UnseenTotal() (n int, err error) {
	err = s.DB.QueryRow(`SELECT count(*) FROM images WHERE seen = 0`).Scan(&n)
	return
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// versionJobs matches the image jobs of version ?1: those that draw its text
// and those that start from one of its images.
const versionJobs = `(json_extract(params, '$.version_id') = ?1
	OR json_extract(params, '$.source_image_id') IN (SELECT id FROM images WHERE prompt_version_id = ?1))`

// VersionContents counts what deleting a version takes with it: its images
// and its jobs that wait or run.
func (s *Store) VersionContents(id int64) (images, jobs int, err error) {
	err = s.DB.QueryRow(`SELECT (SELECT count(*) FROM images WHERE prompt_version_id = ?1),
		(SELECT count(*) FROM jobs WHERE state IN ('queued', 'running') AND `+versionJobs+`)`, id).
		Scan(&images, &jobs)
	return
}

// DeleteVersion deletes one version of a prompt's text with its images
// (the files too) and its jobs, so waiting ones never run. The
// other versions keep their numbers; the newest left becomes the current
// one. Without its only version a prompt is empty, like a new one. Unsaved text
// stays a draft.
func (s *Store) DeleteVersion(id int64) (Version, error) {
	v, err := s.Version(id)
	if err != nil {
		return Version{}, err
	}
	if v.Number == 0 {
		return Version{}, ErrStart
	}
	return v, s.deleteWithImages(`SELECT file FROM images WHERE prompt_version_id = ?`, id, func(tx querier) error {
		// Its jobs go too, whatever their state: SQLite may give the version's
		// id to the next one saved, and an old job would then belong to that
		// text. Without its row a running one cannot save its image; the
		// caller stops it.
		if _, err := tx.Exec(`DELETE FROM jobs WHERE `+versionJobs, id); err != nil {
			return err
		}
		for _, q := range []string{
			`DELETE FROM search WHERE kind = 'image' AND ref_id IN (SELECT id FROM images WHERE prompt_version_id = ?1)`,
			`DELETE FROM search WHERE kind IN ('version', 'note') AND ref_id = ?1`,
			`DELETE FROM images WHERE prompt_version_id = ?1`,
			`DELETE FROM prompt_versions WHERE id = ?1`,
		} {
			if _, err := tx.Exec(q, id); err != nil {
				return err
			}
		}
		// A draft that matches the new current version is no draft.
		_, err := tx.Exec(`UPDATE prompts SET draft_text = NULL WHERE id = ?1 AND draft_text =
			ifnull((SELECT text FROM prompt_versions WHERE prompt_id = ?1 ORDER BY number DESC LIMIT 1), '')`, v.PromptID)
		return err
	})
}
