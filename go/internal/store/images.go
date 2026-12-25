package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/image/draw"

	"github.com/skodak/sloppator/go/internal/safefile"
)

// ThumbSize is the longest side of a thumbnail in pixels.
const ThumbSize = 256

// LoRA as recorded with an image (resolved absolute path).
type LoRA struct {
	Path  string  `json:"path"`
	Scale float64 `json:"scale"`
}

// What is made, in the words of the database.
const (
	MediaImage = "image"
	MediaVideo = "video"
	MediaAudio = "audio" // so far only how a video is followed (Source.UsedAs)
)

// Image is one generated image's metadata, or a video's.
type Image struct {
	ID             int64
	UUID           string
	PromptID       int64
	RevisionID     int64
	JobID          sql.NullInt64
	Origin         string // generate | regenerate | redraw | edit
	SourceImageID  sql.NullInt64
	SourceID       sql.NullInt64 // or the first Source it was made from
	CreatedAt      time.Time
	File           string // relative to the stash, slash-separated
	PresetName     string
	Endpoint       string
	Model          string
	Prompt         string // the text sent
	NegativePrompt string
	Size           string
	Seed           int64
	Steps          int
	GuidanceScale  *float64
	LoRAs          []LoRA
	Request        json.RawMessage // exact body sent, minus stream/preview
	Duration       time.Duration   // of making it
	Media          string          // MediaImage or MediaVideo
	Length         time.Duration   // how long a video plays
	Settings       json.RawMessage // what only some media have, for show; nil = {}
	Lineage        Lineage         // what it was made from; its source is added when it is stored
	Favorite, Seen bool
}

// Video tells that File is an MP4. Its pictures are the still (StillFile) and the thumbnail.
func (i Image) Video() bool { return i.Media == MediaVideo }

// PNG is the picture of an image, or the still of a video, relative to the stash.
func (i Image) PNG() string { return StillFile(i.File) }

// StillFile is the PNG that stands for a file: itself, or the one beside a video.
func StillFile(file string) string { return strings.TrimSuffix(file, filepath.Ext(file)) + ".png" }

// allFiles are a file and all that is kept beside it.
func allFiles(file string) []string {
	out := []string{file, ThumbFile(file)}
	if still := StillFile(file); still != file {
		out = append(out, still)
	}
	return out
}

// writeFiles writes a file with what belongs beside it, all or nothing: a PNG, or with mp4 a
// video and its still.
func writeFiles(file string, pngData, thumb, mp4 []byte) error {
	files := []struct {
		path string
		data []byte
	}{{StillFile(file), pngData}, {ThumbFile(file), thumb}, {file, mp4}}
	if mp4 == nil {
		files = files[:2]
	}
	for _, f := range files {
		if err := safefile.Write(f.path, f.data); err != nil {
			removeFiles(file)
			return err
		}
	}
	return nil
}

func removeFiles(file string) {
	for _, f := range append(allFiles(file), frameFiles(file)...) {
		os.Remove(f)
	}
}

// moveFiles renames a file with all beside it. Only the file itself must be there.
func moveFiles(from, to string) error {
	if err := os.Rename(from, to); err != nil {
		return err
	}
	dst := allFiles(to)
	for i, f := range allFiles(from)[1:] {
		_ = os.Rename(f, dst[i+1])
	}
	for _, f := range frameFiles(from) {
		_ = os.Rename(f, strings.TrimSuffix(to, filepath.Ext(to))+strings.TrimPrefix(f, strings.TrimSuffix(from, filepath.Ext(from))))
	}
	return nil
}

// FrameFile is the PNG of frame n of a video among the source media, made by the browser.
func FrameFile(file string, n int) string {
	return strings.TrimSuffix(file, filepath.Ext(file)) + ".f" + strconv.Itoa(n) + ".png"
}

// frameFiles are those that are there.
func frameFiles(file string) (out []string) {
	if filepath.Ext(file) != ".mp4" {
		return nil
	}
	begin := strings.TrimSuffix(filepath.Base(file), ".mp4") + ".f"
	entries, _ := os.ReadDir(filepath.Dir(file))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), begin) && strings.HasSuffix(e.Name(), ".png") {
			out = append(out, filepath.Join(filepath.Dir(file), e.Name()))
		}
	}
	return out
}

// ThumbFile is the thumbnail path for an image file path.
func ThumbFile(file string) string {
	return strings.TrimSuffix(file, filepath.Ext(file)) + ".thumb.jpg"
}

// promptDir is the folder with all that was made of a prompt. It stays when the prompt
// moves, and goes only with it.
func promptDir(promptID int64) string { return "prompts/" + strconv.FormatInt(promptID, 10) + "/" }

// AddImage records img and writes the PNG plus its thumbnail, in one
// transaction: a failed write leaves no row, a failed commit no files. It
// fills ID, UUID, File and CreatedAt.
func (s *Store) AddImage(img *Image, pngData []byte) error {
	return s.add(img, pngData, nil)
}

