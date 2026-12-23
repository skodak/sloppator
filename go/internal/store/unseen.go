package store

import (
	"database/sql"
	"errors"
	"time"
)

// NewImage is an image nobody has looked at yet, with its place.
type NewImage struct {
	ID       int64
	UUID     string
	PromptID int64
	FolderID int64
	Prompt   string // its title
	Media    string
	Length   time.Duration // of a video
}

const newImageQuery = `SELECT i.id, i.uuid, p.id, p.folder_id, p.title, i.media, i.length_ms FROM drips i JOIN prompts p ON p.id = i.prompt_id `

func scanNewImage(r interface{ Scan(...any) error }) (n NewImage, err error) {
	var ms int64
	err = r.Scan(&n.ID, &n.UUID, &n.PromptID, &n.FolderID, &n.Prompt, &n.Media, &ms)
	n.Length = time.Duration(ms) * time.Millisecond
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

// NewImages lists the oldest new images of all prompts, in the order they were made.
func (s *Store) NewImages(limit int) ([]NewImage, error) {
	rows, err := s.DB.Query(newImageQuery+`WHERE i.seen = 0 ORDER BY i.id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NewImage
	for rows.Next() {
		n, err := scanNewImage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// NextNewImage is the first new image made after the image id, which may be deleted; after
// the last one the oldest. ErrNotFound: nothing is new.
func (s *Store) NextNewImage(id int64) (NewImage, error) {
	return scanNewImage(s.DB.QueryRow(newImageQuery+`WHERE i.seen = 0 ORDER BY i.id <= ?, i.id LIMIT 1`, id))
}

// ImagePlace is where an image is, new or not.
func (s *Store) ImagePlace(id int64) (NewImage, error) {
	return scanNewImage(s.DB.QueryRow(newImageQuery+`WHERE i.id = ?`, id))
}

// MarkAllSeen marks every new image as seen and returns them, for MarkNew.
func (s *Store) MarkAllSeen() ([]int64, error) {
	rows, err := s.DB.Query(`UPDATE drips SET seen = 1 WHERE seen = 0 RETURNING id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// MarkNew makes images new again; those deleted or flagged since are left out.
func (s *Store) MarkNew(ids []int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE drips SET seen = 0 WHERE id = ? AND id NOT IN (SELECT drip_id FROM flags)`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
