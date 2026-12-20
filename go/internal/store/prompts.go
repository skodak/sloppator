package store

import (
	"database/sql"
	"errors"
)

// Prompt is an ordered item in a folder; its text lives in versions.
type Prompt struct {
	ID         int64
	FolderID   int64
	Position   int
	Title      string
	DraftText  sql.NullString
	ConfigName sql.NullString
	NeedsWork  bool
	// Proposal is the pending AI answer (Valid: one is waiting).
	Proposal sql.NullString
	// Kind is KindGenerate or KindEdit.
	Kind string
	// Base is the image the next edits start from, if not the start image.
	Base sql.NullInt64
}

// Kinds of prompts: the text describes an image, or says what to change in one.
const (
	KindGenerate = "generate"
	KindEdit     = "edit"
)

// Edits tells that the text is an instruction to change an image.
func (p Prompt) Edits() bool { return p.Kind == KindEdit }

// Version is one immutable text of a prompt. Number 0 is the start of an edit: no
// text, only the start image.
type Version struct {
	ID       int64
	PromptID int64
	Number   int
	Text     string
	Source   string
	Note     string
	Created  string // RFC 3339 UTC
}

// PromptSummary is a prompt with what a listing shows. Latest.Number is 0
// for a prompt with no saved text yet.
type PromptSummary struct {
	Prompt
	Latest Version
	Images int
	Unseen int
	// Thumb is the starred image, else the newest image ("" = none).
	Thumb string // image uuid
}

const promptCols = `id, folder_id, position, title, draft_text, config_name, needs_work, proposal_text, kind, base_image_id`

func scanPrompt(r interface{ Scan(...any) error }) (Prompt, error) {
	var p Prompt
	err := r.Scan(&p.ID, &p.FolderID, &p.Position, &p.Title, &p.DraftText, &p.ConfigName, &p.NeedsWork, &p.Proposal, &p.Kind, &p.Base)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

const versionCols = `id, prompt_id, number, text, source, note, created_at`

func scanVersion(r interface{ Scan(...any) error }) (Version, error) {
	var v Version
	err := r.Scan(&v.ID, &v.PromptID, &v.Number, &v.Text, &v.Source, &v.Note, &v.Created)
	if errors.Is(err, sql.ErrNoRows) {
		return v, ErrNotFound
	}
	return v, err
}

// Prompt returns a prompt by id.
func (s *Store) Prompt(id int64) (Prompt, error) {
	return scanPrompt(s.DB.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, id))
}

// LatestVersion returns the prompt's current (highest-numbered) version.
func (s *Store) LatestVersion(promptID int64) (Version, error) {
	return latestVersion(s.DB, promptID)
}

func latestVersion(q querier, promptID int64) (Version, error) {
	return scanVersion(q.QueryRow(`SELECT `+versionCols+` FROM prompt_versions
		WHERE prompt_id = ? ORDER BY number DESC LIMIT 1`, promptID))
}

// CreatePrompt appends a prompt to a folder with text as its v1.
func (s *Store) CreatePrompt(folderID int64, text, source string) (Prompt, Version, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Prompt{}, Version{}, err
	}
	defer tx.Rollback()
	p, v, err := createPrompt(tx, folderID, text, source)
	if err != nil {
		return Prompt{}, Version{}, err
	}
	return p, v, tx.Commit()
}

func createPrompt(tx querier, folderID int64, text, source string) (Prompt, Version, error) {
	pos, err := nextPosition(tx, folderID)
	if err != nil {
		return Prompt{}, Version{}, err
	}
	t := now()
	res, err := tx.Exec(`INSERT INTO prompts (folder_id, position, created_at, updated_at)
		VALUES (?, ?, ?, ?)`, folderID, pos, t, t)
	if err != nil {
		return Prompt{}, Version{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Prompt{}, Version{}, err
	}
	v, err := addVersion(tx, id, text, source, "")
	if err != nil {
		return Prompt{}, Version{}, err
	}
	return Prompt{ID: id, FolderID: folderID, Position: pos, Kind: KindGenerate}, v, nil
}

// AddVersion appends a new version to a prompt.
func (s *Store) AddVersion(promptID int64, text, source, note string) (Version, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Version{}, err
	}
	defer tx.Rollback()
	v, err := addVersion(tx, promptID, text, source, note)
	if err != nil {
		return Version{}, err
	}
	return v, tx.Commit()
}

