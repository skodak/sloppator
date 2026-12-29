package store

import (
	"encoding/json"
	"errors"
	"slices"
)

// Lineage: where things come from and where they went. Copies are files of their own, so all that ties them together is
// written down when they are made. Whatever makes a copy takes the whole lineage so far along and adds to it. It has to
// tell enough to find the original, also its file in a backup. Only ids, uuids (the names of the files) and numbers, never
// a name or a text: they come from prompts, and who deletes a prompt wants it gone.

// Lineage is the lineagejson of an image, a video or an archive item.
type Lineage struct {
	Origin *Origin `json:"origin,omitempty"` // what it was made from
	// The others that an edit was made from, <Picture 2> and so on, and what a video ends with, also when it begins with nothing.
	With []*Origin `json:"with,omitempty"`
	// Of a source: the frame (from 1) of the video in Origin that it is, 0 for its last one and for a copy of an image.
	At int `json:"at,omitempty"`
	// The archive item that a source is a copy of.
	Item             int64        `json:"item,omitempty"`
	ItemUUID         string       `json:"itemuuid,omitempty"`
	Stitch           []StitchPart `json:"stitch,omitempty"` // of a stitched video, and the kind of the transition between them, with its frames
	Transition       string       `json:"transition,omitempty"`
	TransitionFrames int          `json:"transitionframes,omitempty"`
}

func (l Lineage) json() string {
	b, _ := json.Marshal(l) // nothing in it can fail
	return string(b)
}

func parseLineage(text string) (l Lineage) {
	_ = json.Unmarshal([]byte(text), &l)
	return l
}

// Origin is an image, a video or a source that something was made from.
type Origin struct {
	Drip     int64  `json:"drip"` // ids are never given twice: it may be gone, but never another one. Made "start": the id of a source
	UUID     string `json:"uuid"`
	Media    string `json:"media"`
	Prompt   int64  `json:"prompt"`
	Revision int64  `json:"revision"`
	Rev      int    `json:"rev"`
	Part     PartID `json:"part,omitempty"` // of the prompt; its number would change
	Made     string `json:"made"`           // Image.Origin, or "start", the old name of a source
	Seed     int64  `json:"seed"`
	At       int    `json:"at,omitempty"`  // of a source: Lineage.At, or of a video the frame that was used
	As       string `json:"as,omitempty"`  // of a source video that was followed, but not as a picture: MediaVideo or MediaAudio
	End      bool   `json:"end,omitempty"` // of a source: the video ends with it
	// What that was made from in turn: the source of a video or an edit, the image that was redrawn, what a source is a copy of.
	From *Origin   `json:"from,omitempty"`
	With []*Origin `json:"with,omitempty"` // Lineage.With
}

// maxLineage is how far back it goes.
const maxLineage = 100

// Origin is nil for an upload and a stitched video.
func (f ArchiveFile) Origin() *Origin { return f.Lineage.Origin }

// Stitch are the parts of a stitched video, none of another item.
func (f ArchiveFile) Stitch() []StitchPart { return f.Lineage.Stitch }

// originOf is an image or video as a copy of it remembers it, with its lineage.
func originOf(q querier, img Image, deep int) (*Origin, error) {
	o := &Origin{Drip: img.ID, UUID: img.UUID, Media: img.Media, Prompt: img.PromptID, Revision: img.RevisionID, Made: img.Origin,
		Seed: img.Seed, With: img.Lineage.With}
	if err := q.QueryRow(`SELECT number, part_id FROM prompt_revisions WHERE id = ?`, img.RevisionID).Scan(&o.Rev, &o.Part); err != nil {
		return nil, err
	}
	var err error
	o.From, err = madeFrom(q, img, deep)
	return o, err
}

// OriginOf is a source as what is made of it remembers it.
func (x Source) OriginOf() *Origin {
	o := &Origin{Drip: x.ID, UUID: x.UUID, Media: x.Media, Prompt: x.PromptID, Made: "start", At: x.Lineage.At, From: x.Lineage.Origin}
	if x.Video() {
		if o.At = x.Use.Frame; o.At == 0 {
			o.As = map[string]string{AsVideo: MediaVideo, AsSound: MediaAudio}[x.Use.As]
		}
	}
	return o
}

// Of is what the lineage knows of one of the sources, by its id; nil = nothing.
func (l Lineage) Of(source int64) *Origin {
	for _, o := range append([]*Origin{l.Origin}, l.With...) {
		if o != nil && o.Made == "start" && o.Drip == source {
			return o
		}
	}
	return nil
}

// Frame tells which frame (as in Lineage.At) of which video an origin is, going back over copies of copies, of which the last one counts; 0 = of none.
func (o *Origin) Frame() (video int64, at int) {
	for ; o != nil && o.Made == "start"; o = o.From {
		if o.As != "" {
			return 0, 0
		}
		if at == 0 {
			at = o.At
		}
	}
	if o == nil || o.Media != MediaVideo {
		return 0, 0
	}
	return o.Drip, at
}

