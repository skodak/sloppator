package store

import (
	"errors"
	"strconv"
	"strings"
)

// CreateEmptyPrompt appends a prompt with no text yet (no versions).
func (s *Store) CreateEmptyPrompt(folderID int64) (Prompt, error) {
	if _, err := s.Folder(folderID); err != nil {
		return Prompt{}, err
	}
	var pos int
	if err := s.DB.QueryRow(`SELECT ifnull(max(position), -1) + 1 FROM prompts WHERE folder_id = ?`,
		folderID).Scan(&pos); err != nil {
		return Prompt{}, err
	}
	t := now()
	res, err := s.DB.Exec(`INSERT INTO prompts (folder_id, position, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		folderID, pos, t, t)
	if err != nil {
		return Prompt{}, err
	}
	id, err := res.LastInsertId()
	return Prompt{ID: id, FolderID: folderID, Position: pos}, err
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
	if _, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, promptID)); err != nil {
		return Version{}, false, err
	}
	cur, err := latestVersion(tx, promptID)
	switch {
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

// UpdatePrompt sets a prompt's title and needs-work flag.
func (s *Store) UpdatePrompt(id int64, title string, needsWork bool) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE prompts SET title = ?, needs_work = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(title), needsWork, now(), id)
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

// MovePrompt puts a prompt into folderID at index among its prompts.
func (s *Store) MovePrompt(id, folderID int64, index int) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, id)); err != nil {
		return err
	}
	if _, err := scanFolder(tx.QueryRow(`SELECT `+folderCols+` FROM folders WHERE id = ?`, folderID)); err != nil {
		return err
	}
	ids, err := idList(tx, `SELECT id FROM prompts WHERE folder_id = ? AND id <> ? ORDER BY position, id`, folderID, id)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE prompts SET folder_id = ?, updated_at = ? WHERE id = ?`, folderID, now(), id); err != nil {
		return err
	}
	if err := renumber(tx, "prompts", insertAt(ids, index, id)); err != nil {
		return err
	}
	return tx.Commit()
}

// CopyPrompt forks a prompt right after itself: the current text as v1
// (source copy), its draft, title and settings; no images.
func (s *Store) CopyPrompt(id int64) (Prompt, error) {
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
	res, err := tx.Exec(`INSERT INTO prompts (folder_id, position, title, draft_text, config_name, needs_work, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, p.FolderID, p.Position, p.Title, p.DraftText, p.ConfigName, p.NeedsWork, t, t)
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
	cur, err := latestVersion(tx, id)
	if err == nil {
		if _, err := addVersion(tx, nid, cur.Text, "copy", "copy of #"+itoa(id)+" rev"+itoa(int64(cur.Number))); err != nil {
			return Prompt{}, err
		}
	} else if !errors.Is(err, ErrNotFound) {
		return Prompt{}, err
	}
	ids, err := idList(tx, `SELECT id FROM prompts WHERE folder_id = ? AND id <> ? ORDER BY position, id`, p.FolderID, nid)
	if err != nil {
		return Prompt{}, err
	}
	at := 0
	for i, x := range ids {
		if x == id {
			at = i + 1
		}
	}
	if err := renumber(tx, "prompts", insertAt(ids, at, nid)); err != nil {
		return Prompt{}, err
	}
	np, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, nid))
	if err != nil {
		return Prompt{}, err
	}
	return np, tx.Commit()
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
			`DELETE FROM search WHERE kind = 'version' AND ref_id IN (SELECT id FROM prompt_versions WHERE prompt_id = ?1)`,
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

// ErrOnlyVersion is returned when deleting a prompt's only version.
var ErrOnlyVersion = errors.New("this is the prompt's only revision: delete the prompt instead")

// VersionContents counts what deleting a version takes with it: its images
// and the jobs still waiting to generate from it.
func (s *Store) VersionContents(id int64) (images, queued int, err error) {
	err = s.DB.QueryRow(`SELECT (SELECT count(*) FROM images WHERE prompt_version_id = ?1),
		(SELECT count(*) FROM jobs WHERE state = 'queued' AND json_extract(params, '$.version_id') = ?1)`, id).
		Scan(&images, &queued)
	return
}

// DeleteVersion deletes one version of a prompt's text with its images
// (the files too) and its jobs, so waiting ones never run. The
// other versions keep their numbers; the newest left becomes the current
// one. A prompt's only version cannot go (ErrOnlyVersion).
func (s *Store) DeleteVersion(id int64) (Version, error) {
	v, err := s.Version(id)
	if err != nil {
		return Version{}, err
	}
	var n int
	if err := s.DB.QueryRow(`SELECT count(*) FROM prompt_versions WHERE prompt_id = ?`, v.PromptID).Scan(&n); err != nil {
		return Version{}, err
	}
	if n < 2 {
		return Version{}, ErrOnlyVersion
	}
	return v, s.deleteWithImages(`SELECT file FROM images WHERE prompt_version_id = ?`, id, func(tx querier) error {
		// Its jobs go too, waiting or done: SQLite may give the version's
		// id to the next one saved, and a retried old job would then
		// generate from that text. A running job fails when it saves.
		if _, err := tx.Exec(`DELETE FROM jobs WHERE state != 'running'
			AND json_extract(params, '$.version_id') = ?`, id); err != nil {
			return err
		}
		for _, q := range []string{
			`DELETE FROM search WHERE kind = 'image' AND ref_id IN (SELECT id FROM images WHERE prompt_version_id = ?1)`,
			`DELETE FROM search WHERE kind = 'version' AND ref_id = ?1`,
			`DELETE FROM images WHERE prompt_version_id = ?1`,
			`DELETE FROM prompt_versions WHERE id = ?1`,
		} {
			if _, err := tx.Exec(q, id); err != nil {
				return err
			}
		}
		// A draft that matches the new current version is no draft.
		_, err := tx.Exec(`UPDATE prompts SET draft_text = NULL WHERE id = ?1 AND draft_text =
			(SELECT text FROM prompt_versions WHERE prompt_id = ?1 ORDER BY number DESC LIMIT 1)`, v.PromptID)
		return err
	})
}
