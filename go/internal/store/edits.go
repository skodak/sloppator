package store

import (
	"bytes"
	"cmp"
	"database/sql"
	"encoding/json"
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

// SetStart gives an edit the image it starts from, once and for good, or a video prompt one more.
// The first one of a video prompt is what the video begins with; more only wait there (SetStartUse). from is
// the image it is a copy of, 0 for a file; note says which file.
func (s *Store) SetStart(promptID int64, pngData []byte, from int64, note string) (Image, error) {
	return s.setStart(promptID, pngData, from, note, StartUse{}, Lineage{})
}

// SetStartItem is SetStart with a copy of an archive item.
func (s *Store) SetStartItem(promptID int64, pngData []byte, item ArchiveFile) (Image, error) {
	return s.setStart(promptID, pngData, 0, cmp.Or(item.Name, "copy from an archive"), StartUse{}, Lineage{Origin: item.Origin(), Item: item.ID, ItemUUID: item.UUID})
}

func (s *Store) setStart(promptID int64, pngData []byte, from int64, note string, use StartUse, made Lineage) (Image, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Image{}, err
	}
	defer tx.Rollback()
	p, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, promptID))
	if err != nil {
		return Image{}, err
	}
	if !p.Edits() && !p.Video() {
		return Image{}, errors.New("this prompt does not begin with an image")
	}
	if p.Video() {
		starts, err := startImages(tx, promptID)
		if err != nil {
			return Image{}, err
		}
		use.First = len(starts) == 0
	} else if _, err := latestRevision(tx, promptID); err == nil {
		return Image{}, errors.New("this prompt has its start image already")
	} else if !errors.Is(err, ErrNotFound) {
		return Image{}, err
	}
	img, undo, err := s.addStart(tx, promptID, pngData, from, note, use, made)
	if err != nil {
		return Image{}, err
	}
	if err := tx.Commit(); err != nil {
		undo()
		return Image{}, err
	}
	return img, nil
}

// StartUse is what the next videos do with a start image: begin with it, end with it, both or neither.
type StartUse struct {
	First bool `json:"first"`
	Last  bool `json:"last"`
	// Off keeps it from the models that get all start images as pictures (gen.TakesPictures).
	Off bool `json:"off,omitempty"`
	// At is the frame (from 1) of the video that the image was taken from, 0 for its last one and for all
	// other images. It never changes.
	At int `json:"at,omitempty"`
}

// Use is that of a start image.
func (i Image) Use() (u StartUse) {
	if string(i.Settings) == "{}" { // the only one there is
		return StartUse{First: true}
	}
	_ = json.Unmarshal(i.Settings, &u)
	return u
}

// SetStartUse changes it for a start image of a video prompt, and takes what is now on from the others.
func (s *Store) SetStartUse(imageID int64, use StartUse) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	img, err := scanImage(tx.QueryRow(`SELECT `+imageCols+` FROM drips WHERE id = ? AND origin = 'start'`, imageID))
	if err != nil {
		return err
	}
	starts, err := startImages(tx, img.PromptID)
	if err != nil {
		return err
	}
	for _, o := range starts {
		u := o.Use()
		if o.ID == imageID {
			u.First, u.Last, u.Off = use.First, use.Last, use.Off
		} else {
			u.First, u.Last = u.First && !use.First, u.Last && !use.Last
		}
		b, _ := json.Marshal(u)
		if _, err := tx.Exec(`UPDATE drips SET settingsjson = ? WHERE id = ?`, string(b), o.ID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE prompts SET updated_at = ? WHERE id = ?`, now(), img.PromptID); err != nil {
		return err
	}
	return tx.Commit()
}

// ContinuedIn is the first prompt that begins with a frame of a video, other than its own (ErrNotFound: none).
func (s *Store) ContinuedIn(video Image) (Prompt, error) { return continuedIn(s.DB, video, -1) }

// continuedIn: at is the frame as in StartUse, -1 for any.
func continuedIn(q querier, video Image, at int) (Prompt, error) {
	return scanPrompt(q.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = (SELECT prompt_id FROM drips
		WHERE origin = 'start' AND source_drip_id = ?1 AND prompt_id <> ?2
			AND ?3 IN (-1, coalesce(json_extract(settingsjson, '$.at'), 0)) ORDER BY id LIMIT 1)`, video.ID, video.PromptID, at))
}

// ContinueHere makes the next videos of the same prompt begin with frame, number at (as in StartUse) of a video: a new
// start image, or the one it has of that frame already.
func (s *Store) ContinueHere(video Image, frame []byte, at int) (Image, error) {
	starts, err := startImages(s.DB, video.PromptID)
	if err != nil {
		return Image{}, err
	}
	var img Image
	for _, o := range starts {
		if o.SourceImageID.Valid && o.SourceImageID.Int64 == video.ID && o.Use().At == at {
			img = o
		}
	}
	if img.ID == 0 {
		if img, err = s.setStart(video.PromptID, frame, video.ID, "a frame of a video", StartUse{At: at}, Lineage{}); err != nil {
			return Image{}, err
		}
	}
	return img, s.SetStartUse(img.ID, StartUse{First: true, Last: img.Use().Last})
}

// ContinueIn makes the videos of another prompt begin with frame, number at (as in StartUse) of a video.
func (s *Store) ContinueIn(promptID int64, video Image, frame []byte, at int) error {
	_, err := s.setStart(promptID, frame, video.ID, "a frame of a video", StartUse{First: true, At: at}, Lineage{})
	return err
}

