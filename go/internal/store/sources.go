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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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

// Source is a picture, video or sound that the results of a prompt are made from. A file of its own, whatever happens to
// what it is a copy of. The results are not sources, but a copy of one can be. One without a file is an empty place (Empty):
// it can be marked before there is anything in it.
//
// A video among them is used as one of three things (Use.As): itself, a picture of one of its frames, the user's choice
// (Use.Frame), or its sound. A sound is only a sound. The
// browser makes the pictures (SetFrame); those that something was made from are kept.
type Source struct {
	ID            int64
	PromptID      int64
	Slot          int64 // its place, which it takes over from what it replaces: the id of the first one there
	Position      int
	Media         string
	UUID          string
	File          string // relative to the stash, slash-separated
	Name          string // the uploaded file's name, or of a copy its prompt and revision
	Label         string // what the user calls it, "" = Name (Title); never sent to a model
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

// Title is what it is called on the page: "" for an empty place without a label.
func (s Source) Title() string { return cmp.Or(s.Label, s.Name) }

// searched is what search finds it by.
func (s Source) searched() string {
	if s.Label == "" || s.Name == "" || s.Label == s.Name {
		return s.Title()
	}
	return s.Label + " · " + s.Name
}

// Empty tells that nothing is in this place yet.
func (s Source) Empty() bool { return s.UUID == "" }

// Used tells whether the next results are made from it.
func (s Source) Used() bool { return s.Use.As != "" }

// Can tells whether it can be used so in a prompt for media. Of an image only pictures are asked for, of a song or a voice only
// sounds; what the model of a video takes is not known here.
func (s Source) Can(as, media string) bool {
	switch media {
	case MediaImage:
		return as == AsPicture && !s.Audio()
	case MediaVideo:
		return as == AsPicture && !s.Audio() || as == AsVideo && (s.Video() || s.Empty()) || as == AsSound && s.hasSound()
	}
	return as == AsSound && s.hasSound()
}

func (s Source) hasSound() bool { return s.Audio() || s.Video() && s.Clip.Sound || s.Empty() }

// FirstUse is how it is used when it is new.
func (s Source) FirstUse(media string) string {
	if s.Can(AsPicture, media) {
		return AsPicture
	}
	return AsSound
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
	if s.Empty() {
		return ""
	}
	if s.Video() {
		return "/img/" + s.UUID + ".thumb?frame=" + strconv.Itoa(s.Use.Frame)
	}
	return "/img/" + s.UUID + ".thumb"
}

func (s Source) Size() string { return strconv.Itoa(s.Width) + "x" + strconv.Itoa(s.Height) }

// Use is what the next results do with a source. It is the same for all models, and stays when another one is chosen: whether
// that takes it so is asked when something is to be made (gen.CheckSources).
type Use struct {
	As string `json:"as,omitempty"` // "" = nothing, else AsPicture, AsVideo or AsSound
	// Frame of a video, counted from its first one, which is 1. 0 in what was made of it: all.
	Frame int `json:"frame,omitempty"`
}

const (
	AsPicture = "picture" // of a video its Frame
	AsVideo   = "video"   // all of it
	AsSound   = "sound"
)

func sourceDir(promptID int64) string { return "sources/" + strconv.FormatInt(promptID, 10) + "/" }

const sourceCols = `id, prompt_id, position, media, ifnull(uuid, ''), file, name, width, height, created_at, usejson, lineagejson, length_ms, settingsjson, label, slot`

func scanSource(r interface{ Scan(...any) error }) (Source, error) {
	var s Source
	var created, use, lineage, settings string
	var ms int64
	err := r.Scan(&s.ID, &s.PromptID, &s.Position, &s.Media, &s.UUID, &s.File, &s.Name, &s.Width, &s.Height, &created, &use, &lineage, &ms, &settings, &s.Label, &s.Slot)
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

// As are those used so, in their order: the first picture is <Picture 1>, which is what a video of most models begins with.
func (l Sources) As(as string) (out Sources) {
	for _, s := range l {
		if as != "" && s.Use.As == as {
			out = append(out, s)
		}
	}
	return out
}

// Used are all that are used, as whatever.
func (l Sources) Used() (out Sources) {
	for _, s := range l {
		if s.Used() {
			out = append(out, s)
		}
	}
	return out
}

// Pictures are those used as one.
func (l Sources) Pictures() Sources { return l.As(AsPicture) }

// First is the first picture: what a video begins with, or an edit gets its size from. nil = none, or an empty place.
func (l Sources) First() *Source { return l.Pictures().at(0) }

// Last is the second picture: what a video of a model that does not follow them ends with.
func (l Sources) Last() *Source { return l.Pictures().at(1) }

// Sound is the first sound: what a video is made to, or whose voice a recording copies, or the song of a cover.
func (l Sources) Sound() *Source { return l.As(AsSound).at(0) }

func (l Sources) at(i int) *Source {
	if i < len(l) && !l[i].Empty() {
		return &l[i]
	}
	return nil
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

// AddSource adds a picture as the last source of a prompt, and the next results are made from it: into 0, or an empty place, which
// it fills.
func (s *Store) AddSource(promptID int64, pngData []byte, name string, into int64, made Lineage) (Source, error) {
	return s.addNew(Source{ID: into, PromptID: promptID, Media: MediaImage, Name: name, Lineage: made}, pngData, nil)
}

// addNew adds one that is used at once, for a song or a recording instead of the others: that is made from one.
func (s *Store) addNew(x Source, pngData, played []byte) (Source, error) {
	var out Source
	undo := func() {}
	err := s.editSources(x.PromptID, func(tx querier, p Prompt) (err error) {
		out, undo, err = s.addUsed(tx, x, p, pngData, played)
		return err
	})
	if err != nil {
		undo()
	}
	return out, err
}

func (s *Store) addUsed(tx querier, x Source, p Prompt, pngData, played []byte) (out Source, undo func(), err error) {
	x.Use.As = x.FirstUse(p.Media)
	if p.Listens() {
		if err := unuse(tx, p.ID, AsSound, 0); err != nil {
			return x, func() {}, err
		}
	}
	return s.addSource(tx, x, pngData, played)
}

// AddEmpty adds an empty place, last, for a picture first.
func (s *Store) AddEmpty(promptID int64) (Source, error) {
	x := Source{PromptID: promptID, Media: MediaImage, CreatedAt: time.Now(), Use: Use{As: AsPicture}}
	err := s.editSources(promptID, func(tx querier, p Prompt) (err error) {
		if p.Audio() {
			return errors.New("only an image or a video can have an empty place")
		}
		if x.Position, err = nextSourcePlace(tx, promptID); err == nil {
			x.ID, err = insertSource(tx, x)
			x.Slot = x.ID
		}
		return err
	})
	return x, err
}

func nextSourcePlace(tx querier, promptID int64) (n int, err error) {
	err = tx.QueryRow(`SELECT ifnull(max(position) + 1, 0) FROM sources WHERE prompt_id = ?`, promptID).Scan(&n)
	return n, err
}

// addSource does it in the caller's transaction; undo removes the files, for one that fails after all. x tells all but
// where it goes. Of a video pngData is its first picture, of a sound its waveform. With an ID it fills that empty place, which keeps
// its mark if the new one can be used so.
func (s *Store) addSource(tx querier, x Source, pngData, played []byte) (out Source, undo func(), err error) {
	undo, out = func() {}, x
	var media string
	if err := tx.QueryRow(`SELECT media FROM prompts WHERE id = ?`, x.PromptID).Scan(&media); err != nil {
		return out, undo, err
	}
	voice := media == MediaSpeech || media == MediaMusic // or a cover: one sound is used
	if voice && !x.Audio() && !(x.Video() && x.Clip.Sound) {
		return out, undo, errors.New("that has no sound")
	}
	if isAudio(media) && !voice {
		return out, undo, errors.New("sounds are made from their text alone")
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
	out.UUID, out.Name = id.String(), strings.TrimSpace(x.Name)
	out.File, out.Width, out.Height = sourceDir(x.PromptID)+out.UUID+fileExt(x.Media), c.Width, c.Height
	out.CreatedAt = time.Now()
	if x.ID != 0 {
		err = fillPlace(tx, &out, media)
	} else if out.Position, err = nextSourcePlace(tx, x.PromptID); err == nil {
		out.ID, err = insertSource(tx, out)
		out.Slot = out.ID
	}
	if err != nil {
		return out, undo, err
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

// fillPlace puts a source into an empty place of its prompt.
func fillPlace(tx querier, x *Source, media string) error {
	was, err := sourceByID(tx, x.ID)
	if err != nil {
		return err
	}
	if was.PromptID != x.PromptID || !was.Empty() {
		return errors.New("that place is not empty any more")
	}
	if x.Position = was.Position; !was.Used() || x.Can(was.Use.As, media) {
		x.Use.As = was.Use.As
	}
	x.Label, x.Slot = cmp.Or(was.Label, x.Label), was.Slot
	if err := deleteSourceRow(tx, x.ID); err != nil {
		return err
	}
	if _, err = insertSource(tx, *x); err == nil {
		_, err = followSlot(tx, *x, x.Use.Frame)
	}
	return err
}

func deleteSourceRow(tx querier, id int64) error {
	if _, err := tx.Exec(`DELETE FROM search WHERE kind = 'source' AND ref_id = ?`, id); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM sources WHERE id = ?`, id)
	return err
}

// LabelSource changes what the user calls a source, "" for the name it has by itself.
func (s *Store) LabelSource(id int64, label string) error {
	label = strings.TrimSpace(label)
	if utf8.RuneCountInString(label) > maxFileName {
		return fmt.Errorf("a name has %d characters at most", maxFileName)
	}
	x, err := s.Source(id)
	if err != nil {
		return err
	}
	if x.Label = label; label == x.Name {
		x.Label = ""
	}
	return s.editSources(x.PromptID, func(tx querier, _ Prompt) error {
		if _, err := tx.Exec(`UPDATE sources SET label = ? WHERE id = ?`, x.Label, id); err != nil {
			return err
		}
		return reindexSearch(tx, "source", id, x.searched())
	})
}

// ownName is the name of an archive item if the user gave it, not one from imageLabel.
func ownName(name string) string {
	if autoName.MatchString(name) {
		return ""
	}
	return name
}

var autoName = regexp.MustCompile(` rev\d+$`)

// path is where a file of the stash is.
func (s *Store) path(file string) string { return filepath.Join(s.Dir, filepath.FromSlash(file)) }

// insertSource adds the row, with its id if it has one.
func insertSource(tx querier, x Source) (int64, error) {
	use, _ := json.Marshal(x.Use)
	settings := []byte("{}")
	if x.Plays() {
		settings, _ = json.Marshal(x.Clip)
	}
	res, err := tx.Exec(`INSERT INTO sources (id, prompt_id, position, media, uuid, file, name, width, height, created_at, usejson, lineagejson, length_ms, settingsjson, label, slot)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, nullID(x.ID), x.PromptID, x.Position, x.Media, nullString(x.UUID), x.File, x.Name, x.Width, x.Height,
		x.CreatedAt.UTC().Format(time.RFC3339Nano), string(use), x.Lineage.json(), x.Length.Milliseconds(), string(settings), x.Label, x.Slot)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err == nil && x.Slot == 0 {
		_, err = tx.Exec(`UPDATE sources SET slot = id WHERE id = ?`, id)
	}
	if err != nil || x.Title() == "" {
		return id, err
	}
	return id, indexSearch(tx, "source", id, x.searched())
}

// unuse takes the mark from those used so, but for one of them.
func unuse(tx querier, promptID int64, as string, but int64) error {
	_, err := tx.Exec(`UPDATE sources SET usejson = json_remove(usejson, '$.as') WHERE prompt_id = ? AND id <> ? AND json_extract(usejson, '$.as') = ?`, promptID, but, as)
	return err
}

// SetUse changes what the next results do with a source. A song or a recording is made from one, so there the others lose
// the mark.
func (s *Store) SetUse(id int64, use Use) error {
	x, err := s.Source(id)
	if err != nil {
		return err
	}
	return s.editSources(x.PromptID, func(tx querier, p Prompt) error {
		if use.As != "" && !x.Can(use.As, p.Media) {
			return errors.New("it cannot be used so")
		}
		if p.Listens() && use.As != "" {
			if err := unuse(tx, p.ID, AsSound, id); err != nil {
				return err
			}
		}
		return writeUse(tx, id, use)
	})
}

// EditNext makes the next edits change an image of a prompt and nothing else, or rather a copy of it among the sources: the one
// that is there, as this is asked for again and again.
func (s *Store) EditNext(promptID, imageID int64) (x Source, err error) {
	img, err := s.Image(imageID)
	if err != nil {
		return x, err
	}
	all, err := s.Sources(promptID)
	if err != nil {
		return x, err
	}
	i := slices.IndexFunc(all, func(x Source) bool {
		o := x.Lineage.Origin
		return x.Media == img.Media && x.Lineage.ItemUUID == "" && o != nil && o.UUID == img.UUID
	})
	if i >= 0 {
		if x = all[i]; !x.Used() {
			x.Use.As = AsPicture
			err = s.SetUse(x.ID, x.Use)
		}
	} else {
		x, err = s.SourceFromImage(promptID, imageID, 0)
	}
	if err != nil {
		return x, err
	}
	return x, s.useAlone(x)
}

// useAlone takes the mark from the other pictures.
func (s *Store) useAlone(x Source) error {
	return s.editSources(x.PromptID, func(tx querier, _ Prompt) error { return unuse(tx, x.PromptID, AsPicture, x.ID) })
}

// addCopy adds a copy of a picture, video or sound, file, as AddSource does. x is what addSource wants to know.
func (s *Store) addCopy(x Source, file string) (Source, error) {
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
	return s.addNew(x, pngData, played)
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

// SourceFromImage adds a copy of an image or video, into as in AddSource.
func (s *Store) SourceFromImage(promptID, imageID, into int64) (Source, error) {
	img, err := s.Image(imageID)
	if err != nil {
		return Source{}, err
	}
	x, err := copyOfImage(s.DB, promptID, img)
	if err != nil {
		return Source{}, err
	}
	x.ID = into
	return s.addCopy(x, img.File)
}

// SourceFromItem adds a copy of an archive item.
func (s *Store) SourceFromItem(promptID, fileID, into int64) (Source, error) {
	f, err := s.ArchiveFile(fileID)
	if err != nil {
		return Source{}, err
	}
	x := Source{ID: into, PromptID: promptID, Media: f.Media, Clip: ClipInfo{Sound: f.Audio()}, Name: f.Name, Label: ownName(f.Name), Length: f.Length, Lineage: Lineage{Origin: f.Origin(), Item: f.ID, ItemUUID: f.UUID}}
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
	return s.addCopy(x, f.File)
}

// ContinueHere makes the next videos of a prompt go on from a copy of a video, the one that is there or a new one. With alone they begin
// with it, so the other pictures lose the mark: for a model that does not follow all of them.
func (s *Store) ContinueHere(promptID int64, video Image, alone bool) (x Source, err error) {
	all, err := s.Sources(promptID)
	if err != nil {
		return x, err
	}
	i := slices.IndexFunc(append(all.Pictures(), all...), func(x Source) bool {
		return x.Video() && (!x.Used() || x.Use.As == AsPicture) && x.Lineage.Origin != nil && x.Lineage.Origin.UUID == video.UUID
	})
	if i >= 0 {
		x = append(all.Pictures(), all...)[i]
		x.Use.As = AsPicture
		err = s.SetUse(x.ID, x.Use)
	} else {
		x, err = s.SourceFromImage(promptID, video.ID, 0)
	}
	if err != nil || !alone {
		return x, err
	}
	return x, s.useAlone(x)
}

// SourceFromFrame adds a copy of a video, for the next videos to begin with frame at of it. frame is its picture, nil if the
// browser is to make it when it shows the source media.
func (s *Store) SourceFromFrame(promptID int64, video Image, frame []byte, at int) (Source, error) {
	x, err := s.SourceFromImage(promptID, video.ID, 0)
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

// frameUsed tells whether an image or video, or a job, was made from a frame, or a revision names it.
func (s *Store) frameUsed(x Source, n int) (used bool, err error) {
	id := itoa(x.ID)
	err = s.DB.QueryRow(`SELECT EXISTS (SELECT 1 FROM drips WHERE prompt_id = ?1 AND instr(request, ?2) > 0)
		OR EXISTS (SELECT 1 FROM jobs WHERE prompt_id = ?1 AND state <> 'done' AND json_extract(params, ?3) = ?4)
		OR EXISTS (SELECT 1 FROM prompt_revisions v, json_each(v.usesjson) u WHERE v.prompt_id = ?1 AND json_extract(u.value, '$.uuid') = ?5 AND json_extract(u.value, '$.frame') = ?4)`,
		x.PromptID, `"source_id":`+id+`,"frame":`+strconv.Itoa(n)+`}`, `$.frames."`+id+`"`, n, x.UUID).Scan(&used)
	return used, err
}

// HasFrame tells whether the picture of its frame is there. An image always is.
func (s *Store) HasFrame(x Source) bool {
	_, err := os.Stat(s.path(x.PNG()))
	return err == nil || !x.Video()
}

// copySources gives prompt to those of prompt from, by the places they are copies of; undo removes their files.
func (s *Store) copySources(tx querier, from, to int64) (copies map[int64]Source, undo func(), err error) {
	var undos []func()
	copies = map[int64]Source{}
	undo = func() {
		for _, u := range undos {
			u()
		}
	}
	all, err := sourcesOf(tx, from)
	if err != nil {
		return copies, undo, err
	}
	for _, x := range all {
		n, u, err := s.copySource(tx, x, to, x.Use)
		undos = append(undos, u)
		if err != nil {
			return copies, undo, err
		}
		copies[x.Slot] = n
	}
	return copies, undo, nil
}

// copySource gives prompt to a copy of a source, last and used as use says; undo removes its files.
func (s *Store) copySource(tx querier, x Source, to int64, use Use) (n Source, undo func(), err error) {
	undo = func() {}
	if x.Empty() {
		n = Source{PromptID: to, Media: x.Media, CreatedAt: time.Now(), Use: use, Label: x.Label}
		if n.Position, err = nextSourcePlace(tx, to); err == nil {
			n.ID, err = insertSource(tx, n)
			n.Slot = n.ID
		}
		return n, undo, err
	}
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
		return n, undo, err
	}
	n, undo, err = s.addSource(tx, Source{PromptID: to, Media: x.Media, Name: x.Name, Label: x.Label, Length: x.Length, Clip: x.Clip, Use: use,
		Lineage: Lineage{Origin: x.OriginOf(), Item: x.Lineage.Item, ItemUUID: x.Lineage.ItemUUID}}, data, played)
	if err == nil && frame != nil {
		var thumb []byte
		if thumb, err = makeThumb(frame); err == nil {
			err = errors.Join(safefile.Write(s.path(n.PNG()), frame), safefile.Write(ThumbFile(s.path(n.File)), thumb))
		}
	}
	return n, undo, err
}

func writeUse(tx querier, id int64, use Use) error {
	b, _ := json.Marshal(use)
	_, err := tx.Exec(`UPDATE sources SET usejson = ? WHERE id = ?`, string(b), id)
	return err
}

// Take is something for the source media of a new prompt: a source of another prompt, or an image or video.
type Take struct {
	Source, Image int64 // one of them, or none: an empty place
	Use           Use   // Frame 0 = that of the source, or one near the end of the video
}

// take gives a prompt a copy of it.
func (s *Store) take(tx querier, t Take, to int64) (undo func(), err error) {
	undo = func() {}
	if t.Source == 0 && t.Image == 0 {
		_, undo, err = s.copySource(tx, Source{Media: MediaImage}, to, t.Use)
		return undo, err
	}
	if t.Source != 0 {
		x, err := sourceByID(tx, t.Source)
		if err != nil {
			return undo, err
		}
		_, undo, err = s.copySource(tx, x, to, t.Use)
		return undo, err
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
		played, err = os.ReadFile(s.path(img.File))
	}
	if err != nil {
		return undo, err
	}
	x.Use = t.Use
	_, undo, err = s.addSource(tx, x, still, played)
	return undo, err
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
	By      int64 // what replaced it, 0 = nothing (ReplaceSource)
	Frame   int   // that of the current revision then, if replaced
}

// ReplaceSource puts what add adds to a prompt into the place of a source: it is used as that was, if it can be, and has its label.
// The old one is deleted as by DeleteSource.
func (s *Store) ReplaceSource(id int64, add func(promptID int64) (Source, error)) (Source, *DeletedSource, error) {
	was, err := s.Source(id)
	if err != nil {
		return was, nil, err
	}
	all, err := s.Sources(was.PromptID)
	if err != nil {
		return was, nil, err
	}
	x, err := add(was.PromptID)
	if err != nil {
		return x, nil, err
	}
	frame := 0
	err = s.editSources(was.PromptID, func(tx querier, p Prompt) error {
		if heard := all.Sound(); p.Listens() && heard != nil && heard.ID != id { // the new one took its mark
			if err := writeUse(tx, heard.ID, heard.Use); err != nil {
				return err
			}
		}
		if !was.Used() || x.Can(was.Use.As, p.Media) {
			x.Use.As = was.Use.As
		}
		if err := writeUse(tx, x.ID, x.Use); err != nil {
			return err
		}
		x.Position, x.Label = was.Position, cmp.Or(was.Label, x.Label)
		x.Slot = was.Slot
		if _, err := tx.Exec(`UPDATE sources SET position = ?, label = ?, slot = ? WHERE id = ?`, x.Position, x.Label, x.Slot, x.ID); err != nil {
			return err
		}
		var err error
		if frame, err = followSlot(tx, x, x.Use.Frame); err != nil {
			return err
		}
		return reindexSearch(tx, "source", x.ID, x.searched())
	})
	if err != nil {
		return x, nil, err
	}
	d, err := s.DeleteSource(id)
	if err != nil {
		return x, nil, err
	}
	d.By, d.Use, d.Frame = x.ID, was.Use, frame
	return x, d, nil
}

// takeBack removes what replaced a source, for Undo. One that something was made from meanwhile stays, unused.
func (s *Store) takeBack(id int64) error {
	x, err := s.Source(id)
	if errors.Is(err, ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	var needed bool
	n := `"source_id":` + itoa(id)
	if err := s.DB.QueryRow(`SELECT EXISTS (SELECT 1 FROM drips WHERE prompt_id = ?2 AND (instr(request, ?3 || '}') > 0 OR instr(request, ?3 || ',') > 0))
		OR EXISTS (SELECT 1 FROM jobs WHERE state <> 'done' AND `+sourceJobs+`)`, id, x.PromptID, n).Scan(&needed); err != nil {
		return err
	}
	if needed {
		if _, err := s.DB.Exec(`UPDATE sources SET slot = id WHERE id = ?`, id); err != nil {
			return err
		}
		x.Use.As = ""
		return s.SetUse(id, x.Use)
	}
	d, err := s.DeleteSource(id)
	if err == nil {
		s.ForgetSource(d)
	}
	return err
}

// StarredSources are the sources of a prompt that are copies of a result with a star, by their ids.
func (s *Store) StarredSources(promptID int64) (map[int64]bool, error) {
	ids, err := int64List(s.DB, `SELECT x.id FROM sources x JOIN drips d ON d.id = json_extract(x.lineagejson, '$.origin.drip') AND d.uuid = json_extract(x.lineagejson, '$.origin.uuid')
		WHERE x.prompt_id = ? AND d.favorite <> 0`, promptID)
	out := map[int64]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out, err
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
	if x.Empty() {
		return d, s.editSources(x.PromptID, func(tx querier, _ Prompt) error {
			return deleteSourceRow(tx, id)
		})
	}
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

// UndoSource puts a deleted source back in its place, with its waiting jobs. A song or a recording stays with the one chosen since.
func (s *Store) UndoSource(d *DeletedSource) error {
	abs, park := s.path(d.File), s.parked(d.File)
	if _, err := os.Stat(park); err != nil && !d.Empty() {
		return errors.New("the deleted image's file is gone; it cannot be restored")
	}
	if d.By != 0 {
		if err := s.takeBack(d.By); err != nil {
			return err
		}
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
		if p.Listens() && all.Sound() != nil {
			x.Use.As = ""
		}
		if _, err := insertSource(tx, x); err != nil {
			return err
		}
		if d.By != 0 {
			if _, err := followSlot(tx, x, d.Frame); err != nil {
				return err
			}
		}
		for _, id := range d.Results {
			if _, err := tx.Exec(`UPDATE drips SET source_id = ? WHERE id = ? AND source_id IS NULL`, d.ID, id); err != nil {
				return err
			}
		}
		if err := putJobsBack(tx, d.Waiting); err != nil || d.Empty() {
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
	if d.Empty() {
		return
	}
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
	x.Use.As = AsPicture
	x, undo, err := s.addSource(tx, x, still, played)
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
