package store

import (
	"bytes"
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/skodak/sloppator/go/internal/clip"
	"github.com/skodak/sloppator/go/internal/safefile"
)

// ClipInfo is what the settings of a stored video say about it; of a sound only that it is one.
type ClipInfo struct {
	FPS    int  `json:"fps"`
	Frames int  `json:"frames"`
	Sound  bool `json:"sound"`
}

// Overlap is how many frames a video that goes on from another leaves after the one it begins with, unless the user
// chooses another: both videos show those, so there is something to compare when they are stitched, and the last frames
// of a clip can be its worst.
const Overlap = 5

// Source is a picture that the results of a prompt are made from: the image an edit changes, those a video begins and
// ends with, or follows. A file of its own, whatever happens to what it is a copy of. The results are not sources, but a
// copy of one can be.
//
// A video among them is used as one of three things (UsedAs): itself, a picture of one of its frames, the user's choice
// (Use.Frame), or its sound. A sound is only a sound. The
// browser makes the pictures (SetFrame); those that something was made from are kept.
type Source struct {
	ID            int64
	PromptID      int64
	Position      int
	Media         string
	UUID          string
	File          string // relative to the stash, slash-separated
	Name          string // the uploaded file's name, or of a copy its prompt and revision: a label only
	Width, Height int
	CreatedAt     time.Time
	Use           Use
	Lineage       Lineage
	Length        time.Duration // of a video or sound, with Clip
	Clip          ClipInfo
}

func (s Source) Video() bool { return s.Media == MediaVideo }
func (s Source) Audio() bool { return isAudio(s.Media) }
func (s Source) Plays() bool { return plays(s.Media) }

// UsedAs is what it is for a model that follows all kinds (gen.TakesPictures): MediaImage, also for a frame of a video,
// MediaVideo or MediaAudio.
func (s Source) UsedAs() string {
	switch {
	case s.Audio():
		return MediaAudio
	case !s.Video() || s.Use.As == AsFrame:
		return MediaImage
	case s.Use.As == AsAudio:
		return MediaAudio
	}
	return MediaVideo
}

// PNG is its picture, that of the chosen frame of a video, relative to the stash.
func (s Source) PNG() string {
	if s.Video() {
		return FrameFile(s.File, s.Use.Frame)
	}
	return StillFile(s.File)
}

// ThumbURL is where the web UI has the thumbnail: another address for each frame.
func (s Source) ThumbURL() string {
	if s.Video() {
		return "/img/" + s.UUID + ".thumb?frame=" + strconv.Itoa(s.Use.Frame)
	}
	return "/img/" + s.UUID + ".thumb"
}

func (s Source) Size() string { return strconv.Itoa(s.Width) + "x" + strconv.Itoa(s.Height) }

// Use is what the next results do with a source. It stays when the model preset changes, also what the new model
// has no use for.
type Use struct {
	First bool `json:"first"`           // a video begins with it; an edit is made from it, and can be from several
	Last  bool `json:"last"`            // a video ends with it
	Sound bool `json:"sound,omitempty"` // a video is made to its sound
	// Off keeps it from the models that follow all sources (gen.TakesPictures).
	Off bool `json:"off,omitempty"`
	// As is what they get of a video: "" the video, AsFrame or AsAudio. The other models get its Frame anyway.
	As string `json:"as,omitempty"`
	// Frame of a video, counted from its first one, which is 1. 0 in what was made of it: all.
	Frame int `json:"frame,omitempty"`
}

const (
	AsFrame = "frame"
	AsAudio = "audio"
)

func sourceDir(promptID int64) string { return "sources/" + strconv.FormatInt(promptID, 10) + "/" }

const sourceCols = `id, prompt_id, position, media, ifnull(uuid, ''), file, name, width, height, created_at, usejson, lineagejson, length_ms, settingsjson`

