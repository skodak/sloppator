package store

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

// CreateEmptyPrompt appends a prompt for images with no text yet (no revisions).
func (s *Store) CreateEmptyPrompt(folderID int64) (Prompt, error) {
	return s.CreatePromptFor(folderID, MediaImage)
}

// CreatePromptFor does it for MediaImage or MediaVideo.
func (s *Store) CreatePromptFor(folderID int64, media string) (Prompt, error) {
	if _, err := s.Folder(folderID); err != nil {
		return Prompt{}, err
	}
	return createEmptyPrompt(s.DB, folderID, media)
}

func createEmptyPrompt(q querier, folderID int64, media string) (Prompt, error) {
	pos, err := nextPosition(q, folderID)
	if err != nil {
		return Prompt{}, err
	}
	t := now()
	res, err := q.Exec(`INSERT INTO prompts (folder_id, position, media, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		folderID, pos, media, t, t)
	if err != nil {
		return Prompt{}, err
	}
	id, err := res.LastInsertId()
	return Prompt{ID: id, FolderID: folderID, Position: pos, Media: media}, err
}

// CreatePromptFromChat appends a prompt for media whose first revision is text, exactly as it is: a code
// block (from 0) of a chat message, which then shows the prompt. The message may be gone.
func (s *Store) CreatePromptFromChat(folderID int64, media, text string, messageID int64, block int) (Prompt, error) {
	if _, err := s.Folder(folderID); err != nil {
		return Prompt{}, err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return Prompt{}, err
	}
	defer tx.Rollback()
	p, err := createEmptyPrompt(tx, folderID, media)
	if err != nil {
		return Prompt{}, err
	}
	if _, err := addRevision(tx, p.ID, text, "ai", "from a chat"); err != nil {
		return Prompt{}, err
	}
	if _, err := tx.Exec(`INSERT INTO chat_prompts (prompt_id, message_id, block) SELECT ?, id, ? FROM chat_messages WHERE id = ?`,
		p.ID, block, messageID); err != nil {
		return Prompt{}, err
	}
	return p, tx.Commit()
}

// SaveDraft stores the editor text as the prompt's draft; text equal to the
// current revision clears the draft. dirty reports whether a draft remains.
func (s *Store) SaveDraft(promptID int64, text string) (dirty bool, err error) {
	latest, err := latestRevision(s.DB, promptID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return false, err
	}
	dirty = text != latest.Text
	res, err := s.DB.Exec(`UPDATE prompts SET draft_text = ? WHERE id = ?`, nullStringIf(text, dirty), promptID)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, ErrNotFound
	}
	return dirty, nil
}

func nullStringIf(s string, valid bool) any {
	if !valid {
		return nil
	}
	return s
}

// SaveText makes text and marks the prompt's new revision (unless they are those of the current one
// already) and clears the draft. created reports whether a revision was added.
func (s *Store) SaveText(promptID int64, text, source, note string) (v Revision, created bool, err error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Revision{}, false, err
	}
	defer tx.Rollback()
	if v, created, err = saveText(tx, promptID, text, source, note); err != nil {
		return Revision{}, false, err
	}
	return v, created, tx.Commit()
}

func saveText(tx querier, promptID int64, text, source, note string) (v Revision, created bool, err error) {
	if _, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, promptID)); err != nil {
		return Revision{}, false, err
	}
	cur, err := latestRevision(tx, promptID)
	all, serr := sourcesOf(tx, promptID)
	if serr != nil {
		return Revision{}, false, serr
	}
	switch {
	case err == nil && cur.Text == text && !cur.Known:
		cur.Uses, cur.Known = all.Selection(), true // nothing was made of it that says otherwise
		if err := setSelection(tx, cur.ID, cur.Uses); err != nil {
			return Revision{}, false, err
		}
		v = cur
	case err == nil && cur.Text == text && cur.Uses.Same(all.Selection()):
		v = cur
	case err == nil || errors.Is(err, ErrNotFound):
		if v, err = addRevision(tx, promptID, text, source, note); err != nil {
			return Revision{}, false, err
		}
		created = true
	default:
		return Revision{}, false, err
	}
	if _, err := tx.Exec(`UPDATE prompts SET draft_text = NULL WHERE id = ?`, promptID); err != nil {
		return Revision{}, false, err
	}
	return v, created, nil
}

// SetPromptPreset sets a prompt's preset name ("" = inherit).
func (s *Store) SetPromptPreset(id int64, name string) error {
	res, err := s.DB.Exec(`UPDATE prompts SET preset_name = ?, updated_at = ? WHERE id = ?`, nullString(name), now(), id)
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
// (source copy), its draft, title and settings; its sources, but no
// images.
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
	res, err := tx.Exec(`INSERT INTO prompts (folder_id, position, title, draft_text, preset_name, media, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, p.FolderID, p.Position, p.Title, p.DraftText, p.PresetName, p.Media, t, t)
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
	copies, undo, err := s.copySources(tx, id, nid)
	defer func() {
		if err != nil || np.ID == 0 {
			undo()
		}
	}()
	if err != nil {
		return Prompt{}, err
	}
	cur, err := latestRevision(tx, id)
	if err == nil {
		v, err := addRevision(tx, nid, cur.Text, "copy", "copy of #"+itoa(id)+" rev"+itoa(int64(cur.Number)))
		if err == nil && p.Remarked() { // unsaved marks stay unsaved
			var l Selection
			for _, e := range cur.Uses {
				if x, ok := copies[e.Slot]; ok {
					l = append(l, Selected{Slot: x.Slot, Source: x.ID, UUID: x.UUID, Media: x.Media, As: e.As, Frame: e.Frame, Lineage: x.Lineage})
				}
			}
			err = setSelection(tx, v.ID, l)
		}
		if err != nil {
			return Prompt{}, err
		}
	} else if !errors.Is(err, ErrNotFound) {
		return Prompt{}, err
	}
	if err := placeAfter(tx, p.FolderID, nid, id); err != nil {
		return Prompt{}, err
	}
	if np, err = scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, nid)); err != nil {
		return Prompt{}, err
	}
	err = tx.Commit()
	return np, err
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
// is, right after the prompt of the image. preset is its model preset, "" the inherited one. takes become its source media.
func (s *Store) PromptFromImage(img Image, preset string, takes ...Take) (Prompt, error) {
	return s.promptLike(img.PromptID, img.RevisionID, img.Prompt, "from an image of", preset, takes)
}