func addVersion(tx querier, promptID int64, text, source, note string) (Version, error) {
	var n int
	if err := tx.QueryRow(`SELECT ifnull(max(number), 0) + 1 FROM prompt_versions WHERE prompt_id = ?`,
		promptID).Scan(&n); err != nil {
		return Version{}, err
	}
	t := now()
	res, err := tx.Exec(`INSERT INTO prompt_versions (prompt_id, number, text, source, note, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, promptID, n, text, source, note, t)
	if err != nil {
		return Version{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Version{}, err
	}
	if _, err := tx.Exec(`UPDATE prompts SET updated_at = ? WHERE id = ?`, t, promptID); err != nil {
		return Version{}, err
	}
	if err := indexSearch(tx, "version", id, text); err != nil {
		return Version{}, err
	}
	return Version{ID: id, PromptID: promptID, Number: n, Text: text, Source: source, Note: note, Created: t}, nil
}

// FindOrCreatePrompt returns the prompt in folderID whose current version
// has exactly this text, or appends a new prompt with it as v1. Text is
// compared byte for byte: formatting is part of the prompt.
func (s *Store) FindOrCreatePrompt(folderID int64, text, source string) (Prompt, Version, bool, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Prompt{}, Version{}, false, err
	}
	defer tx.Rollback()
	row := tx.QueryRow(`SELECT p.id FROM prompts p
		JOIN prompt_versions v ON v.prompt_id = p.id
		WHERE p.folder_id = ? AND v.text = ? AND p.kind = 'generate'
		  AND v.number = (SELECT max(number) FROM prompt_versions WHERE prompt_id = p.id)
		ORDER BY p.position, p.id LIMIT 1`, folderID, text)
	var id int64
	switch err := row.Scan(&id); {
	case err == nil:
		p, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, id))
		if err != nil {
			return Prompt{}, Version{}, false, err
		}
		v, err := latestVersion(tx, id)
		return p, v, false, err
	case !errors.Is(err, sql.ErrNoRows):
		return Prompt{}, Version{}, false, err
	}
	p, v, err := createPrompt(tx, folderID, text, source)
	if err != nil {
		return Prompt{}, Version{}, false, err
	}
	return p, v, true, tx.Commit()
}

// InheritedConfig returns the config name that applies to a prompt: its
// own, else the nearest folder's above it, else "".
func (s *Store) InheritedConfig(promptID int64) (string, error) {
	var name sql.NullString
	err := s.DB.QueryRow(`WITH RECURSIVE up(id, parent_id, config_name, depth) AS (
			SELECT f.id, f.parent_id, f.config_name, 1 FROM folders f
			JOIN prompts p ON p.folder_id = f.id WHERE p.id = ?1
			UNION ALL
			SELECT f.id, f.parent_id, f.config_name, up.depth + 1 FROM folders f
			JOIN up ON f.id = up.parent_id)
		SELECT coalesce(
			(SELECT config_name FROM prompts WHERE id = ?1),
			(SELECT config_name FROM up WHERE config_name IS NOT NULL ORDER BY depth LIMIT 1))`,
		promptID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return name.String, err
}

// Prompts lists a folder's prompts in their manual order, each with its
// current version (if any), image counts and thumbnail.
func (s *Store) Prompts(folderID int64) ([]PromptSummary, error) {
	rows, err := s.DB.Query(`SELECT p.id, p.folder_id, p.position, p.title, p.draft_text, p.config_name, p.needs_work, p.proposal_text, p.kind, p.base_image_id,
			ifnull(v.id, 0), ifnull(v.number, 0), ifnull(v.text, ''), ifnull(v.source, ''), ifnull(v.note, ''), ifnull(v.created_at, ''),
			(SELECT count(*) FROM images i WHERE i.prompt_id = p.id),
			(SELECT count(*) FROM images i WHERE i.prompt_id = p.id AND i.seen = 0),
			ifnull((SELECT uuid FROM images i WHERE i.prompt_id = p.id ORDER BY i.favorite DESC, i.id DESC LIMIT 1), '')
		FROM prompts p
		LEFT JOIN prompt_versions v ON v.prompt_id = p.id
		  AND v.number = (SELECT max(number) FROM prompt_versions WHERE prompt_id = p.id)
		WHERE p.folder_id = ?
		ORDER BY p.position, p.id`, folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PromptSummary
	for rows.Next() {
		var ps PromptSummary
		p, v := &ps.Prompt, &ps.Latest
		if err := rows.Scan(&p.ID, &p.FolderID, &p.Position, &p.Title, &p.DraftText, &p.ConfigName, &p.NeedsWork, &p.Proposal, &p.Kind, &p.Base,
			&v.ID, &v.Number, &v.Text, &v.Source, &v.Note, &v.Created, &ps.Images, &ps.Unseen, &ps.Thumb); err != nil {
			return nil, err
		}
		v.PromptID = p.ID
		out = append(out, ps)
	}
	return out, rows.Err()
}