func scanSource(r interface{ Scan(...any) error }) (Source, error) {
	var s Source
	var created, use, lineage, settings string
	var ms int64
	err := r.Scan(&s.ID, &s.PromptID, &s.Position, &s.Media, &s.UUID, &s.File, &s.Name, &s.Width, &s.Height, &created, &use, &lineage, &ms, &settings)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	} else if err != nil {
		return s, err
	}
	s.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	_ = json.Unmarshal([]byte(use), &s.Use)
	s.Lineage = parseLineage(lineage)
	s.Length = time.Duration(ms) * time.Millisecond
	_ = json.Unmarshal([]byte(settings), &s.Clip)
	return s, nil
}

func (s *Store) Source(id int64) (Source, error) { return sourceByID(s.DB, id) }

func sourceByID(q querier, id int64) (Source, error) {
	return scanSource(q.QueryRow(`SELECT `+sourceCols+` FROM sources WHERE id = ?`, id))
}

func (s *Store) SourceByUUID(uuid string) (Source, error) {
	return scanSource(s.DB.QueryRow(`SELECT `+sourceCols+` FROM sources WHERE uuid = ?`, uuid))
}

// Sources lists those of a prompt in their order.
func (s *Store) Sources(promptID int64) (Sources, error) { return sourcesOf(s.DB, promptID) }

