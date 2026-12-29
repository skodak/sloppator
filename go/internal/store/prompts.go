package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Prompt is an ordered item in a folder; its text lives in the revisions of its parts. It is always read with one of them, the active one:
// draft, proposal and marks are those of that part.
type Prompt struct {
	ID         int64
	FolderID   int64
	Position   int
	Title      string
	DraftText  sql.NullString
	PresetName sql.NullString
	// Proposal is the pending AI answer (Valid: one is waiting).
	Proposal sql.NullString
	// Media is what is made from it, MediaImage and so on; never changed.
	Media string
	// The active part, its number and name, and how many there are.
	Part            PartID
	PartNumber      int
	PartName        string
	Parts           int
	edits, remarked bool
}

// InPart is the number of the active part, or 0 when it is the only one, as RevLabel takes it.
func (p Prompt) InPart() int {
	if p.Parts < 2 {
		return 0
	}
	return p.PartNumber
}

// Video tells that its text describes a video.
func (p Prompt) Video() bool { return p.Media == MediaVideo }

// Audio tells that everything made from it is a sound.
func (p Prompt) Audio() bool { return isAudio(p.Media) }

// AsksAI tells whether Ask AI knows how to write its text.
func (p Prompt) AsksAI() bool { return !p.Video() && (!p.Audio() || p.Music()) }

// Music tells that its text is a song: the style, and then the lyrics (gen.SplitSong).
func (p Prompt) Music() bool { return p.Media == MediaMusic }

// Speech tells that its text is what is spoken. It can have a source: a sound whose voice is copied.
func (p Prompt) Speech() bool { return p.Media == MediaSpeech }

// Listens tells whether the source media are sounds, one of them for the next results: the voice of a recording, or the old song of a cover.
func (p Prompt) Listens() bool { return p.Speech() || p.Music() }

// Dirty tells that something is not saved as a revision yet.
func (p Prompt) Dirty() bool { return p.DraftText.Valid || p.remarked }

// Remarked tells that the source media are used in another way than the current revision says.
func (p Prompt) Remarked() bool { return p.remarked }

// Edits tells that the next image is made by changing its sources, those that are used: then the text says
// what to change. It is so when the prompt was read; the mark can change at any time.
func (p Prompt) Edits() bool { return p.edits }

// Revision is one immutable text of a part, with what is used of the source media.
type Revision struct {
	ID       int64
	PromptID int64
	PartID   PartID
	InPart   int // the number of the part, 0 = there is only one
	Number   int // counts in the part
	Text     string
	Source   string
	Note     string
	Created  string // RFC 3339 UTC
	Uses     Selection
	Known    bool // whether Uses is: a revision from before they were kept may have no results that tell
}

// Label names it for people (RevLabel).
func (v Revision) Label() string { return RevLabel(v.InPart, v.Number) }

// PromptSummary is a prompt with what a listing shows, and with its first part; Dirty is of any. Latest.Number is 0
// for a prompt with no saved text yet.
type PromptSummary struct {
	Prompt
	Latest    Revision
	Revisions int
	Images    int
	Unseen    int
	// FirstNew is the oldest new image (0 = none): where a click on the prompt goes.
	FirstNew int64
	// Thumb is the starred image, else the newest one, else the first source ("" = none).
	Thumb string // image uuid
	// Sources are what it is made from, with only their UUID, Media and Use.
	Sources Sources
	// Waiting counts its images in the queue; Making: one is being made now.
	Waiting int
	Making  bool
	// Asking: an AI job of it is waiting or running.
	Asking bool
}

// promptCols are those of prompt p with part t, which promptFrom joins.
const promptCols = `p.id, p.folder_id, p.position, p.title, t.draft_text, p.preset_name, t.proposal_text, p.media, ` + promptEdits + `, ` + promptRemarked + `,
	t.id, t.position + 1, t.name, (SELECT count(*) FROM prompt_parts z WHERE z.prompt_id = p.id)`

