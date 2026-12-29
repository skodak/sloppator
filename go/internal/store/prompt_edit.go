package store

import (
	"database/sql"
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
	tx, err := s.DB.Begin()
	if err != nil {
		return Prompt{}, err
	}
	defer tx.Rollback()
	p, err := createEmptyPrompt(tx, folderID, media)
	if err != nil {
		return p, err
	}
	return p, tx.Commit()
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
	if err != nil {
		return Prompt{}, err
	}
	part, err := insertPart(q, id, 0, "", sql.NullString{}, nil)
	return Prompt{ID: id, FolderID: folderID, Position: pos, Media: media, Part: part, PartNumber: 1, Parts: 1}, err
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
	if _, err := addRevision(tx, p.Part, text, "ai", "from a chat"); err != nil {
		return Prompt{}, err
	}
	if _, err := tx.Exec(`INSERT INTO chat_prompts (prompt_id, message_id, block) SELECT ?, id, ? FROM chat_messages WHERE id = ?`,
		p.ID, block, messageID); err != nil {
		return Prompt{}, err
	}
	return p, tx.Commit()
}

// SaveDraft stores the editor text as the part's draft; text equal to the
// current revision clears the draft. dirty reports whether a draft remains.
func (s *Store) SaveDraft(part PartID, text string) (dirty bool, err error) {
	latest, err := latestRevision(s.DB, part)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return false, err
	}
	dirty = text != latest.Text
	res, err := s.DB.Exec(`UPDATE prompt_parts SET draft_text = ?, updated_at = ? WHERE id = ?`, nullStringIf(text, dirty), now(), part)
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

// SaveText makes text and marks the part's new revision (unless they are those of the current one
// already) and clears the draft. created reports whether a revision was added.
func (s *Store) SaveText(part PartID, text, source, note string) (v Revision, created bool, err error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Revision{}, false, err
	}
	defer tx.Rollback()
	if v, created, err = saveText(tx, part, text, source, note); err != nil {
		return Revision{}, false, err
	}
	return v, created, tx.Commit()
}

func saveText(tx querier, part PartID, text, source, note string) (v Revision, created bool, err error) {
	cur, err := latestRevision(tx, part)
	all, serr := sourcesOf(tx, part)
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
		if v, err = addRevision(tx, part, text, source, note); err != nil {
			return Revision{}, false, err
		}
		created = true
	default:
		return Revision{}, false, err
	}
	if _, err := tx.Exec(`UPDATE prompt_parts SET draft_text = NULL, updated_at = ? WHERE id = ?`, now(), part); err != nil {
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
	if _, err := promptByID(tx, id); err != nil {
		return err
	}
	if err := moveItem(tx, item{"prompts", id}, folderID, index); err != nil {
		return err
	}
	return tx.Commit()
}