func sourcesOf(q querier, promptID int64) (Sources, error) {
	rows, err := q.Query(`SELECT `+sourceCols+` FROM sources WHERE prompt_id = ? ORDER BY position, id`, promptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out Sources
	for rows.Next() {
		x, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// Sources are those of one prompt.
type Sources []Source

// Marked are those with First. An image can be made from several: the first is <Picture 1>.
func (l Sources) Marked() (out []Source) {
	for _, s := range l {
		if s.Use.First {
			out = append(out, s)
		}
	}
	return out
}

// First is what the next video begins with, or the first image that the next edit is made from; nil = none.
func (l Sources) First() *Source { return l.find(func(s Source) bool { return s.Use.First }) }

// Last is what the next video ends with.
func (l Sources) Last() *Source { return l.find(func(s Source) bool { return s.Use.Last }) }

// Sound is what the next video is made to.
func (l Sources) Sound() *Source { return l.find(func(s Source) bool { return s.Use.Sound }) }

func (l Sources) find(is func(Source) bool) *Source {
	if i := slices.IndexFunc(l, is); i >= 0 {
		return &l[i]
	}
	return nil
}

// On are the ones that are not switched off, for the models that get them all: the first is <Picture 1>.
func (l Sources) On() (out []Source) {
	for _, s := range l {
		if !s.Use.Off {
			out = append(out, s)
		}
	}
	return out
}

// editSources runs fn on the sources of a prompt in a transaction and marks the prompt changed.
func (s *Store) editSources(promptID int64, fn func(tx querier, p Prompt) error) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, promptID))
	if err != nil {
		return err
	}
	if err := fn(tx, p); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE prompts SET updated_at = ? WHERE id = ?`, now(), promptID); err != nil {
		return err
	}
	return tx.Commit()
}

// AddSource adds a picture as the last source of a prompt. With use the next result is made from it, a video
// instead of what was marked so, an image from it too; else only if there was none.
func (s *Store) AddSource(promptID int64, pngData []byte, name string, use bool, made Lineage) (Source, error) {
	var out Source
	undo := func() {}
	err := s.editSources(promptID, func(tx querier, _ Prompt) (err error) {
		out, undo, err = s.addSource(tx, Source{PromptID: promptID, Media: MediaImage, Name: name, Lineage: made}, pngData, nil, use)
		return err
	})
	if err != nil {
		undo()
	}
	return out, err
}

// addSource does it in the caller's transaction; undo removes the files, for one that fails after all. x tells all but
// where it goes. Of a video pngData is its first picture, of a sound its waveform.
func (s *Store) addSource(tx querier, x Source, pngData, played []byte, use bool) (out Source, undo func(), err error) {
	undo, out = func() {}, x
	var media string
	if err := tx.QueryRow(`SELECT media FROM prompts WHERE id = ?`, x.PromptID).Scan(&media); err != nil {
		return out, undo, err
	}
	voice := media == MediaSpeech
	if voice && !x.Audio() && !(x.Video() && x.Clip.Sound) {
		return out, undo, errors.New("a voice can only be copied from a sound, or from a video that has some")
	}
	if isAudio(media) && !voice {
		return out, undo, errors.New("sounds and songs are made from their text alone")
	}
	if media == MediaImage && x.Audio() {
		return out, undo, errors.New("an image cannot be made from a sound")
	}
	if pngData, err = CleanPNG(pngData); err != nil {
		return out, undo, err
	}
	c, err := png.DecodeConfig(bytes.NewReader(pngData))
	if err != nil {
		return out, undo, err
	}
	thumb, err := makeThumb(pngData)
	if err != nil {
		return out, undo, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return out, undo, err
	}
	there, err := sourcesOf(tx, x.PromptID)
	if err != nil {
		return out, undo, err
	}
	if len(there) > 0 {
		out.Position = there[len(there)-1].Position + 1
	}
	out.UUID, out.Name = id.String(), strings.TrimSpace(x.Name)
	out.File, out.Width, out.Height = sourceDir(x.PromptID)+out.UUID+fileExt(x.Media), c.Width, c.Height
	out.CreatedAt = time.Now()
	if out.ID, err = insertSource(tx, out); err != nil {
		return out, undo, err
	}
	if (voice || !x.Audio()) && (use || there.First() == nil && there.Last() == nil) { // a video cannot begin with a sound
		out.Use.First = true
		if err := setUse(tx, append(there, out), out.ID, out.Use); err != nil {
			return out, undo, err
		}
	}
	if media == MediaVideo && x.Audio() && (use || there.Sound() == nil) {
		out.Use.Sound = true
		if err := setUse(tx, append(there, out), out.ID, out.Use); err != nil {
			return out, undo, err
		}
	}
	abs := s.path(out.File)
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return out, undo, err
	}
	if err := writeFiles(abs, pngData, thumb, played); err != nil {
		return out, undo, err
	}
	return out, func() { removeFiles(abs) }, nil
}

// path is where a file of the stash is.
func (s *Store) path(file string) string { return filepath.Join(s.Dir, filepath.FromSlash(file)) }

// insertSource adds the row, with its id if it has one.
func insertSource(tx querier, x Source) (int64, error) {
	use, _ := json.Marshal(x.Use)
	settings := []byte("{}")
	if x.Plays() {
		settings, _ = json.Marshal(x.Clip)
	}
	res, err := tx.Exec(`INSERT INTO sources (id, prompt_id, position, media, uuid, file, name, width, height, created_at, usejson, lineagejson, length_ms, settingsjson)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, nullID(x.ID), x.PromptID, x.Position, x.Media, x.UUID, x.File, x.Name, x.Width, x.Height,
		x.CreatedAt.UTC().Format(time.RFC3339Nano), string(use), x.Lineage.json(), x.Length.Milliseconds(), string(settings))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil || x.Name == "" {
		return id, err
	}
	return id, indexSearch(tx, "source", id, x.Name)
}

// setUse marks one of the sources, and for a video takes what is on now from the others.
func setUse(tx querier, all Sources, id int64, use Use) error {
	var many bool
	if err := tx.QueryRow(`SELECT media = 'image' FROM prompts WHERE id = (SELECT prompt_id FROM sources WHERE id = ?)`, id).Scan(&many); err != nil {
		return err
	}
	for _, x := range all {
		if many && x.ID != id {
			continue
		}
		u := use
		if x.ID != id {
			u = x.Use
			u.First, u.Last, u.Sound = u.First && !use.First, u.Last && !use.Last, u.Sound && !use.Sound
			if u == x.Use {
				continue
			}
		}
		b, _ := json.Marshal(u)
		if _, err := tx.Exec(`UPDATE sources SET usejson = ? WHERE id = ?`, string(b), x.ID); err != nil {
			return err
		}
	}
	return nil
}

