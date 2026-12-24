package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const imageCols = `id, uuid, prompt_id, prompt_revision_id, job_id, origin, source_drip_id, created_at, file,
	preset_name, endpoint, model, prompt, negative_prompt, size, seed, steps, guidance_scale,
	loras, request, duration_ms, favorite, seen, media, length_ms, settingsjson, lineagejson`

func scanImage(r interface{ Scan(...any) error }) (Image, error) {
	var (
		img        Image
		created    string
		loras      string
		request    string
		durationMS int64
		lengthMS   int64
		settings   string
		lineage    string
		guidance   sql.NullFloat64
	)
	err := r.Scan(&img.ID, &img.UUID, &img.PromptID, &img.RevisionID, &img.JobID, &img.Origin, &img.SourceImageID,
		&created, &img.File, &img.PresetName, &img.Endpoint, &img.Model, &img.Prompt, &img.NegativePrompt,
		&img.Size, &img.Seed, &img.Steps, &guidance, &loras, &request, &durationMS, &img.Favorite, &img.Seen,
		&img.Media, &lengthMS, &settings, &lineage)
	if errors.Is(err, sql.ErrNoRows) {
		return img, ErrNotFound
	}
	if err != nil {
		return img, err
	}
	img.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	if guidance.Valid {
		img.GuidanceScale = &guidance.Float64
	}
	_ = json.Unmarshal([]byte(loras), &img.LoRAs)
	img.Request = json.RawMessage(request)
	img.Duration = time.Duration(durationMS) * time.Millisecond
	img.Length = time.Duration(lengthMS) * time.Millisecond
	img.Settings = json.RawMessage(settings)
	img.Lineage = parseLineage(lineage)
	return img, nil
}

func (s *Store) images(query string, args ...any) ([]Image, error) {
	return imagesOf(s.DB, query, args...)
}

func imagesOf(q querier, query string, args ...any) ([]Image, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Image
	for rows.Next() {
		img, err := scanImage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, img)
	}
	return out, rows.Err()
}

// Images lists a prompt's images, newest first.
func (s *Store) Images(promptID int64) ([]Image, error) {
	return s.images(`SELECT `+imageCols+` FROM drips WHERE prompt_id = ? ORDER BY id DESC`, promptID)
}

func (s *Store) Image(id int64) (Image, error) {
	return scanImage(s.DB.QueryRow(`SELECT `+imageCols+` FROM drips WHERE id = ?`, id))
}

func (s *Store) ImageByUUID(uuid string) (Image, error) {
	return scanImage(s.DB.QueryRow(`SELECT `+imageCols+` FROM drips WHERE uuid = ?`, uuid))
}

// SetFavorite stars an image, making it its prompt's tile, or takes the star
// off (the tile is then the newest image). A prompt has at most one starred
// image: starring one unstars the rest.
func (s *Store) SetFavorite(id int64, on bool) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE drips SET favorite = ? WHERE id = ?`, on, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if on {
		if _, err := tx.Exec(`UPDATE drips SET favorite = 0
			WHERE favorite = 1 AND id <> ?1 AND prompt_id = (SELECT prompt_id FROM drips WHERE id = ?1)`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeletedImage is what Undo needs to put a deleted image back: the row, the
// links that pointed at it, and its files parked under <data>/undo/.
type DeletedImage struct {
	Image
	Sources []int64       // images whose source_drip_id was this one
	Waiting []Job         // jobs that were to start from it
	Places  []Place       // in collections
	Base    bool          // the edits of its prompt were to start from it
	Flag    sql.NullInt64 // its place among the flagged images
}

func (s *Store) undoDir() string { return filepath.Join(s.Dir, "undo") }

// ParkedThumb is the thumbnail of a deleted image or archive file while Undo can bring it back.
func (s *Store) ParkedThumb(file string) string { return ThumbFile(s.parked(file)) }

func (s *Store) parked(file string) string {
	return filepath.Join(s.undoDir(), filepath.Base(filepath.FromSlash(file)))
}

// DeleteImage deletes an image at once, parking its files so UndoDelete can
// restore it; ForgetDeleted (or PurgeUndo at startup) drops them for good.
func (s *Store) DeleteImage(id int64) (*DeletedImage, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	img, err := scanImage(tx.QueryRow(`SELECT `+imageCols+` FROM drips WHERE id = ?`, id))
	if err != nil {
		return nil, err
	}
	if img.Origin == "start" { // of an edit; a video can do without
		var edits bool
		if err := tx.QueryRow(`SELECT kind = 'edit' FROM prompts WHERE id = ?`, img.PromptID).Scan(&edits); err != nil {
			return nil, err
		} else if edits {
			return nil, ErrStart
		}
	}
	d := &DeletedImage{Image: img}
	if err := tx.QueryRow(`SELECT ifnull(base_drip_id = ?, 0) FROM prompts WHERE id = ?`, id, img.PromptID).Scan(&d.Base); err != nil {
		return nil, err
	}
	if err := tx.QueryRow(`SELECT (SELECT position FROM flags WHERE drip_id = ?)`, id).Scan(&d.Flag); err != nil {
		return nil, err
	}
	if d.Sources, err = idList(tx, `SELECT id FROM drips WHERE source_drip_id = ?`, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM search WHERE kind = 'drip' AND ref_id = ?`, id); err != nil {
		return nil, err
	}
	if d.Places, err = placesOf(tx, id); err != nil {
		return nil, err
	}
	// The jobs that start from it go too, also the failed ones, which could be
	// sent again. A running one has the picture already and may finish (AddImage).
	const its = `(?1 IN (json_extract(params, '$.source_drip_id'), json_extract(params, '$.last_drip_id'))
		OR ?1 IN (SELECT value FROM json_each(params, '$.picture_drip_ids')))`
	if d.Waiting, err = jobsOf(tx, `SELECT `+jobCols+` FROM jobs WHERE state = 'queued' AND `+its, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM jobs WHERE state IN ('queued', 'failed', 'cancelled') AND `+its, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM drips WHERE id = ?`, id); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(s.undoDir(), 0o700); err != nil {
		return nil, err
	}
	abs := filepath.Join(s.Dir, filepath.FromSlash(img.File))
	park := s.parked(img.File)
	if err := moveFiles(abs, park); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		_ = moveFiles(park, abs)
		return nil, err
	}
	return d, nil
}

