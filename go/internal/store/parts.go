package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// PartID names a part of a prompt: a clip of a film, a page of a manga. Every prompt has at least one. A part has its own revisions, draft,
// marks, AI answer and star; the source media, the model preset and the size are those of the prompt. It is a type of its own, so
// that it is never mixed up with the id of a prompt.
type PartID int64

func (p PartID) String() string { return strconv.FormatInt(int64(p), 10) }

// Part is one of a prompt. Its number is its place, so it changes: only the id is ever stored.
type Part struct {
	ID       PartID
	PromptID int64
	Number   int // from 1
	Name     string
}

// RevLabel names a revision for people: "rev5", or "2·5" of part 2. part is 0 in a prompt with only one.
func RevLabel(part, number int) string {
	if part == 0 {
		return "rev" + strconv.Itoa(number)
	}
	return strconv.Itoa(part) + "·" + strconv.Itoa(number)
}

// partNumber is the number of the part of a row of prompt_revisions, or 0 when it is the only one. %s is the table.
const partNumber = `(SELECT iif(count(*) > 1, sum(q.position <= (SELECT position FROM prompt_parts WHERE id = %[1]s.part_id)), 0)
	FROM prompt_parts q WHERE q.prompt_id = %[1]s.prompt_id)`

// revisionPart is that of table v.
var revisionPart = fmt.Sprintf(partNumber, "v")

// Parts lists those of a prompt in their order.
func (s *Store) Parts(promptID int64) ([]Part, error) { return partsOf(s.DB, promptID) }