// NewAlbum makes an empty music prompt right after the one of a song, with a copy of the song to make covers of.
func (s *Store) NewAlbum(img Image, title, preset string) (Prompt, Source, error) {
	from, err := s.Prompt(img.PromptID)
	if err != nil {
		return Prompt{}, Source{}, err
	}
	p, err := s.CreatePromptFor(from.FolderID, MediaMusic)
	if err != nil {
		return p, Source{}, err
	}
	var x Source
	if err = s.UpdatePrompt(p.ID, title); err == nil {
		err = s.SetPromptPreset(p.ID, preset)
	}
	if err == nil {
		err = s.placeAfter(from, p.ID)
	}
	if err == nil {
		x, err = s.SourceFromImage(p.ID, img.ID, 0)
	}
	if err == nil {
		p, err = s.Prompt(p.ID)
	}
	if err != nil {
		return p, x, errors.Join(err, s.DeletePrompt(p.ID)) // nothing half made
	}
	return p, x, nil
}

func (s *Store) placeAfter(after Prompt, id int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := placeAfter(tx, after.FolderID, id, after.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// PromptFromRevision does it with the text of a revision and the model preset of its prompt.
func (s *Store) PromptFromRevision(v Revision, takes ...Take) (Prompt, error) {
	p, err := s.Prompt(v.PromptID)
	if err != nil {
		return p, err
	}
	return s.promptLike(p.ID, v.ID, v.Text, "copy of", p.PresetName.String, takes)
}

func (s *Store) promptLike(promptID, revisionID int64, text, how, preset string, takes []Take) (p Prompt, err error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Prompt{}, err
	}
	defer tx.Rollback()
	var undos []func()
	defer func() {
		if err != nil {
			for _, u := range undos {
				u()
			}
		}
	}()
	from, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, promptID))
	if err != nil {
		return Prompt{}, err
	}
	var number int64
	if err := tx.QueryRow(`SELECT number FROM prompt_revisions WHERE id = ?`, revisionID).Scan(&number); err != nil {
		return Prompt{}, err
	}
	t := now()
	res, err := tx.Exec(`INSERT INTO prompts (folder_id, position, preset_name, media, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)`, from.FolderID, from.Position, nullString(preset), from.Media, t, t)
	if err != nil {
		return Prompt{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Prompt{}, err
	}
	if err := placeAfter(tx, from.FolderID, id, from.ID); err != nil {
		return Prompt{}, err
	}
	for _, t := range takes {
		undo, err := s.take(tx, t, id)
		undos = append(undos, undo)
		if err != nil {
			return Prompt{}, err
		}
	}
	if _, err := addRevision(tx, id, text, "copy", how+" #"+itoa(from.ID)+" rev"+itoa(number)); err != nil {
		return Prompt{}, err
	}
	p, err = scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, id))
	if err != nil {
		return Prompt{}, err
	}
	return p, tx.Commit()
}