// ContinueVideo makes the prompt for what comes after a video, right after the prompt of that: it begins with
// frame, number at (as in StartUse) of the video, and has its text as a draft, to be changed. preset is its model preset, ""
// the inherited one. A frame has only one such prompt, asked again it is the one that is there.
func (s *Store) ContinueVideo(video Image, frame []byte, at int, preset string) (Prompt, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Prompt{}, err
	}
	defer tx.Rollback()
	if p, err := continuedIn(tx, video, at); !errors.Is(err, ErrNotFound) {
		return p, err
	}
	from, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, video.PromptID))
	if err != nil {
		return Prompt{}, err
	}
	t := now()
	res, err := tx.Exec(`INSERT INTO prompts (folder_id, position, preset_name, media, draft_text, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, from.FolderID, from.Position, nullString(preset), from.Media, nullString(video.Prompt), t, t)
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
	_, undo, err := s.addStart(tx, id, frame, video.ID, "a frame of a video", StartUse{First: true, At: at}, Lineage{})
	if err != nil {
		return Prompt{}, err
	}
	p, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, id))
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		undo()
		return Prompt{}, err
	}
	return p, nil
}

// addStart puts a start image on revision 0, which it makes when there is none.
func (s *Store) addStart(tx querier, promptID int64, pngData []byte, from int64, note string, use StartUse, lineage Lineage) (Image, func(), error) {
	c, err := png.DecodeConfig(bytes.NewReader(pngData))
	if err != nil {
		return Image{}, nil, fmt.Errorf("start image: %w", err)
	}
	t := now()
	var revision int64
	err = tx.QueryRow(`SELECT id FROM prompt_revisions WHERE prompt_id = ? AND number = 0`, promptID).Scan(&revision)
	made := errors.Is(err, sql.ErrNoRows)
	if made {
		var res sql.Result
		if res, err = tx.Exec(`INSERT INTO prompt_revisions (prompt_id, number, text, source, note, created_at)
			VALUES (?, 0, '', 'edit', ?, ?)`, promptID, note, t); err == nil {
			revision, err = res.LastInsertId()
		}
	}
	if err != nil {
		return Image{}, nil, err
	}
	if made && note != "" { // the file's name or "copy of image #N": found by search, as other notes
		if err := indexSearch(tx, "note", revision, note); err != nil {
			return Image{}, nil, err
		}
	}
	img := Image{PromptID: promptID, RevisionID: revision, Origin: "start", SourceImageID: nullID(from), CreatedAt: time.Now(),
		Size: fmt.Sprintf("%dx%d", c.Width, c.Height), Request: []byte("{}"), Seen: true, Lineage: lineage}
	if img.Settings, err = json.Marshal(use); err != nil {
		return Image{}, nil, err
	}
	undo, err := s.addImage(tx, &img, pngData, nil)
	if err != nil {
		return Image{}, nil, err
	}
	if _, err := tx.Exec(`UPDATE prompts SET updated_at = ? WHERE id = ?`, t, promptID); err != nil {
		undo()
		return Image{}, nil, err
	}
	return img, undo, nil
}

// copyStart gives prompt to the start images of prompt from; undo removes their files.
func (s *Store) copyStart(tx querier, from, to int64) (undo func(), err error) {
	imgs, err := startImages(tx, from)
	if err != nil {
		return nil, err
	}
	var undos []func()
	undo = func() {
		for _, u := range undos {
			u()
		}
	}
	for _, img := range imgs {
		u, err := s.copyOneStart(tx, img, to)
		if err != nil {
			undo()
			return nil, err
		}
		undos = append(undos, u)
	}
	return undo, nil
}

func (s *Store) copyOneStart(tx querier, img Image, to int64) (undo func(), err error) {
	v, err := scanRevision(tx.QueryRow(`SELECT `+revisionCols+` FROM prompt_revisions WHERE id = ?`, img.RevisionID))
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, filepath.FromSlash(img.File)))
	if err != nil {
		return nil, err
	}
	_, undo, err = s.addStart(tx, to, data, img.ID, v.Note, img.Use(), Lineage{Item: img.Lineage.Item, ItemUUID: img.Lineage.ItemUUID})
	return undo, err
}

func startImage(q querier, promptID int64) (Image, error) {
	return scanImage(q.QueryRow(`SELECT `+imageCols+` FROM drips WHERE prompt_id = ? AND origin = 'start' ORDER BY id LIMIT 1`, promptID))
}

// startImages are those of a video prompt, in the order they were added.
func startImages(q querier, promptID int64) ([]Image, error) {
	return imagesOf(q, `SELECT `+imageCols+` FROM drips WHERE prompt_id = ? AND origin = 'start' ORDER BY id`, promptID)
}

// StartImages lists them, and which the next videos begin and end with (nil = none).
func (s *Store) StartImages(promptID int64) (all []Image, first, last *Image, err error) {
	all, err = startImages(s.DB, promptID)
	for i := range all {
		if u := all[i].Use(); u.First {
			first = &all[i]
		}
		if u := all[i].Use(); u.Last {
			last = &all[i]
		}
	}
	return all, first, last, err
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
			base_drip_id = (SELECT nullif(?1, id) FROM drips WHERE prompt_id = prompts.id AND origin = 'start')
		WHERE kind = 'edit' AND id = (SELECT prompt_id FROM drips WHERE id = ?1)`, imageID, now())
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
	_, err := s.DB.Exec(`UPDATE drips SET viewed_at = ? WHERE id = ?`, now(), id)
	return err
}
