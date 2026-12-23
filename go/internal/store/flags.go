package store

import (
	"errors"
	"fmt"
	"slices"
)

// Flags: images picked from anywhere into one list, in an order of the user's,
// for the Flagged page to act on all at once.

// ToggleFlag flags an image, last in the list, or takes the flag away.
// Who flags an image has looked at it: it is no longer new.
func (s *Store) ToggleFlag(imageID int64) (flagged bool, err error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := scanImage(tx.QueryRow(`SELECT `+imageCols+` FROM drips WHERE id = ?`, imageID)); err != nil {
		return false, err
	}
	res, err := tx.Exec(`DELETE FROM flags WHERE drip_id = ?`, imageID)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := tx.Exec(`INSERT INTO flags (drip_id, position) SELECT ?, ifnull(max(position), 0) + 1 FROM flags`, imageID); err != nil {
			return false, err
		}
		if _, err := tx.Exec(`UPDATE drips SET seen = 1 WHERE id = ?`, imageID); err != nil {
			return false, err
		}
		flagged = true
	}
	return flagged, tx.Commit()
}

// SetFlags flags these images, new ones at the end in this order, or takes their flags off.
func (s *Store) SetFlags(ids []int64, on bool) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if on {
			_, err = tx.Exec(`INSERT OR IGNORE INTO flags (drip_id, position)
				SELECT id, (SELECT ifnull(max(position), 0) + 1 FROM flags) FROM drips WHERE id = ?`, id)
			if err == nil {
				_, err = tx.Exec(`UPDATE drips SET seen = 1 WHERE id = ?`, id)
			}
		} else {
			_, err = tx.Exec(`DELETE FROM flags WHERE drip_id = ?`, id)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FlaggedIn lists the flagged images of a prompt.
func (s *Store) FlaggedIn(promptID int64) (map[int64]bool, error) {
	ids, err := idList(s.DB, `SELECT f.drip_id FROM flags f JOIN drips i ON i.id = f.drip_id WHERE i.prompt_id = ?`, promptID)
	out := map[int64]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}

// Flagged lists the flagged images in their order.
func (s *Store) Flagged() ([]Image, error) {
	return s.images(`SELECT ` + imageCols + ` FROM drips WHERE id IN (SELECT drip_id FROM flags)
		ORDER BY (SELECT position FROM flags WHERE drip_id = drips.id), id`)
}

func (s *Store) FlaggedCount() (n int, err error) {
	err = s.DB.QueryRow(`SELECT count(*) FROM flags`).Scan(&n)
	return
}

// MoveFlag puts a flagged image at index among the others.
func (s *Store) MoveFlag(imageID int64, index int) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ids, err := idList(tx, `SELECT drip_id FROM flags ORDER BY position, drip_id`)
	if err != nil {
		return err
	}
	others := make([]int64, 0, len(ids))
	for _, x := range ids {
		if x != imageID {
			others = append(others, x)
		}
	}
	if len(others) == len(ids) {
		return ErrNotFound
	}
	index = max(0, min(index, len(others)))
	order := append(append(append([]int64{}, others[:index]...), imageID), others[index:]...)
	if err := setFlags(tx, order); err != nil {
		return err
	}
	return tx.Commit()
}

// setFlags numbers the flags in this order.
func setFlags(tx querier, order []int64) error {
	for i, id := range order {
		if _, err := tx.Exec(`UPDATE flags SET position = ? WHERE drip_id = ?`, i+1, id); err != nil {
			return err
		}
	}
	return nil
}

// ClearFlags takes all flags away and returns their images in order, for FlagAgain.
func (s *Store) ClearFlags() ([]int64, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ids, err := idList(tx, `SELECT drip_id FROM flags ORDER BY position, drip_id`)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM flags`); err != nil {
		return nil, err
	}
	return ids, tx.Commit()
}

// FlagAgain flags the images in this order, before those flagged since: the Undo
// of ClearFlags. Those deleted meanwhile are left out.
func (s *Store) FlagAgain(ids []int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	since, err := idList(tx, `SELECT drip_id FROM flags ORDER BY position, drip_id`)
	if err != nil {
		return err
	}
	seen := map[int64]bool{}
	var order []int64
	for _, id := range append(append([]int64{}, ids...), since...) {
		if seen[id] {
			continue
		}
		seen[id] = true
		res, err := tx.Exec(`INSERT OR IGNORE INTO flags (drip_id, position) SELECT id, 0 FROM drips WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 || slices.Contains(since, id) {
			order = append(order, id)
		}
	}
	if err := setFlags(tx, order); err != nil {
		return err
	}
	return tx.Commit()
}

// MakeFlaggedAgain queues the flagged images made from a description, in their
// order at the end of the background lane, to be made again with the model preset
// preset, and with unflag takes their flags away. Flagged edits are left out: their
// text does not describe the picture. So are videos.
func (s *Store) MakeFlaggedAgain(preset string, unflag bool) (n int64, err error) {
	if preset == "" {
		return 0, errors.New("choose a model preset")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	ids, err := idList(tx, `SELECT f.drip_id FROM flags f JOIN drips i ON i.id = f.drip_id
		WHERE i.origin NOT IN ('edit', 'start') AND i.media = 'image' ORDER BY f.position, f.drip_id`)
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	var last float64
	if err := tx.QueryRow(`SELECT ifnull(max(position), 0) FROM jobs WHERE lane = 'background' AND state = 'queued'`).Scan(&last); err != nil {
		return 0, err
	}
	t := now()
	var group int64
	for i, id := range ids {
		res, err := tx.Exec(`INSERT INTO jobs (group_id, lane, state, position, prompt_id, params, created_at)
			SELECT ?, 'background', 'queued', ?, prompt_id, json_object('origin', 'regenerate', 'source_drip_id', id, 'preset_name', ?), ?
			FROM drips WHERE id = ?`, group, last+1+float64(i), preset, t, id)
		if err != nil {
			return 0, fmt.Errorf("make the flagged images again: %w", err)
		}
		if group == 0 {
			group, _ = res.LastInsertId()
			if _, err := tx.Exec(`UPDATE jobs SET group_id = id WHERE id = ?`, group); err != nil {
				return 0, err
			}
		}
		if !unflag {
			continue
		}
		if _, err := tx.Exec(`DELETE FROM flags WHERE drip_id = ?`, id); err != nil {
			return 0, err
		}
	}
	return int64(len(ids)), tx.Commit()
}