func partsOf(q querier, promptID int64) ([]Part, error) {
	rows, err := q.Query(`SELECT id, prompt_id, name FROM prompt_parts WHERE prompt_id = ? ORDER BY position, id`, promptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Part
	for rows.Next() {
		p := Part{Number: len(out) + 1}
		if err := rows.Scan(&p.ID, &p.PromptID, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func insertPart(tx querier, promptID int64, position int, name string, draft sql.NullString, marks marks) (PartID, error) {
	res, err := tx.Exec(`INSERT INTO prompt_parts (prompt_id, position, name, draft_text, usesjson, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		promptID, position, name, draft, marks.json(), now())
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err == nil && name != "" {
		err = indexSearch(tx, "part", id, name)
	}
	return PartID(id), err
}

// placeParts numbers the parts of a prompt in this order.
func placeParts(tx querier, ids []PartID) error {
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE prompt_parts SET position = ? WHERE id = ?`, i, id); err != nil {
			return err
		}
	}
	return nil
}

func partIDs(tx querier, promptID int64, without PartID) (ids []PartID, err error) {
	all, err := partsOf(tx, promptID)
	for _, p := range all {
		if p.ID != without {
			ids = append(ids, p.ID)
		}
	}
	return ids, err
}

// AddPart adds one after another part, or as the last one, with the text and the marks of that as they are now, to be changed: nothing
// is saved yet.
func (s *Store) AddPart(from PartID, last bool) (PartID, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	p, err := promptByPart(tx, from)
	if err != nil {
		return 0, err
	}
	if p.Audio() {
		return 0, errors.New("only prompts for images and videos have parts")
	}
	text := p.DraftText.String
	if !p.DraftText.Valid {
		v, err := latestRevision(tx, from)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return 0, err
		}
		text = v.Text
	}
	m, err := marksOf(tx, from)
	if err != nil {
		return 0, err
	}
	ids, err := partIDs(tx, p.ID, 0)
	if err != nil {
		return 0, err
	}
	id, err := insertPart(tx, p.ID, len(ids), "", sql.NullString{String: text, Valid: text != ""}, m)
	if err != nil {
		return 0, err
	}
	at := len(ids)
	if !last {
		at = slices.Index(ids, from) + 1
	}
	if err := placeParts(tx, slices.Insert(ids, at, id)); err != nil {
		return 0, err
	}
	if err := touchPrompt(tx, p.ID); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// PartFromRevision adds a part at the end, from a revision: with its text as rev1 and what it used of the source media. The draft
// of the part it is in stays as it is. In a revision whose selection is not known the new part has the marks of that part now.
func (s *Store) PartFromRevision(revID int64) (PartID, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	v, err := revisionByID(tx, revID)
	if err != nil {
		return 0, err
	}
	p, err := promptByPart(tx, v.PartID)
	if err != nil {
		return 0, err
	}
	if p.Audio() {
		return 0, errors.New("only prompts for images and videos have parts")
	}
	m, err := marksOf(tx, v.PartID)
	if err != nil {
		return 0, err
	}
	ids, err := partIDs(tx, p.ID, 0)
	if err != nil {
		return 0, err
	}
	id, err := insertPart(tx, p.ID, len(ids), "", sql.NullString{}, m)
	if err != nil {
		return 0, err
	}
	if err := placeParts(tx, append(ids, id)); err != nil {
		return 0, err
	}
	var framed Sources
	if v.Known {
		np, err := promptByPart(tx, id)
		if err != nil {
			return 0, err
		}
		if framed, _, err = mark(tx, np, v.Uses); err != nil {
			return 0, err
		}
	}
	if _, err := addRevision(tx, id, v.Text, "copy", "copy of "+v.Label()); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, s.showFrames(framed)
}

func touchPrompt(tx querier, id int64) error {
	_, err := tx.Exec(`UPDATE prompts SET updated_at = ? WHERE id = ?`, now(), id)
	return err
}

// RenamePart names a part, "" = only its number.
func (s *Store) RenamePart(id PartID, name string) error {
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > maxFileName {
		return fmt.Errorf("a name has %d characters at most", maxFileName)
	}
	return s.editPart(id, func(tx querier, _ Prompt) error {
		if _, err := tx.Exec(`UPDATE prompt_parts SET name = ? WHERE id = ?`, name, id); err != nil {
			return err
		}
		return reindexSearch(tx, "part", int64(id), name)
	})
}

// MovePart puts a part at index in its prompt's order; the others are numbered anew.
func (s *Store) MovePart(id PartID, index int) error {
	return s.editPart(id, func(tx querier, p Prompt) error {
		ids, err := partIDs(tx, p.ID, id)
		if err != nil {
			return err
		}
		return placeParts(tx, slices.Insert(ids, max(0, min(index, len(ids))), id))
	})
}

// partJobs matches the jobs of part ?1: those of its revisions, those that start from one of its results, and those of Ask AI.
const partJobs = `(json_extract(params, '$.part_id') = ?1 OR json_extract(params, '$.revision_id') IN (SELECT id FROM prompt_revisions WHERE part_id = ?1)
	OR json_extract(params, '$.source_drip_id') IN (SELECT i.id FROM drips i JOIN prompt_revisions v ON v.id = i.prompt_revision_id WHERE v.part_id = ?1))`

// PartContents counts what deleting a part takes with it.
func (s *Store) PartContents(id PartID) (revisions, images, jobs int, err error) {
	err = s.DB.QueryRow(`SELECT (SELECT count(*) FROM prompt_revisions WHERE part_id = ?1),
		(SELECT count(*) FROM drips i JOIN prompt_revisions v ON v.id = i.prompt_revision_id WHERE v.part_id = ?1),
		(SELECT count(*) FROM jobs WHERE state IN ('queued', 'running') AND `+partJobs+`)`, id).Scan(&revisions, &images, &jobs)
	return
}

// DeletePart deletes a part with its revisions, their results and its jobs. The source media stay, as they belong to all parts. The only
// part stays: that would be the prompt.
func (s *Store) DeletePart(id PartID) error {
	p, err := s.PromptOfPart(id)
	if err != nil {
		return err
	}
	if p.Parts < 2 {
		return errors.New("a prompt has at least one part")
	}
	const its = `SELECT i.id FROM drips i JOIN prompt_revisions v ON v.id = i.prompt_revision_id WHERE v.part_id = ?1`
	return s.deleteWithImages(`SELECT file FROM drips WHERE id IN (`+its+`)`, int64(id), func(tx querier) error {
		for _, q := range []string{
			`DELETE FROM jobs WHERE ` + partJobs,
			`DELETE FROM search WHERE kind = 'drip' AND ref_id IN (` + its + `)`,
			`DELETE FROM search WHERE kind IN ('revision', 'note') AND ref_id IN (SELECT id FROM prompt_revisions WHERE part_id = ?1)`,
			`DELETE FROM search WHERE kind = 'part' AND ref_id = ?1`,
			`DELETE FROM drips WHERE id IN (` + its + `)`,
			`DELETE FROM prompt_revisions WHERE part_id = ?1`,
			`DELETE FROM prompt_parts WHERE id = ?1`,
		} {
			if _, err := tx.Exec(q, id); err != nil {
				return err
			}
		}
		ids, err := partIDs(tx, p.ID, id)
		if err != nil {
			return err
		}
		if err := placeParts(tx, ids); err != nil {
			return err
		}
		return touchPrompt(tx, p.ID)
	})
}

// ---- the marks

// marks are what the next results of a part do with the source media, by their places. What is in no part's marks is not used.
type marks map[int64]Use

func (m marks) json() string {
	if m == nil {
		m = marks{}
	}
	b, _ := json.Marshal(m) // nothing in it can fail
	return string(b)
}

func marksOf(q querier, part PartID) (m marks, err error) {
	var b []byte
	if err := q.QueryRow(`SELECT usesjson FROM prompt_parts WHERE id = ?`, part).Scan(&b); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	return m, json.Unmarshal(b, &m)
}

// use is how x is used. One that was never used shows the frame chosen last.
func (m marks) use(x Source) Use {
	u := m[x.Slot]
	if u.Frame == 0 {
		u.Frame = x.Use.Frame
	}
	return u
}

func writeMarks(tx querier, part PartID, m marks) error {
	_, err := tx.Exec(`UPDATE prompt_parts SET usesjson = ? WHERE id = ?`, m.json(), part)
	return err
}

// writeUse marks what is in a place.
func writeUse(tx querier, part PartID, slot int64, use Use) error {
	b, _ := json.Marshal(use)
	_, err := tx.Exec(`UPDATE prompt_parts SET usesjson = json_set(usesjson, '$."' || ? || '"', json(?)) WHERE id = ?`, slot, string(b), part)
	return err
}

// editPart runs fn on a part in a transaction, and marks it and its prompt changed: it is the one shown first from now on.
func (s *Store) editPart(id PartID, fn func(tx querier, p Prompt) error) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := promptByPart(tx, id)
	if err != nil {
		return err
	}
	if err := fn(tx, p); err != nil {
		return err
	}
	if err := touchPart(tx, id); err != nil {
		return err
	}
	if err := touchPrompt(tx, p.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func touchPart(tx querier, id PartID) error {
	_, err := tx.Exec(`UPDATE prompt_parts SET updated_at = ? WHERE id = ?`, now(), id)
	return err
}