// UndoDelete puts a deleted image back as it was, with its waiting jobs. The
// id and uuid are the same.
func (s *Store) UndoDelete(d *DeletedImage) error {
	img := d.Image
	park := s.parked(img.File)
	abs := filepath.Join(s.Dir, filepath.FromSlash(img.File))
	if _, err := os.Stat(park); err != nil {
		return errors.New("the deleted image's file is gone; it cannot be restored")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	loras, _ := json.Marshal(img.LoRAs)
	if img.LoRAs == nil {
		loras = []byte("[]")
	}
	_, err = tx.Exec(`INSERT INTO drips (`+imageCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		img.ID, img.UUID, img.PromptID, img.RevisionID, img.JobID, img.Origin, img.SourceImageID,
		img.CreatedAt.UTC().Format(time.RFC3339Nano), img.File, img.PresetName, img.Endpoint, img.Model,
		img.Prompt, img.NegativePrompt, img.Size, img.Seed, img.Steps, img.GuidanceScale,
		string(loras), string(img.Request), img.Duration.Milliseconds(), img.Favorite, img.Seen,
		img.Media, img.Length.Milliseconds(), string(img.Settings), img.Lineage.json())
	if err != nil {
		return err
	}
	if d.Flag.Valid {
		if _, err := tx.Exec(`INSERT INTO flags (drip_id, position) VALUES (?, ?)`, img.ID, d.Flag.Int64); err != nil {
			return err
		}
	}
	for _, j := range d.Waiting {
		if _, err := tx.Exec(`INSERT INTO jobs (group_id, lane, state, position, prompt_id, params, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			j.GroupID, j.Lane, j.State, j.Position, j.PromptID, string(j.Params), j.Created); err != nil {
			return err
		}
	}
	// Another image may have been starred since: that newer choice stays.
	if _, err := tx.Exec(`UPDATE drips SET favorite = 0 WHERE id = ?1 AND EXISTS
		(SELECT 1 FROM drips o WHERE o.prompt_id = drips.prompt_id AND o.id <> ?1 AND o.favorite = 1)`, img.ID); err != nil {
		return err
	}
	if err := putBack(tx, img.ID, d.Places); err != nil {
		return err
	}
	if d.Base { // unless another one was chosen since
		if _, err := tx.Exec(`UPDATE prompts SET base_drip_id = ? WHERE id = ? AND base_drip_id IS NULL`, img.ID, img.PromptID); err != nil {
			return err
		}
	}
	for _, src := range d.Sources {
		if _, err := tx.Exec(`UPDATE drips SET source_drip_id = ? WHERE id = ? AND source_drip_id IS NULL`, img.ID, src); err != nil {
			return err
		}
	}
	if err := indexSearch(tx, "drip", img.ID, img.Prompt); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return err
	}
	if err := moveFiles(park, abs); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		_ = moveFiles(abs, park)
		return err
	}
	return nil
}

// ForgetDeleted removes a deleted image's parked files for good.
func (s *Store) ForgetDeleted(d *DeletedImage) {
	removeFiles(s.parked(d.File))
}

// PurgeUndo removes every parked file (Undo does not survive a restart).
func (s *Store) PurgeUndo() error {
	return os.RemoveAll(s.undoDir())
}