// SetUse changes what the next results do with a source.
func (s *Store) SetUse(id int64, use Use) error {
	x, err := s.Source(id)
	if err != nil {
		return err
	}
	if p, err := s.Prompt(x.PromptID); err != nil {
		return err
	} else if p.Speech() {
		use = Use{First: use.First, Frame: use.Frame}
	} else if x.Audio() { // no picture
		use.First, use.Last, use.As = false, false, ""
	}
	if !x.Audio() && !(x.Video() && x.Clip.Sound) {
		use.Sound = false
	}
	return s.editSources(x.PromptID, func(tx querier, _ Prompt) error {
		all, err := sourcesOf(tx, x.PromptID)
		if err != nil {
			return err
		}
		return setUse(tx, all, id, use)
	})
}

// EditNext makes the next edits change an image of a prompt and nothing else, or rather a copy of it among the sources.
func (s *Store) EditNext(promptID, imageID int64) (Source, error) {
	x, err := s.SourceFromImage(promptID, imageID, true)
	if err != nil {
		return x, err
	}
	return x, s.editSources(promptID, func(tx querier, _ Prompt) error {
		_, err := tx.Exec(`UPDATE sources SET usejson = json_set(usejson, '$.first', json('false')) WHERE prompt_id = ? AND id <> ?`, promptID, x.ID)
		return err
	})
}

// addCopy adds a copy of a picture or video, file, as AddSource does, or marks the one that is there already: made of the
// same, and the same frame of it. A video comes again each time, for another of its frames. x is what addSource wants to know.
func (s *Store) addCopy(x Source, file string, use bool) (Source, error) {
	all, err := s.Sources(x.PromptID)
	if err != nil {
		return Source{}, err
	}
	for _, old := range all {
		if !x.Video() && x.Media == old.Media && sameOrigin(old.Lineage, x.Lineage) {
			if use && !old.Use.First {
				old.Use.First, old.Use.Sound = true, x.Audio() // what of it can be
				err = s.SetUse(old.ID, old.Use)
			}
			return old, err
		}
	}
	pngData, err := os.ReadFile(s.path(StillFile(file)))
	var played []byte
	if err == nil && x.Plays() {
		if x.Video() {
			x.Use.Frame = max(1, x.Clip.Frames-Overlap)
		}
		played, err = os.ReadFile(s.path(file))
	}
	if err != nil {
		return Source{}, err
	}
	var out Source
	undo := func() {}
	err = s.editSources(x.PromptID, func(tx querier, _ Prompt) (err error) {
		out, undo, err = s.addSource(tx, x, pngData, played, use)
		return err
	})
	if err != nil {
		undo()
	}
	return out, err
}

func sameOrigin(a, b Lineage) bool {
	if a.ItemUUID != "" || b.ItemUUID != "" {
		return a.ItemUUID == b.ItemUUID
	}
	return a.Origin != nil && b.Origin != nil && a.Origin.UUID == b.Origin.UUID && a.At == b.At
}

// copyOfImage is what addSource wants to know of a copy of an image or video.
func copyOfImage(q querier, promptID int64, img Image) (x Source, err error) {
	x = Source{PromptID: promptID, Media: img.Media, Length: img.Length}
	if img.Video() {
		if err := json.Unmarshal(img.Settings, &x.Clip); err != nil || x.Clip.Frames < 1 || x.Clip.FPS < 1 {
			return x, errors.New("nothing is known about the frames of this video")
		}
	}
	x.Clip.Sound = x.Clip.Sound || img.Audio()
	if x.Name, err = imageLabel(q, img.ID); err != nil {
		return x, err
	}
	x.Lineage.Origin, err = originOf(q, img, 0)
	return x, err
}