// AddVideo does it for a video, an MP4 with nothing about how it was made. still is a PNG
// of its size that stands for it wherever a picture is shown.
func (s *Store) AddVideo(img *Image, mp4, still []byte) error {
	img.Media = MediaVideo
	return s.add(img, still, mp4)
}

func (s *Store) add(img *Image, pngData, mp4 []byte) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	undo, err := s.addImage(tx, img, pngData, mp4)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		undo()
		return err
	}
	return nil
}

// addImage does it in the caller's transaction; undo removes the files, for a
// transaction that fails after all. mp4 is nil for an image.
func (s *Store) addImage(tx querier, img *Image, pngData, mp4 []byte) (undo func(), err error) {
	pngData, err = CleanPNG(pngData)
	if err != nil {
		return nil, err
	}
	thumb, err := makeThumb(pngData)
	if err != nil {
		return nil, fmt.Errorf("thumbnail: %w", err)
	}
	id, err := uuid.NewV7()
	if err != nil {
		return nil, err
	}
	if img.CreatedAt.IsZero() {
		img.CreatedAt = time.Now()
	}
	if img.Origin == "" {
		img.Origin = "generate"
	}
	img.UUID = id.String()
	img.File = promptDir(img.PromptID) + img.UUID + ".png"
	if img.Media == "" {
		img.Media = MediaImage
	}
	if img.Video() {
		img.File = promptDir(img.PromptID) + img.UUID + ".mp4"
	}
	if img.Settings == nil {
		img.Settings = json.RawMessage("{}")
	}

	loras := img.LoRAs
	if loras == nil {
		loras = []LoRA{}
	}
	lorasJSON, err := json.Marshal(loras)
	if err != nil {
		return nil, err
	}
	if !json.Valid(img.Request) {
		return nil, fmt.Errorf("image request is not valid JSON")
	}

	if img.Lineage.Origin, err = madeFrom(tx, *img, 0); err != nil {
		return nil, err
	}
	// The source may have been deleted while this one was made from it.
	res, err := tx.Exec(`INSERT INTO drips
		(uuid, prompt_id, prompt_revision_id, job_id, origin, source_drip_id, created_at, file,
		 preset_name, endpoint, model, prompt, negative_prompt, size, seed, steps, guidance_scale,
		 loras, request, duration_ms, favorite, seen, media, length_ms, settingsjson, lineagejson, source_id)
		VALUES (?, ?, ?, ?, ?, (SELECT id FROM drips WHERE id = ?), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT id FROM sources WHERE id = ?))`,
		img.UUID, img.PromptID, img.RevisionID, img.JobID, img.Origin, img.SourceImageID,
		img.CreatedAt.UTC().Format(time.RFC3339Nano), img.File,
		img.PresetName, img.Endpoint, img.Model, img.Prompt, img.NegativePrompt, img.Size,
		img.Seed, img.Steps, img.GuidanceScale, string(lorasJSON),
		string(img.Request), img.Duration.Milliseconds(), img.Favorite, img.Seen,
		img.Media, img.Length.Milliseconds(), string(img.Settings), img.Lineage.json(), img.SourceID)
	if err != nil {
		return nil, err
	}
	if img.ID, err = res.LastInsertId(); err != nil {
		return nil, err
	}
	if err := indexSearch(tx, "drip", img.ID, img.Prompt); err != nil {
		return nil, err
	}

	abs := filepath.Join(s.Dir, filepath.FromSlash(img.File))
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return nil, err
	}
	if err := writeFiles(abs, pngData, thumb, mp4); err != nil {
		return nil, err
	}
	return func() { removeFiles(abs) }, nil
}

// makeThumb scales a PNG to fit ThumbSize and encodes it as JPEG.
func makeThumb(pngData []byte) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > h {
		w, h = ThumbSize, max(1, h*ThumbSize/w)
	} else {
		w, h = max(1, w*ThumbSize/h), ThumbSize
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Timing is how long one image took.
type Timing struct {
	Size     string
	Duration time.Duration
}

// Timings are the latest images made with these settings, newest first:
// redrawn ones (image-to-image runs only some of the steps) or the others.
func (s *Store) Timings(model string, steps int, guidance *float64, redrawn bool) ([]Timing, error) {
	origin := "generate"
	if redrawn {
		origin = "redraw"
	}
	rows, err := s.DB.Query(`SELECT size, duration_ms FROM drips
		WHERE model = ? AND steps = ? AND guidance_scale IS ? AND origin = ? AND duration_ms > 0
		ORDER BY id DESC LIMIT 200`, model, steps, guidance, origin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Timing
	for rows.Next() {
		var t Timing
		var ms int64
		if err := rows.Scan(&t.Size, &ms); err != nil {
			return nil, err
		}
		t.Duration = time.Duration(ms) * time.Millisecond
		out = append(out, t)
	}
	return out, rows.Err()
}