const promptFrom = ` FROM prompts p JOIN prompt_parts t ON t.prompt_id = p.id`

// firstPart is the condition for the first part.
const firstPart = `t.id = (SELECT id FROM prompt_parts WHERE prompt_id = p.id ORDER BY position, id LIMIT 1)`

// promptMark is what part t does with source x.
const promptMark = `json_extract(t.usesjson, '$."' || x.slot || '".as')`

// promptRemarked compares the marks with those of the current revision. What is gone is no change, nor another file in the same place.
const promptRemarked = `EXISTS (SELECT 1 FROM (SELECT usesjson FROM prompt_revisions r WHERE r.part_id = t.id ORDER BY number DESC LIMIT 1) v
	JOIN sources x ON x.prompt_id = t.prompt_id LEFT JOIN json_each(v.usesjson) u ON json_extract(u.value, '$.slot') = x.slot
	WHERE v.usesjson IS NOT NULL AND (json_extract(u.value, '$.as') IS NOT ` + promptMark + `
		OR x.media = 'video' AND ` + promptMark + ` = 'picture' AND json_extract(u.value, '$.frame') IS NOT ifnull(json_extract(t.usesjson, '$."' || x.slot || '".frame'), x.frame)))`

const promptEdits = `p.media = 'image' AND EXISTS (SELECT 1 FROM sources x WHERE x.prompt_id = p.id AND ` + promptMark + ` = 'picture')`

func scanPrompt(r interface{ Scan(...any) error }) (Prompt, error) {
	var p Prompt
	err := r.Scan(&p.ID, &p.FolderID, &p.Position, &p.Title, &p.DraftText, &p.PresetName, &p.Proposal, &p.Media, &p.edits, &p.remarked,
		&p.Part, &p.PartNumber, &p.PartName, &p.Parts)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// promptThumb is the uuid of the picture on the tile of prompt p: the first star, in the order of the parts, else the newest.
const promptThumb = `coalesce((SELECT i.uuid FROM drips i JOIN prompt_revisions w ON w.id = i.prompt_revision_id JOIN prompt_parts z ON z.id = w.part_id
				WHERE i.prompt_id = p.id ORDER BY i.favorite DESC, iif(i.favorite, z.position, 0), i.id DESC LIMIT 1),
				(SELECT uuid FROM sources x WHERE x.prompt_id = p.id AND uuid IS NOT NULL ORDER BY x.position, x.id LIMIT 1), '')`

var revisionCols = `id, prompt_id, part_id, ` + fmt.Sprintf(partNumber, "prompt_revisions") + `, number, text, source, note, created_at, usesjson`

func scanRevision(r interface{ Scan(...any) error }) (Revision, error) {
	var v Revision
	var uses sql.NullString
	err := r.Scan(&v.ID, &v.PromptID, &v.PartID, &v.InPart, &v.Number, &v.Text, &v.Source, &v.Note, &v.Created, &uses)
	if errors.Is(err, sql.ErrNoRows) {
		return v, ErrNotFound
	}
	if v.Known = uses.Valid; v.Known && err == nil {
		err = json.Unmarshal([]byte(uses.String), &v.Uses)
	}
	return v, err
}

// Prompt is a prompt with the part worked on last.
func (s *Store) Prompt(id int64) (Prompt, error) { return promptByID(s.DB, id) }

func promptByID(q querier, id int64) (Prompt, error) {
	return scanPrompt(q.QueryRow(`SELECT `+promptCols+promptFrom+` WHERE p.id = ? ORDER BY t.updated_at DESC, t.id DESC LIMIT 1`, id))
}

// PromptOfPart is a prompt with this part.
func (s *Store) PromptOfPart(id PartID) (Prompt, error) { return promptByPart(s.DB, id) }

func promptByPart(q querier, id PartID) (Prompt, error) {
	return scanPrompt(q.QueryRow(`SELECT `+promptCols+promptFrom+` WHERE t.id = ?`, id))
}

// LatestRevision returns the part's current (highest-numbered) revision.
func (s *Store) LatestRevision(part PartID) (Revision, error) {
	return latestRevision(s.DB, part)
}

func latestRevision(q querier, part PartID) (Revision, error) {
	return scanRevision(q.QueryRow(`SELECT `+revisionCols+` FROM prompt_revisions
		WHERE part_id = ? ORDER BY number DESC LIMIT 1`, part))
}

// AddRevision appends a new revision to a part.
func (s *Store) AddRevision(part PartID, text, source, note string) (Revision, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Revision{}, err
	}
	defer tx.Rollback()
	v, err := addRevision(tx, part, text, source, note)
	if err != nil {
		return Revision{}, err
	}
	return v, tx.Commit()
}

