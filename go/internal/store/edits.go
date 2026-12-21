package store

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"time"
)

// ErrStart: the image an edit began with stays as long as its prompt.
var ErrStart = errors.New("the start image goes only with its whole prompt")

// CreateEditPrompt adds a prompt that edits an image, still without one, last in
// the folder.
func (s *Store) CreateEditPrompt(folderID int64) (Prompt, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Prompt{}, err
	}
	defer tx.Rollback()
	if _, err := scanFolder(tx.QueryRow(`SELECT `+folderCols+` FROM folders WHERE id = ?`, folderID)); err != nil {
		return Prompt{}, err
	}
	pos, err := nextPosition(tx, folderID)
	if err != nil {
		return Prompt{}, err
	}
	t := now()
	res, err := tx.Exec(`INSERT INTO prompts (folder_id, position, kind, created_at, updated_at) VALUES (?, ?, 'edit', ?, ?)`,
		folderID, pos, t, t)
	if err != nil {
		return Prompt{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Prompt{}, err
	}
	p, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, id))
	if err != nil {
		return Prompt{}, err
	}
	return p, tx.Commit()
}

// SetStart gives an edit prompt the image it starts from, once and for good. from is
// the image it is a copy of, 0 for a file; note says which file.
func (s *Store) SetStart(promptID int64, pngData []byte, from int64, note string) (Image, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Image{}, err
	}
	defer tx.Rollback()
	p, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, promptID))
	if err != nil {
		return Image{}, err
	}
	if !p.Edits() {
		return Image{}, errors.New("this prompt does not edit an image")
	}
	if _, err := latestVersion(tx, promptID); err == nil {
		return Image{}, errors.New("this prompt has its start image already")
	} else if !errors.Is(err, ErrNotFound) {
		return Image{}, err
	}
	img, undo, err := s.addStart(tx, promptID, pngData, from, note)
	if err != nil {
		return Image{}, err
	}
	if err := tx.Commit(); err != nil {
		undo()
		return Image{}, err
	}
	return img, nil
}

func (s *Store) addStart(tx querier, promptID int64, pngData []byte, from int64, note string) (Image, func(), error) {
	c, err := png.DecodeConfig(bytes.NewReader(pngData))
	if err != nil {
		return Image{}, nil, fmt.Errorf("start image: %w", err)
	}
	t := now()
	res, err := tx.Exec(`INSERT INTO prompt_versions (prompt_id, number, text, source, note, created_at)
		VALUES (?, 0, '', 'edit', ?, ?)`, promptID, note, t)
	if err != nil {
		return Image{}, nil, err
	}
	version, err := res.LastInsertId()
	if err != nil {
		return Image{}, nil, err
	}
	if note != "" { // the file's name or "copy of image #N": found by search, as other notes
		if err := indexSearch(tx, "note", version, note); err != nil {
			return Image{}, nil, err
		}
	}
	img := Image{PromptID: promptID, VersionID: version, Origin: "start", SourceImageID: nullID(from), CreatedAt: time.Now(),
		Size: fmt.Sprintf("%dx%d", c.Width, c.Height), Request: []byte("{}"), Seen: true}
	undo, err := s.addImage(tx, &img, pngData)
	if err != nil {
		return Image{}, nil, err
	}
	if _, err := tx.Exec(`UPDATE prompts SET updated_at = ? WHERE id = ?`, t, promptID); err != nil {
		undo()
		return Image{}, nil, err
	}
	return img, undo, nil
}

// copyStart gives prompt to the start image of prompt from, if that has one (else
// undo is nil).
func (s *Store) copyStart(tx querier, from, to int64) (undo func(), err error) {
	img, err := startImage(tx, from)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	v, err := scanVersion(tx.QueryRow(`SELECT `+versionCols+` FROM prompt_versions WHERE id = ?`, img.VersionID))
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, filepath.FromSlash(img.File)))
	if err != nil {
		return nil, err
	}
	_, undo, err = s.addStart(tx, to, data, img.ID, v.Note)
	return undo, err
}

func startImage(q querier, promptID int64) (Image, error) {
	return scanImage(q.QueryRow(`SELECT `+imageCols+` FROM images WHERE prompt_id = ? AND origin = 'start'`, promptID))
}

// BaseImage is the image the next edits of a prompt start from.
func (s *Store) BaseImage(p Prompt) (Image, error) {
	if p.Base.Valid {
		if img, err := s.Image(p.Base.Int64); !errors.Is(err, ErrNotFound) {
			return img, err
		}
	}
	return startImage(s.DB, p.ID)
}

// StartSource is the image of the stash that an edit began with a copy of, or
// ErrNotFound: it began with a file, or that image is gone.
func (s *Store) StartSource(promptID int64) (Image, error) {
	img, err := startImage(s.DB, promptID)
	if err != nil {
		return Image{}, err
	}
	if !img.SourceImageID.Valid {
		return Image{}, ErrNotFound
	}
	return s.Image(img.SourceImageID.Int64)
}

// SetBase makes the next edits of the image's prompt start from it.
func (s *Store) SetBase(imageID int64) error {
	res, err := s.DB.Exec(`UPDATE prompts SET updated_at = ?2,
			base_image_id = (SELECT nullif(?1, id) FROM images WHERE prompt_id = prompts.id AND origin = 'start')
		WHERE kind = 'edit' AND id = (SELECT prompt_id FROM images WHERE id = ?1)`, imageID, now())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkViewed notes that an image was looked at now.
func (s *Store) MarkViewed(id int64) error {
	_, err := s.DB.Exec(`UPDATE images SET viewed_at = ? WHERE id = ?`, now(), id)
	return err
}

// LastViewed lists the images looked at last, and then the newest others. Start
// images are left out: they are copies.
func (s *Store) LastViewed(limit int) ([]Image, error) {
	return s.images(`SELECT `+imageCols+` FROM images WHERE origin <> 'start'
		ORDER BY viewed_at DESC NULLS LAST, id DESC LIMIT ?`, limit)
}