// PromptContents counts what deleting a prompt takes with it.
func (s *Store) PromptContents(id int64) (revisions, images int, err error) {
	err = s.DB.QueryRow(`SELECT (SELECT count(*) FROM prompt_revisions WHERE prompt_id = ?1),
		(SELECT count(*) FROM drips WHERE prompt_id = ?1)`, id).Scan(&revisions, &images)
	return
}

// DeletePrompt deletes a prompt with its revisions and images.
func (s *Store) DeletePrompt(id int64) error {
	if _, err := s.Prompt(id); err != nil {
		return err
	}
	return s.deleteWithImages(`SELECT file FROM drips WHERE prompt_id = ?1 UNION ALL SELECT file FROM sources WHERE prompt_id = ?1 AND file <> ''
		UNION ALL SELECT 'prompts/' || ?1 || '/' UNION ALL SELECT 'sources/' || ?1 || '/'`, id, func(tx querier) error {
		for _, q := range []string{
			`DELETE FROM search WHERE kind = 'drip' AND ref_id IN (SELECT id FROM drips WHERE prompt_id = ?1)`,
			`DELETE FROM search WHERE kind IN ('revision', 'note') AND ref_id IN (SELECT id FROM prompt_revisions WHERE prompt_id = ?1)`,
			`DELETE FROM search WHERE kind = 'source' AND ref_id IN (SELECT id FROM sources WHERE prompt_id = ?1)`,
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

// Revisions lists a prompt's revisions, newest first.
func (s *Store) Revisions(promptID int64) ([]Revision, error) {
	rows, err := s.DB.Query(`SELECT `+revisionCols+` FROM prompt_revisions WHERE prompt_id = ? ORDER BY number DESC`, promptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Revision
	for rows.Next() {
		v, err := scanRevision(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) Revision(id int64) (Revision, error) {
	return scanRevision(s.DB.QueryRow(`SELECT `+revisionCols+` FROM prompt_revisions WHERE id = ?`, id))
}

// SameText is a revision with exactly the text of another one.
type SameText struct {
	Prompt
	RevisionID int64
	Number     int
	Thumb      string // uuid of its starred image, else its newest ("" = none)
}

// SameTexts are the other revisions with exactly the text of this one, in all prompts, the newest first, at most limit.
func (s *Store) SameTexts(rev Revision, limit int) ([]SameText, error) {
	rows, err := s.DB.Query(`SELECT v.id, v.number, v.prompt_id,
			ifnull((SELECT uuid FROM drips i WHERE i.prompt_revision_id = v.id ORDER BY i.favorite DESC, i.id DESC LIMIT 1), '')
		FROM prompt_revisions v WHERE v.text = ? AND v.id <> ? ORDER BY v.id DESC LIMIT ?`, rev.Text, rev.ID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SameText
	for rows.Next() {
		var t SameText
		if err := rows.Scan(&t.RevisionID, &t.Number, &t.Prompt.ID, &t.Thumb); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		if out[i].Prompt, err = s.Prompt(out[i].Prompt.ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// MarkImageSeen marks one image as seen; n is 1 if it was new.
func (s *Store) MarkImageSeen(id int64) (n int64, err error) {
	res, err := s.DB.Exec(`UPDATE drips SET seen = 1 WHERE id = ? AND seen = 0`, id)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// UnseenTotal counts new images everywhere.
func (s *Store) UnseenTotal() (n int, err error) {
	err = s.DB.QueryRow(`SELECT count(*) FROM drips WHERE seen = 0`).Scan(&n)
	return
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// revisionJobs matches the image jobs of revision ?1: those that draw its text
// and those that start from one of its images.
const revisionJobs = `(json_extract(params, '$.revision_id') = ?1
	OR json_extract(params, '$.source_drip_id') IN (SELECT id FROM drips WHERE prompt_revision_id = ?1))`

// RevisionContents counts what deleting a revision takes with it: its images
// and its jobs that wait or run.
func (s *Store) RevisionContents(id int64) (images, jobs int, err error) {
	err = s.DB.QueryRow(`SELECT (SELECT count(*) FROM drips WHERE prompt_revision_id = ?1),
		(SELECT count(*) FROM jobs WHERE state IN ('queued', 'running') AND `+revisionJobs+`)`, id).
		Scan(&images, &jobs)
	return
}

// DeleteRevision deletes one revision of a prompt's text with its images
// (the files too) and its jobs, so waiting ones never run. The
// other revisions keep their numbers; the newest left becomes the current
// one, with its marks if none were changed. Without its only revision a prompt is empty, like a new one. Unsaved text
// stays a draft.
func (s *Store) DeleteRevision(id int64) (Revision, error) {
	v, err := s.Revision(id)
	if err != nil {
		return Revision{}, err
	}
	p, err := s.Prompt(v.PromptID)
	if err != nil {
		return v, err
	}
	was, err := s.LatestRevision(v.PromptID)
	if err != nil {
		return v, err
	}
	var framed Sources
	err = s.deleteWithImages(`SELECT file FROM drips WHERE prompt_revision_id = ?`, id, func(tx querier) error {
		// Its jobs go too, whatever their state. Without its row a running one
		// cannot save its image; the caller stops it.
		if _, err := tx.Exec(`DELETE FROM jobs WHERE `+revisionJobs, id); err != nil {
			return err
		}
		for _, q := range []string{
			`DELETE FROM search WHERE kind = 'drip' AND ref_id IN (SELECT id FROM drips WHERE prompt_revision_id = ?1)`,
			`DELETE FROM search WHERE kind IN ('revision', 'note') AND ref_id = ?1`,
			`DELETE FROM drips WHERE prompt_revision_id = ?1`,
			`DELETE FROM prompt_revisions WHERE id = ?1`,
		} {
			if _, err := tx.Exec(q, id); err != nil {
				return err
			}
		}
		// A draft that matches the new current revision is no draft.
		_, err := tx.Exec(`UPDATE prompts SET draft_text = NULL WHERE id = ?1 AND draft_text =
			ifnull((SELECT text FROM prompt_revisions WHERE prompt_id = ?1 ORDER BY number DESC LIMIT 1), '')`, v.PromptID)
		if err != nil || was.ID != id || p.Dirty() {
			return err
		}
		now, err := latestRevision(tx, p.ID)
		if err != nil || !now.Known {
			if errors.Is(err, ErrNotFound) {
				err = nil
			}
			return err
		}
		framed, _, err = mark(tx, p, now.Uses)
		return err
	})
	if err != nil {
		return v, err
	}
	return v, s.showFrames(framed)
}