// addRevision takes the marks as they are now: what is to be used of the sources has to be there before.
func addRevision(tx querier, part PartID, text, source, note string) (Revision, error) {
	p, err := promptByPart(tx, part)
	if err != nil {
		return Revision{}, err
	}
	var n int
	if err := tx.QueryRow(`SELECT ifnull(max(number), 0) + 1 FROM prompt_revisions WHERE part_id = ?`,
		part).Scan(&n); err != nil {
		return Revision{}, err
	}
	all, err := sourcesOf(tx, part)
	if err != nil {
		return Revision{}, err
	}
	t, uses := now(), all.Selection()
	res, err := tx.Exec(`INSERT INTO prompt_revisions (prompt_id, part_id, number, text, source, note, created_at, usesjson)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, p.ID, part, n, text, source, note, t, uses.json())
	if err != nil {
		return Revision{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Revision{}, err
	}
	if _, err := tx.Exec(`UPDATE prompts SET updated_at = ? WHERE id = ?`, t, p.ID); err != nil {
		return Revision{}, err
	}
	if err := touchPart(tx, part); err != nil {
		return Revision{}, err
	}
	if err := indexSearch(tx, "revision", id, text); err != nil {
		return Revision{}, err
	}
	if note != "" { // what Ask AI was asked, among others
		if err := indexSearch(tx, "note", id, note); err != nil {
			return Revision{}, err
		}
	}
	return Revision{ID: id, PromptID: p.ID, PartID: part, InPart: p.InPart(), Number: n, Text: text, Source: source, Note: note, Created: t, Uses: uses, Known: true}, nil
}

// InheritedPreset returns the preset name that applies to a prompt: its
// own, else the nearest folder's above it, else "".
func (s *Store) InheritedPreset(promptID int64) (string, error) {
	var name sql.NullString
	err := s.DB.QueryRow(`WITH RECURSIVE up(id, parent_id, depth) AS (
			SELECT f.id, f.parent_id, 1 FROM folders f
			JOIN prompts p ON p.folder_id = f.id WHERE p.id = ?1
			UNION ALL
			SELECT f.id, f.parent_id, up.depth + 1 FROM folders f
			JOIN up ON f.id = up.parent_id)
		SELECT coalesce(
			(SELECT preset_name FROM prompts WHERE id = ?1),
			(SELECT fp.preset_name FROM up JOIN folder_presets fp ON fp.folder_id = up.id
				WHERE fp.media = (SELECT media FROM prompts WHERE id = ?1) ORDER BY up.depth LIMIT 1))`,
		promptID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return name.String, err
}

// Prompts lists a folder's prompts in their manual order, each with its
// current revision (if any), image counts and thumbnail.
func (s *Store) Prompts(folderID int64) ([]PromptSummary, error) {
	return s.promptsWhere(`p.folder_id = ?`, folderID)
}

// LastVideoPrompts are the video prompts of all folders seen or changed last, the latest first.
func (s *Store) LastVideoPrompts(limit int) ([]PromptSummary, error) {
	return s.LastPrompts(MediaVideo, limit)
}

// LastPrompts is that for the prompts of a media.
func (s *Store) LastPrompts(media string, limit int) ([]PromptSummary, error) {
	ids, err := idList(s.DB, `SELECT id FROM prompts p WHERE media = ?
		ORDER BY max(updated_at, ifnull((SELECT max(viewed_at) FROM drips WHERE prompt_id = p.id), '')) DESC, id DESC LIMIT ?`, media, limit)
	if err != nil {
		return nil, err
	}
	var out []PromptSummary
	for _, id := range ids {
		ps, err := s.promptsWhere(`p.id = ?`, id)
		if err != nil {
			return nil, err
		}
		out = append(out, ps...)
	}
	return out, nil
}

func (s *Store) promptsWhere(cond string, arg any) ([]PromptSummary, error) {
	rows, err := s.DB.Query(`SELECT `+promptCols+`,
			EXISTS (SELECT 1 FROM prompt_parts t WHERE t.prompt_id = p.id AND (t.draft_text IS NOT NULL OR `+promptRemarked+`)),
			ifnull(v.id, 0), ifnull(v.number, 0), ifnull(v.text, ''), ifnull(v.source, ''), ifnull(v.note, ''), ifnull(v.created_at, ''),
			(SELECT count(*) FROM prompt_revisions r WHERE r.prompt_id = p.id),
			(SELECT count(*) FROM drips i WHERE i.prompt_id = p.id),
			(SELECT count(*) FROM drips i WHERE i.prompt_id = p.id AND i.seen = 0),
			ifnull((SELECT min(id) FROM drips i WHERE i.prompt_id = p.id AND i.seen = 0), 0),
			`+promptThumb+`,
			(SELECT json_group_array(json_object('UUID', uuid, 'Media', media, 'Use', json(ifnull(used, '{}')))) FROM
				(SELECT uuid, media, json_extract(t.usesjson, '$."' || x.slot || '"') AS used FROM sources x WHERE x.prompt_id = p.id AND uuid IS NOT NULL ORDER BY x.position, x.id)),
			ifnull(q.waiting, 0), ifnull(q.running, 0) > 0, ifnull(q.asking, 0) > 0
		`+promptFrom+` AND `+firstPart+`
		LEFT JOIN (SELECT prompt_id, sum(state = 'queued' AND lane <> 'chat') AS waiting, sum(state = 'running' AND lane <> 'chat') AS running,
			sum(lane = 'chat') AS asking FROM jobs WHERE state IN ('queued','running') GROUP BY prompt_id) q ON q.prompt_id = p.id
		LEFT JOIN prompt_revisions v ON v.part_id = t.id
		  AND v.number = (SELECT max(number) FROM prompt_revisions WHERE part_id = t.id)
		WHERE `+cond+`
		ORDER BY p.position, p.id`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PromptSummary
	for rows.Next() {
		var ps PromptSummary
		p, v := &ps.Prompt, &ps.Latest
		var sources []byte
		if err := rows.Scan(&p.ID, &p.FolderID, &p.Position, &p.Title, &p.DraftText, &p.PresetName, &p.Proposal, &p.Media, &p.edits, &p.remarked,
			&p.Part, &p.PartNumber, &p.PartName, &p.Parts, &p.remarked,
			&v.ID, &v.Number, &v.Text, &v.Source, &v.Note, &v.Created, &ps.Revisions, &ps.Images, &ps.Unseen, &ps.FirstNew, &ps.Thumb, &sources, &ps.Waiting, &ps.Making, &ps.Asking); err != nil {
			return nil, err
		}
		v.PromptID, v.PartID, v.InPart = p.ID, p.Part, p.InPart()
		if err := json.Unmarshal(sources, &ps.Sources); err != nil {
			return nil, err
		}
		out = append(out, ps)
	}
	return out, rows.Err()
}