// CopyPrompt makes the same prompt right after itself: of each part the current text as v1 (source copy), its draft, marks and name; the
// title, the settings and the sources, but no images.
func (s *Store) CopyPrompt(id int64) (np Prompt, err error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Prompt{}, err
	}
	defer tx.Rollback()
	p, err := promptByID(tx, id)
	if err != nil {
		return Prompt{}, err
	}
	t := now()
	res, err := tx.Exec(`INSERT INTO prompts (folder_id, position, title, preset_name, media, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, p.FolderID, p.Position, p.Title, p.PresetName, p.Media, t, t)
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
	copies, undo, err := s.copySources(tx, p, nid)
	defer func() {
		if err != nil || np.ID == 0 {
			undo()
		}
	}()
	if err != nil {
		return Prompt{}, err
	}
	parts, err := partsOf(tx, id)
	if err != nil {
		return Prompt{}, err
	}
	for _, part := range parts {
		if err := copyPart(tx, part, nid, copies); err != nil {
			return Prompt{}, err
		}
	}
	if err := placeAfter(tx, p.FolderID, nid, id); err != nil {
		return Prompt{}, err
	}
	if _, err := tx.Exec(`UPDATE prompt_parts SET updated_at = ? WHERE prompt_id = ? AND position = ?`, now(), nid, p.PartNumber-1); err != nil {
		return Prompt{}, err // the same one is shown
	}
	if np, err = promptByID(tx, nid); err != nil {
		return Prompt{}, err
	}
	err = tx.Commit()
	return np, err
}

// copyPart gives prompt to a copy of a part; copies are the sources there, by the places of what they are copies of.
func copyPart(tx querier, part Part, to int64, copies map[int64]Source) error {
	p, err := promptByPart(tx, part.ID)
	if err != nil {
		return err
	}
	was, err := marksOf(tx, part.ID)
	if err != nil {
		return err
	}
	m := marks{}
	for slot, use := range was {
		if x, ok := copies[slot]; ok {
			m[x.Slot] = use
		}
	}
	id, err := insertPart(tx, to, part.Number-1, part.Name, p.DraftText, m)
	if err != nil {
		return err
	}
	cur, err := latestRevision(tx, part.ID)
	if errors.Is(err, ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	v, err := addRevision(tx, id, cur.Text, "copy", "copy of #"+itoa(p.ID)+" "+cur.Label())
	if err != nil || !p.Remarked() {
		return err
	}
	var l Selection // unsaved marks stay unsaved
	for _, e := range cur.Uses {
		if x, ok := copies[e.Slot]; ok {
			l = append(l, Selected{Slot: x.Slot, Source: x.ID, UUID: x.UUID, Media: x.Media, As: e.As, Frame: e.Frame, Lineage: x.Lineage})
		}
	}
	return setSelection(tx, v.ID, l)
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
		x, err = s.SourceFromImage(p.Part, img.ID, 0)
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
	from, err := promptByID(tx, promptID)
	if err != nil {
		return Prompt{}, err
	}
	rev, err := revisionByID(tx, revisionID)
	if err != nil {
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
	part, err := insertPart(tx, id, 0, "", sql.NullString{}, nil)
	if err != nil {
		return Prompt{}, err
	}
	if err := placeAfter(tx, from.FolderID, id, from.ID); err != nil {
		return Prompt{}, err
	}
	for _, t := range takes {
		undo, err := s.take(tx, t, id, part)
		undos = append(undos, undo)
		if err != nil {
			return Prompt{}, err
		}
	}
	if _, err := addRevision(tx, part, text, "copy", how+" #"+itoa(from.ID)+" "+rev.Label()); err != nil {
		return Prompt{}, err
	}
	p, err = promptByPart(tx, part)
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
			`DELETE FROM search WHERE kind = 'part' AND ref_id IN (SELECT id FROM prompt_parts WHERE prompt_id = ?1)`,
			`DELETE FROM prompts WHERE id = ?1`,
		} {
			if _, err := tx.Exec(q, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// Revisions lists a part's revisions, newest first.
func (s *Store) Revisions(part PartID) ([]Revision, error) {
	rows, err := s.DB.Query(`SELECT `+revisionCols+` FROM prompt_revisions WHERE part_id = ? ORDER BY number DESC`, part)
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

func (s *Store) Revision(id int64) (Revision, error) { return revisionByID(s.DB, id) }

func revisionByID(q querier, id int64) (Revision, error) {
	return scanRevision(q.QueryRow(`SELECT `+revisionCols+` FROM prompt_revisions WHERE id = ?`, id))
}

// SameText is a revision with exactly the text of another one.
type SameText struct {
	Prompt
	RevisionID int64
	InPart     int // as those of Revision
	Number     int
	Thumb      string // uuid of its starred image, else its newest ("" = none)
}

// SameTexts are the other revisions with exactly the text of this one, in all prompts, the newest first, at most limit.
func (s *Store) SameTexts(rev Revision, limit int) ([]SameText, error) {
	rows, err := s.DB.Query(`SELECT v.id, v.number, v.prompt_id, `+revisionPart+`,
			ifnull((SELECT uuid FROM drips i WHERE i.prompt_revision_id = v.id ORDER BY i.favorite DESC, i.id DESC LIMIT 1), '')
		FROM prompt_revisions v WHERE v.text = ? AND v.id <> ? ORDER BY v.id DESC LIMIT ?`, rev.Text, rev.ID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SameText
	for rows.Next() {
		var t SameText
		if err := rows.Scan(&t.RevisionID, &t.Number, &t.Prompt.ID, &t.InPart, &t.Thumb); err != nil {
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

// DeleteRevision deletes one revision of a part's text with its images
// (the files too) and its jobs, so waiting ones never run. The
// other revisions keep their numbers; the newest left becomes the current
// one, with its marks if none were changed. Without its only revision a part is empty, like a new one. Unsaved text
// stays a draft.
func (s *Store) DeleteRevision(id int64) (Revision, error) {
	v, err := s.Revision(id)
	if err != nil {
		return Revision{}, err
	}
	p, err := s.PromptOfPart(v.PartID)
	if err != nil {
		return v, err
	}
	was, err := s.LatestRevision(v.PartID)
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
		_, err := tx.Exec(`UPDATE prompt_parts SET draft_text = NULL WHERE id = ?1 AND draft_text =
			ifnull((SELECT text FROM prompt_revisions WHERE part_id = ?1 ORDER BY number DESC LIMIT 1), '')`, v.PartID)
		if err != nil || was.ID != id || p.Dirty() {
			return err
		}
		now, err := latestRevision(tx, p.Part)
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