// SourceFromImage adds a copy of an image or video, use as in AddSource.
func (s *Store) SourceFromImage(promptID, imageID int64, use bool) (Source, error) {
	img, err := s.Image(imageID)
	if err != nil {
		return Source{}, err
	}
	x, err := copyOfImage(s.DB, promptID, img)
	if err != nil {
		return Source{}, err
	}
	return s.addCopy(x, img.File, use)
}

// SourceFromItem adds a copy of an archive item.
func (s *Store) SourceFromItem(promptID, fileID int64, use bool) (Source, error) {
	f, err := s.ArchiveFile(fileID)
	if err != nil {
		return Source{}, err
	}
	x := Source{PromptID: promptID, Media: f.Media, Clip: ClipInfo{Sound: f.Audio()}, Name: f.Name, Length: f.Length, Lineage: Lineage{Origin: f.Origin(), Item: f.ID, ItemUUID: f.UUID}}
	if f.Video() {
		b, err := os.ReadFile(s.path(f.File))
		if err != nil {
			return Source{}, err
		}
		c, err := clip.Read(b)
		if err != nil {
			return Source{}, err
		}
		x.Clip = ClipInfo{FPS: c.FPS, Frames: len(c.Frames), Sound: len(c.Sound) > 0}
	}
	return s.addCopy(x, f.File, use)
}

// ContinueHere makes the next videos of a prompt begin with a copy of a video, the one that is there or a new one.
func (s *Store) ContinueHere(promptID int64, video Image) (Source, error) {
	all, err := s.Sources(promptID)
	if err != nil {
		return Source{}, err
	}
	for _, x := range append(all.Marked(), all...) {
		if x.Video() && x.Lineage.Origin != nil && x.Lineage.Origin.UUID == video.UUID {
			x.Use.First = true
			return x, s.SetUse(x.ID, x.Use)
		}
	}
	return s.SourceFromImage(promptID, video.ID, true)
}

// SourceFromFrame adds a copy of a video, for the next videos to begin with frame at of it. frame is its picture, nil if the
// browser is to make it when it shows the source media.
func (s *Store) SourceFromFrame(promptID int64, video Image, frame []byte, at int) (Source, error) {
	x, err := s.SourceFromImage(promptID, video.ID, true)
	if err != nil || at == x.Use.Frame && frame == nil {
		return x, err
	}
	return s.SetFrame(x.ID, at, frame)
}

// SetFrame chooses frame n of a video among the source media. Without its picture it cannot be used until the browser
// has sent that. The picture of the one before goes, unless something was made from it or is waiting to be.
func (s *Store) SetFrame(id int64, n int, frame []byte) (Source, error) {
	x, err := s.Source(id)
	if err != nil {
		return x, err
	}
	if !x.Video() || n < 1 || n > x.Clip.Frames {
		return x, errors.New("there is no such frame")
	}
	file := s.path(FrameFile(x.File, n))
	if frame != nil {
		if frame, err = CleanPNG(frame); err != nil {
			return x, err
		}
		thumb, err := makeThumb(frame)
		if err != nil {
			return x, err
		}
		if err := safefile.Write(file, frame); err != nil {
			return x, err
		}
		if err := safefile.Write(ThumbFile(s.path(x.File)), thumb); err != nil {
			return x, err
		}
	}
	if old := x.Use.Frame; old != n {
		x.Use.Frame = n
		if err := s.SetUse(id, x.Use); err != nil {
			return x, err
		}
		used, err := s.frameUsed(x, old)
		if err != nil {
			return x, err
		}
		if !used {
			os.Remove(s.path(FrameFile(x.File, old)))
		}
	}
	return x, nil
}

