package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// JobMarked is the state of a job that waits until it is started by hand: an
// image marked to be made again later, with another image model.
const JobMarked = "marked"

const markedOf = `state = 'marked' AND json_extract(params, '$.source_image_id') = ?`

// ToggleMark marks an image to be made again later, or takes the mark away. Only
// an image made from a description can be: the text of an edit does not
// describe its picture.
func (s *Store) ToggleMark(imageID int64) (marked bool, err error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	img, err := scanImage(tx.QueryRow(`SELECT `+imageCols+` FROM images WHERE id = ?`, imageID))
	if err != nil {
		return false, err
	}
	if img.Origin == "edit" || img.Origin == "start" {
		return false, errors.New("only an image made from a description can be made again")
	}
	res, err := tx.Exec(`DELETE FROM jobs WHERE `+markedOf, imageID)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		t := now()
		res, err := tx.Exec(`INSERT INTO jobs (group_id, lane, state, position, prompt_id, params, created_at)
			VALUES (0, 'background', 'marked', 0, ?, json_object('origin', 'replay', 'source_image_id', ?), ?)`, img.PromptID, imageID, t)
		if err != nil {
			return false, err
		}
		id, _ := res.LastInsertId()
		if _, err := tx.Exec(`UPDATE jobs SET group_id = id, position = id WHERE id = ?`, id); err != nil {
			return false, err
		}
		marked = true
	}
	return marked, tx.Commit()
}

// MarkedIn lists the marked images of a prompt.
func (s *Store) MarkedIn(promptID int64) (map[int64]bool, error) {
	ids, err := idList(s.DB, `SELECT json_extract(params, '$.source_image_id') FROM jobs WHERE state = 'marked' AND prompt_id = ?`, promptID)
	out := map[int64]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}

// Marked lists the marked images, in the order they were marked.
func (s *Store) Marked() ([]Image, error) {
	return s.images(`SELECT ` + imageCols + ` FROM images WHERE id IN
		(SELECT json_extract(params, '$.source_image_id') FROM jobs WHERE state = 'marked')
		ORDER BY (SELECT min(j.id) FROM jobs j WHERE j.state = 'marked' AND json_extract(j.params, '$.source_image_id') = images.id)`)
}

// MarkedCount counts the marked images.
func (s *Store) MarkedCount() (n int, err error) {
	err = s.DB.QueryRow(`SELECT count(*) FROM jobs WHERE state = 'marked'`).Scan(&n)
	return
}

// StartMarked queues all marked images at the end of the background lane, to be
// made with the image model config; the marks are gone then.
func (s *Store) StartMarked(config string) (n int64, err error) {
	if config == "" {
		return 0, errors.New("choose an image model")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var last sql.NullFloat64
	if err := tx.QueryRow(`SELECT max(position) FROM jobs WHERE lane = 'background' AND state = 'queued'`).Scan(&last); err != nil {
		return 0, err
	}
	var first int64
	if err := tx.QueryRow(`SELECT ifnull(min(id), 0) FROM jobs WHERE state = 'marked'`).Scan(&first); err != nil {
		return 0, err
	}
	// In the order they were marked, behind what waits; one group, as one click of Generate many.
	res, err := tx.Exec(`UPDATE jobs SET state = 'queued', group_id = ?2, created_at = ?3,
			position = ?1 + 1 + (id - ?2), params = json_set(params, '$.config_name', ?4)
		WHERE state = 'marked'`, last.Float64, first, now(), config)
	if err != nil {
		return 0, fmt.Errorf("start the marked images: %w", err)
	}
	if n, err = res.RowsAffected(); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}