// madeFrom is what an image or video was made from: as it is now, else as it was noted. nil: nothing.
func madeFrom(q querier, img Image, deep int) (*Origin, error) {
	if img.SourceID.Valid {
		x, err := sourceByID(q, img.SourceID.Int64)
		if errors.Is(err, ErrNotFound) {
			return img.Lineage.Origin, nil
		} else if err != nil {
			return nil, err
		}
		o := x.OriginOf()
		if was := img.Lineage.Origin; was != nil && was.Drip == x.ID { // the frame can be another one by now
			o.At, o.As = was.At, was.As
		}
		return o, nil
	}
	if !img.SourceImageID.Valid || deep >= maxLineage {
		return img.Lineage.Origin, nil
	}
	src, err := scanImage(q.QueryRow(`SELECT `+imageCols+` FROM drips WHERE id = ?`, img.SourceImageID.Int64))
	if errors.Is(err, ErrNotFound) {
		return img.Lineage.Origin, nil
	} else if err != nil {
		return nil, err
	}
	return originOf(q, src, deep+1)
}

// OriginOf is an image or video with its lineage, from itself back.
func (s *Store) OriginOf(img Image) (*Origin, error) { return originOf(s.DB, img, 0) }

// MadeFrom is the lineage of what is made from sources, the first of them being its origin.
func MadeFrom(all []Source) Lineage {
	l := Lineage{Origin: all[0].OriginOf()}
	for _, x := range all[1:] {
		l.With = append(l.With, x.OriginOf())
	}
	l.shorten()
	return l
}

// EndsWith adds what a video ends with. It is never the origin, as the video does not go on from it.
func (l *Lineage) EndsWith(x Source) {
	o := x.OriginOf()
	o.End = true
	l.With = append(l.With, o)
	l.shorten()
}

func (l *Lineage) shorten() {
	if b, _ := json.Marshal(l); len(b) > maxPartsNote { // edits of edits, each from several: only what each was first made from
		for _, o := range append([]*Origin{l.Origin}, l.With...) {
			for o = o.From; o != nil; o = o.From {
				o.With = nil
			}
		}
	}
}

// maxPartsNote is how long the parts of a part may be, as JSON: they are left out of a film stitched to itself too often.
const maxPartsNote = 32 << 10

// StitchPartOf is a part of a stitched video with all that is known about it, as it can be deleted later.
func StitchPartOf(f ArchiveFile, from, to int) StitchPart {
	p := StitchPart{ID: f.ID, UUID: f.UUID, From: from, To: to, Origin: f.Origin(), Parts: f.Stitch()}
	if b, _ := json.Marshal(p.Parts); len(b) > maxPartsNote {
		p.Parts = nil
	}
	return p
}

// CopiesOf are the items of archives that are copies of an image or video, or copies of such copies.
func (s *Store) CopiesOf(imageID int64) ([]ArchiveFile, error) {
	return s.itemsOf(`SELECT id FROM archive_files WHERE `+copyOf+` OR source_drip_id = ?1 ORDER BY id`, imageID)
}

// StitchedFrom are the stitched videos that an item is a part of.
func (s *Store) StitchedFrom(fileID int64) ([]ArchiveFile, error) {
	return s.itemsOf(`SELECT id FROM archive_files WHERE EXISTS (SELECT 1 FROM json_each(archive_files.lineagejson, '$.stitch') p
		WHERE json_extract(p.value, '$.id') = ?1) ORDER BY id`, fileID)
}

func (s *Store) itemsOf(idQuery string, arg any) ([]ArchiveFile, error) {
	ids, err := int64List(s.DB, idQuery, arg)
	if err != nil {
		return nil, err
	}
	var out []ArchiveFile
	for _, id := range ids {
		f, err := s.ArchiveFile(id)
		if errors.Is(err, ErrNotFound) {
			continue
		} else if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

// PromptsBeginningWith are the prompts with a source that is a copy of an image, or a frame of a video.
func (s *Store) PromptsBeginningWith(imageID int64) ([]Prompt, error) {
	return s.promptsOf(`SELECT prompt_id FROM sources WHERE `+copyOf+` ORDER BY id`, imageID)
}

// PromptsBeginningWithItem is the same for an archive item.
func (s *Store) PromptsBeginningWithItem(fileID int64) ([]Prompt, error) {
	return s.promptsOf(`SELECT prompt_id FROM sources WHERE json_extract(lineagejson, '$.item') = ? ORDER BY id`, fileID)
}

func (s *Store) promptsOf(idQuery string, arg any) ([]Prompt, error) {
	ids, err := int64List(s.DB, idQuery, arg)
	if err != nil {
		return nil, err
	}
	var out []Prompt
	for i, id := range ids {
		if slices.Contains(ids[:i], id) {
			continue
		}
		p, err := s.Prompt(id)
		if errors.Is(err, ErrNotFound) {
			continue
		} else if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}