// frameUsed tells whether an image or video, or a job, was made from a frame.
func (s *Store) frameUsed(x Source, n int) (used bool, err error) {
	id := itoa(x.ID)
	err = s.DB.QueryRow(`SELECT EXISTS (SELECT 1 FROM drips WHERE prompt_id = ?1 AND instr(request, ?2) > 0)
		OR EXISTS (SELECT 1 FROM jobs WHERE prompt_id = ?1 AND state <> 'done' AND json_extract(params, ?3) = ?4)`,
		x.PromptID, `"source_id":`+id+`,"frame":`+strconv.Itoa(n)+`}`, `$.frames."`+id+`"`, n).Scan(&used)
	return used, err
}

// HasFrame tells whether the picture of its frame is there. An image always is.
func (s *Store) HasFrame(x Source) bool {
	_, err := os.Stat(s.path(x.PNG()))
	return err == nil || !x.Video()
}

// copySources gives prompt to those of prompt from; undo removes their files.
func (s *Store) copySources(tx querier, from, to int64) (undo func(), err error) {
	var undos []func()
	undo = func() {
		for _, u := range undos {
			u()
		}
	}
	all, err := sourcesOf(tx, from)
	if err != nil {
		return undo, err
	}
	for _, x := range all {
		u, err := s.copySource(tx, x, to, x.Use)
		undos = append(undos, u)
		if err != nil {
			return undo, err
		}
	}
	return undo, nil
}

// copySource gives prompt to a copy of a source, last and used as use says; undo removes its files.
func (s *Store) copySource(tx querier, x Source, to int64, use Use) (undo func(), err error) {
	undo = func() {}
	data, err := os.ReadFile(s.path(StillFile(x.File)))
	var played, frame []byte
	if err == nil && x.Plays() {
		if use.Frame == 0 {
			use.Frame = x.Use.Frame
		}
		if x.Use.Frame = use.Frame; x.Video() {
			frame, _ = os.ReadFile(s.path(x.PNG())) // else the browser makes it
		}
		played, err = os.ReadFile(s.path(x.File))
	}
	if err != nil {
		return undo, err
	}
	n, undo, err := s.addSource(tx, Source{PromptID: to, Media: x.Media, Name: x.Name, Length: x.Length, Clip: x.Clip, Use: Use{Frame: use.Frame},
		Lineage: Lineage{Origin: x.OriginOf(), Item: x.Lineage.Item, ItemUUID: x.Lineage.ItemUUID}}, data, played, false)
	if err == nil && frame != nil {
		var thumb []byte
		if thumb, err = makeThumb(frame); err == nil {
			err = errors.Join(safefile.Write(s.path(n.PNG()), frame), safefile.Write(ThumbFile(s.path(n.File)), thumb))
		}
	}
	if err != nil {
		return undo, err
	}
	return undo, writeUse(tx, n.ID, use)
}

func writeUse(tx querier, id int64, use Use) error {
	b, _ := json.Marshal(use)
	_, err := tx.Exec(`UPDATE sources SET usejson = ? WHERE id = ?`, string(b), id)
	return err
}

// Take is something for the source media of a new prompt: a source of another prompt, or an image or video.
type Take struct {
	Source, Image int64 // one of them
	Use           Use   // Frame 0 = that of the source, or one near the end of the video
}

// take gives a prompt a copy of it.
func (s *Store) take(tx querier, t Take, to int64) (undo func(), err error) {
	undo = func() {}
	if t.Source != 0 {
		x, err := sourceByID(tx, t.Source)
		if err != nil {
			return undo, err
		}
		return s.copySource(tx, x, to, t.Use)
	}
	img, err := scanImage(tx.QueryRow(`SELECT `+imageCols+` FROM drips WHERE id = ?`, t.Image))
	if err != nil {
		return undo, err
	}
	x, err := copyOfImage(tx, to, img)
	if err != nil {
		return undo, err
	}
	still, err := os.ReadFile(s.path(img.PNG()))
	var played []byte
	if err == nil && x.Plays() {
		if x.Video() && (t.Use.Frame < 1 || t.Use.Frame > x.Clip.Frames) {
			t.Use.Frame = max(1, x.Clip.Frames-Overlap)
		}
		x.Use.Frame = t.Use.Frame
		played, err = os.ReadFile(s.path(img.File))
	}
	if err != nil {
		return undo, err
	}
	n, undo, err := s.addSource(tx, x, still, played, false)
	if err != nil {
		return undo, err
	}
	return undo, writeUse(tx, n.ID, t.Use)
}

// MoveSource puts a source at index in its prompt's order.
func (s *Store) MoveSource(id int64, index int) error {
	x, err := s.Source(id)
	if err != nil {
		return err
	}
	return s.editSources(x.PromptID, func(tx querier, _ Prompt) error {
		ids, err := int64List(tx, `SELECT id FROM sources WHERE prompt_id = ? AND id <> ? ORDER BY position, id`, x.PromptID, id)
		if err != nil {
			return err
		}
		for i, id := range insertAt(ids, index, id) {
			if _, err := tx.Exec(`UPDATE sources SET position = ? WHERE id = ?`, i, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeletedSource is what Undo needs to put a source back. Its files are parked (parked).
type DeletedSource struct {
	Source
	Results []int64 // made from it
	Waiting []Job
}

// sourceJobs matches the jobs that need source ?1. Those of Ask AI can do without.
const sourceJobs = `lane <> 'chat' AND (?1 IN (json_extract(params, '$.source_id'), json_extract(params, '$.last_source_id'))
	OR ?1 IN (SELECT value FROM json_each(params, '$.picture_source_ids')) OR ?1 IN (SELECT value FROM json_each(params, '$.video_source_ids'))
	OR ?1 IN (SELECT value FROM json_each(params, '$.audio_source_ids')))`

// DeleteSource deletes a source at once with the jobs that need it; UndoSource puts it back, ForgetSource
// (or PurgeUndo) makes it final.
func (s *Store) DeleteSource(id int64) (*DeletedSource, error) {
	x, err := s.Source(id)
	if err != nil {
		return nil, err
	}
	d := &DeletedSource{Source: x}
	if err := os.MkdirAll(s.undoDir(), 0o700); err != nil {
		return nil, err
	}
	abs, park := s.path(x.File), s.parked(x.File)
	moved := false
	err = s.editSources(x.PromptID, func(tx querier, _ Prompt) (err error) {
		if d.Results, err = int64List(tx, `SELECT id FROM drips WHERE source_id = ?`, id); err != nil {
			return err
		}
		if d.Waiting, err = jobsOf(tx, `SELECT `+jobCols+` FROM jobs WHERE state = 'queued' AND `+sourceJobs, id); err != nil {
			return err
		}
		for _, q := range []string{
			`DELETE FROM jobs WHERE state IN ('queued', 'failed', 'cancelled') AND ` + sourceJobs,
			`DELETE FROM search WHERE kind = 'source' AND ref_id = ?1`,
			`DELETE FROM sources WHERE id = ?1`,
		} {
			if _, err := tx.Exec(q, id); err != nil {
				return err
			}
		}
		if err := moveFiles(abs, park); errors.Is(err, os.ErrNotExist) {
			return nil // missing already: only the row goes
		} else if err != nil {
			return err
		}
		moved = true
		return nil
	})
	if err != nil {
		if moved {
			_ = moveFiles(park, abs)
		}
		return nil, err
	}
	return d, nil
}

// UndoSource puts a deleted source back in its place, with its waiting jobs. What the next results are made from
// stays if another one was chosen since for a video.
func (s *Store) UndoSource(d *DeletedSource) error {
	abs, park := s.path(d.File), s.parked(d.File)
	if _, err := os.Stat(park); err != nil {
		return errors.New("the deleted image's file is gone; it cannot be restored")
	}
	moved := false
	err := s.editSources(d.PromptID, func(tx querier, p Prompt) error {
		all, err := sourcesOf(tx, d.PromptID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE sources SET position = position + 1 WHERE prompt_id = ? AND position >= ?`, d.PromptID, d.Position); err != nil {
			return err
		}
		x := d.Source
		x.Use.First = x.Use.First && (p.Media == MediaImage || all.First() == nil)
		x.Use.Last = x.Use.Last && all.Last() == nil
		x.Use.Sound = x.Use.Sound && all.Sound() == nil
		if _, err := insertSource(tx, x); err != nil {
			return err
		}
		for _, id := range d.Results {
			if _, err := tx.Exec(`UPDATE drips SET source_id = ? WHERE id = ? AND source_id IS NULL`, d.ID, id); err != nil {
				return err
			}
		}
		if err := putJobsBack(tx, d.Waiting); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
			return err
		}
		if err := moveFiles(park, abs); err != nil {
			return err
		}
		moved = true
		return nil
	})
	if err != nil && moved {
		_ = moveFiles(abs, park)
	}
	return err
}

// ForgetSource removes a deleted source's parked files for good.
func (s *Store) ForgetSource(d *DeletedSource) {
	removeFiles(s.parked(d.File))
	os.Remove(filepath.Dir(s.path(d.File))) // only if empty
}

// ---- videos that go on from videos

// ContinuedIn is the first prompt that begins with a frame of a video, other than its own (ErrNotFound: none).
func (s *Store) ContinuedIn(video Image) (Prompt, error) { return continuedIn(s.DB, video, -1) }

// continuedIn: at is the frame, -1 for any. The last frame of a video is 0 in the lineage of a picture of it.
func continuedIn(q querier, video Image, at int) (Prompt, error) {
	return scanPrompt(q.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = (SELECT prompt_id FROM sources
		WHERE `+copyOf+` AND prompt_id <> ?2
			AND ?3 IN (-1, coalesce(json_extract(usejson, '$.frame'), nullif(json_extract(lineagejson, '$.at'), 0), json_extract(?4, '$.frames'))) ORDER BY id LIMIT 1)`,
		video.ID, video.PromptID, at, string(video.Settings)))
}

// copyOf matches the sources and archive items that are copies of the image or video ?1, or frames of it.
const copyOf = `(json_extract(lineagejson, '$.origin.drip') = ?1 AND json_extract(lineagejson, '$.origin.made') <> 'start')`

// ContinueVideo makes the prompt for what comes after a video, right after the prompt of that: it begins with
// frame at of the video, as SourceFromFrame, and has its text as a draft, to be changed. preset is its model preset, ""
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
	x, err := copyOfImage(tx, id, video)
	if err != nil {
		return Prompt{}, err
	}
	still, err := os.ReadFile(s.path(video.PNG()))
	if err != nil {
		return Prompt{}, err
	}
	played, err := os.ReadFile(s.path(video.File))
	if err != nil {
		return Prompt{}, err
	}
	x.Use.Frame = at
	x, undo, err := s.addSource(tx, x, still, played, true)
	var p Prompt
	if err == nil {
		p, err = scanPrompt(tx.QueryRow(`SELECT `+promptCols+` FROM prompts WHERE id = ?`, id))
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		undo()
		return Prompt{}, err
	}
	if frame != nil {
		_, err = s.SetFrame(x.ID, at, frame)
	}
	return p, err
}

// SourceOrigin is the image that an edit or video began with a copy of, or ErrNotFound: it began with a file, or
// that image is gone.
func (s *Store) SourceOrigin(promptID int64) (Image, error) {
	all, err := s.Sources(promptID)
	if err != nil {
		return Image{}, err
	}
	if len(all) == 0 {
		return Image{}, ErrNotFound
	}
	o := cmp.Or(all.First(), &all[0]).Lineage.Origin
	if o == nil || o.Made == "start" {
		return Image{}, ErrNotFound
	}
	return s.Image(o.Drip)
}
