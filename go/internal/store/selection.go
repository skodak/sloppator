package store

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"slices"

	"github.com/skodak/sloppator/go/internal/safefile"
)

// A revision is its text and its selection: which of the source media are used, and as what. The selection of the draft are the marks
// themselves (Source.Use).

// Selected is one source in the selection of a revision. It tells enough to find it again when it is gone.
type Selected struct {
	Slot    int64   `json:"slot"` // its place, whatever is there by now
	Source  int64   `json:"source"`
	UUID    string  `json:"uuid"` // "" = the place was empty
	Media   string  `json:"media"`
	As      string  `json:"as"`
	Frame   int     `json:"frame,omitempty"` // of a video used as a picture
	Lineage Lineage `json:"lineage"`         // of the source
}

// Selection are those used, in their order. All others are not.
type Selection []Selected

func (l Selection) json() string {
	if l == nil {
		l = Selection{}
	}
	b, _ := json.Marshal(l) // nothing in it can fail
	return string(b)
}

// Selection is what is marked now.
func (l Sources) Selection() (out Selection) {
	for _, x := range l.Used() {
		e := Selected{Slot: x.Slot, Source: x.ID, UUID: x.UUID, Media: x.Media, As: x.Use.As, Lineage: x.Lineage}
		if x.Video() && e.As == AsPicture {
			e.Frame = x.Use.Frame
		}
		out = append(out, e)
	}
	return out
}

func (l Selection) at(slot int64) *Selected {
	for i := range l {
		if l[i].Slot == slot {
			return &l[i]
		}
	}
	return nil
}

// Same tells whether both use the same files in the same way.
func (l Selection) Same(o Selection) bool {
	return len(l) == len(o) && !slices.ContainsFunc(l, func(e Selected) bool {
		b := o.at(e.Slot)
		return b == nil || b.UUID != e.UUID || b.As != e.As || b.Frame != e.Frame
	})
}

// Is tells whether x is what was used: that very file, or another copy of the same thing. What came into an empty place is what was
// meant to be there.
func (e Selected) Is(x Source) bool {
	if e.UUID == "" || e.UUID == x.UUID {
		return true
	}
	a, b := e.Lineage, x.Lineage
	if e.Media != x.Media || a.ItemUUID != b.ItemUUID || a.At != b.At {
		return false
	}
	if a.Origin == nil || b.Origin == nil {
		return a.ItemUUID != "" && a.Origin == b.Origin
	}
	return a.Origin.UUID == b.Origin.UUID
}

// In are all sources of the prompt, used as the selection says. missing are those of it that are gone or replaced: nothing is used
// for them.
func (l Selection) In(all Sources) (out Sources, missing Selection) {
	out = slices.Clone(all)
	for i := range out {
		x := &out[i]
		if e := l.at(x.Slot); e != nil && e.Is(*x) {
			x.Use = e.use(*x)
		} else {
			x.Use.As = ""
		}
	}
	for _, e := range l {
		if i := slices.IndexFunc(all, func(x Source) bool { return x.Slot == e.Slot }); i < 0 || !e.Is(all[i]) {
			missing = append(missing, e)
		}
	}
	return out, missing
}

// use is how x is used in this place. A frame is one of that video, no other.
func (e Selected) use(x Source) Use {
	u := Use{As: e.As, Frame: x.Use.Frame}
	if e.Frame > 0 && x.Video() && e.Is(x) && e.UUID != "" {
		u.Frame = e.Frame
	}
	return u
}

// setSelection writes it to a revision.
func setSelection(tx querier, revisionID int64, l Selection) error {
	_, err := tx.Exec(`UPDATE prompt_revisions SET usesjson = ? WHERE id = ?`, l.json(), revisionID)
	return err
}

// NoteSelection gives the current revision, just made, the marks as they are now.
func (s *Store) NoteSelection(part PartID) error {
	v, err := s.LatestRevision(part)
	if err != nil {
		return err
	}
	all, err := s.Sources(part)
	if err != nil {
		return err
	}
	return setSelection(s.DB, v.ID, all.Selection())
}

// followSlot has the current revisions of all parts use x, which came into the place of what they used. frames are those of x, if it is a video: 0 =
// the one it has. was are the frames of the other one. Older revisions keep what they had.
func followSlot(tx querier, x Source, frames map[PartID]int) (was map[PartID]int, err error) {
	was = map[PartID]int{}
	parts, err := partsOf(tx, x.PromptID)
	if err != nil {
		return nil, err
	}
	for _, p := range parts {
		v, err := latestRevision(tx, p.ID)
		if errors.Is(err, ErrNotFound) {
			continue
		} else if err != nil {
			return nil, err
		}
		e := v.Uses.at(x.Slot)
		if e == nil {
			continue
		}
		was[p.ID] = e.Frame
		*e = Selected{Slot: x.Slot, Source: x.ID, UUID: x.UUID, Media: x.Media, As: e.As, Lineage: x.Lineage}
		if x.Video() && e.As == AsPicture {
			e.Frame = cmp.Or(frames[p.ID], x.Use.Frame)
		}
		if err := setSelection(tx, v.ID, v.Uses); err != nil {
			return nil, err
		}
	}
	return was, nil
}

// mark changes the marks to a selection: whatever is in its places now is used so. It returns the videos that use another frame than
// before, and how many of the selection cannot be.
func mark(tx querier, p Prompt, l Selection) (framed Sources, lost int, err error) {
	all, err := sourcesOf(tx, p.Part)
	if err != nil {
		return nil, 0, err
	}
	lost = len(l)
	for _, x := range all {
		use := Use{Frame: x.Use.Frame}
		if e := l.at(x.Slot); e != nil && x.Can(e.As, p.Media) {
			use = e.use(x)
			lost--
		}
		if use == x.Use {
			continue
		}
		if err := writeUse(tx, p.Part, x.Slot, use); err != nil {
			return nil, 0, err
		}
		if x.Video() && use.Frame != x.Use.Frame {
			x.Use = use
			framed = append(framed, x)
		}
	}
	return framed, lost, nil
}

// showFrames gives videos the thumbnail of the frame they use now. One without its picture gets it from the browser.
func (s *Store) showFrames(l Sources) error {
	for _, x := range l {
		data, err := os.ReadFile(s.path(x.PNG()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if _, err := s.DB.Exec(`UPDATE sources SET frame = ? WHERE id = ?`, x.Use.Frame, x.ID); err != nil {
			return err
		}
		thumb, err := makeThumb(data)
		if err != nil {
			return err
		}
		if err := safefile.Write(ThumbFile(s.path(x.File)), thumb); err != nil {
			return err
		}
	}
	return nil
}

// Before is the draft that Revert or Restore replaced, for Undo.
type Before struct {
	Part  PartID
	Text  string // what the editor had
	uses  marks
	added []int64
}

func (s *Store) before(part PartID) (*Before, error) {
	p, err := s.PromptOfPart(part)
	if err != nil {
		return nil, err
	}
	text := p.DraftText.String
	if !p.DraftText.Valid {
		v, err := s.LatestRevision(part)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		text = v.Text
	}
	m, err := marksOf(s.DB, part)
	return &Before{Part: part, Text: text, uses: m}, err
}

// Revert drops what is not saved, text and marks, and returns the current revision, whose text the editor goes back to; empty when there
// is none.
func (s *Store) Revert(part PartID) (v Revision, b *Before, err error) {
	if v, err = s.LatestRevision(part); err != nil && !errors.Is(err, ErrNotFound) {
		return v, nil, err
	}
	if b, err = s.before(part); err != nil {
		return v, nil, err
	}
	return v, b, s.draft(part, sql.NullString{}, v.Uses, v.Known, nil)
}

// draft makes a text and a selection what is not saved yet.
func (s *Store) draft(part PartID, text sql.NullString, l Selection, known bool, lost *int) error {
	var framed Sources
	err := s.editPart(part, func(tx querier, p Prompt) error {
		if _, err := tx.Exec(`UPDATE prompt_parts SET draft_text = ? WHERE id = ?`, text, part); err != nil || !known {
			return err
		}
		f, n, err := mark(tx, p, l)
		if framed = f; lost != nil {
			*lost = n
		}
		return err
	})
	if err != nil {
		return err
	}
	return s.showFrames(framed)
}

// Restore makes the text and the selection of a revision the draft again. What is in its places by now is used, or with files what was
// used then: copied again from what that was a copy of, beside what is there now. lost is how many are used no more, as they are gone.
func (s *Store) Restore(v Revision, files bool) (b *Before, lost int, err error) {
	if b, err = s.before(v.PartID); err != nil {
		return nil, 0, err
	}
	l := slices.Clone(v.Uses)
	if files {
		if l, lost, err = s.bringBack(b, l); err != nil {
			return nil, 0, errors.Join(err, s.UndoDraft(b))
		}
	}
	cur, err := s.LatestRevision(v.PartID)
	n := 0
	if err == nil {
		err = s.draft(v.PartID, sql.NullString{String: v.Text, Valid: v.Text != cur.Text}, l, v.Known, &n)
	}
	if err != nil {
		return nil, 0, errors.Join(err, s.UndoDraft(b))
	}
	return b, lost + n, nil
}

// bringBack finds or copies what a selection used, where its places have something else, and returns the selection of these.
func (s *Store) bringBack(b *Before, l Selection) (out Selection, lost int, err error) {
	after := int64(0) // the source that the next one comes behind
	for i, e := range l {
		all, err := s.Sources(b.Part)
		if err != nil {
			return nil, 0, err
		}
		here := slices.IndexFunc(all, func(x Source) bool { return x.Slot == e.Slot })
		if here < 0 || !e.Is(all[here]) { // is another copy of it there that nothing else in the selection is?
			if j := slices.IndexFunc(all, func(x Source) bool {
				return e.UUID != "" && e.Is(x) && !slices.ContainsFunc(append(out, l[i+1:]...), func(o Selected) bool { return o.Slot == x.Slot })
			}); j >= 0 {
				here, e.Slot = j, all[j].Slot
			}
		}
		if here >= 0 && e.Is(all[here]) {
			after, out = all[here].ID, append(out, e)
			continue
		}
		if here >= 0 {
			after = all[here].ID
		}
		x, err := s.copyAgain(b.Part, e)
		if errors.Is(err, ErrNotFound) {
			lost++
			continue
		} else if err != nil {
			return nil, 0, err
		}
		b.added = append(b.added, x.ID)
		if err := s.MoveSource(x.ID, 1+slices.IndexFunc(all, func(x Source) bool { return x.ID == after })); err != nil {
			return nil, 0, err
		}
		if here < 0 { // its place is free
			if _, err := s.DB.Exec(`UPDATE sources SET slot = ? WHERE id = ?`, e.Slot, x.ID); err != nil { // its marks are set after
				return nil, 0, err
			}
			x.Slot = e.Slot
		}
		if e.Slot, e.UUID, e.Source = x.Slot, x.UUID, x.ID; x.Video() && e.As == AsPicture && e.Frame == 0 {
			e.Frame = x.Use.Frame // it was a picture of it
		}
		after, out = x.ID, append(out, e)
	}
	return out, lost, nil
}

// Original is what something selected was a copy of and can be copied from again: one of these.
type Original struct {
	Item, Image, Source int64
	Thumb               string // where the web UI has its thumbnail
	at                  int
}

// OriginalOf finds it, ErrNotFound if it is gone or was a file of the user.
func (s *Store) OriginalOf(e Selected) (Original, error) {
	if id := e.Lineage.Item; id != 0 {
		f, err := s.ArchiveFile(id)
		if err == nil && f.UUID == e.Lineage.ItemUUID {
			return Original{Item: id, Thumb: "/arc/" + f.UUID + ".thumb"}, nil
		} else if err != nil && !errors.Is(err, ErrNotFound) {
			return Original{}, err
		}
	}
	at := e.Lineage.At
	for o := e.Lineage.Origin; o != nil; o = o.From {
		if o.Made == "start" {
			x, err := s.Source(o.Drip)
			if err == nil && x.UUID == o.UUID {
				return Original{Source: x.ID, at: at, Thumb: x.ThumbURL()}, nil
			} else if err != nil && !errors.Is(err, ErrNotFound) {
				return Original{}, err
			}
			at = cmp.Or(at, o.At)
			continue // a copy of the next
		}
		img, err := s.Image(o.Drip)
		if err == nil && img.UUID == o.UUID {
			return Original{Image: img.ID, at: at, Thumb: "/img/" + img.UUID + ".thumb"}, nil
		} else if err != nil && !errors.Is(err, ErrNotFound) {
			return Original{}, err
		}
		break // what that was made from is something else
	}
	return Original{}, ErrNotFound
}

// copyAgain gives a prompt another copy of what a source was a copy of.
func (s *Store) copyAgain(part PartID, e Selected) (x Source, err error) {
	o, err := s.OriginalOf(e)
	if err != nil {
		return x, err
	}
	switch {
	case o.Item != 0:
		x, err = s.SourceFromItem(part, o.Item, 0)
	case o.Image != 0:
		x, err = s.SourceFromImage(part, o.Image, 0)
	default:
		var from Source
		if from, err = s.Source(o.Source); err != nil {
			return x, err
		}
		undo := func() {}
		err = s.editPart(part, func(tx querier, p Prompt) (err error) {
			x, undo, err = s.copySource(tx, from, p.ID, part, Use{As: e.As, Frame: e.Frame})
			return err
		})
		if err != nil {
			undo()
		}
	}
	if err == nil && x.Video() && e.Media == MediaImage && o.at > 0 && o.at <= x.Clip.Frames { // it was a picture of that frame
		x.Use.Frame = o.at
		err = s.SetUse(part, x.ID, x.Use)
	}
	return x, err
}

// UndoDraft puts back what Revert or Restore replaced. What was added and used meanwhile stays, unused.
func (s *Store) UndoDraft(b *Before) error {
	for _, id := range b.added {
		if err := s.takeBack(b.Part, id); err != nil {
			return err
		}
	}
	var framed Sources
	err := s.editPart(b.Part, func(tx querier, p Prompt) error {
		cur, err := latestRevision(tx, p.Part)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if _, err := tx.Exec(`UPDATE prompt_parts SET draft_text = ? WHERE id = ?`, nullStringIf(b.Text, b.Text != cur.Text), p.Part); err != nil {
			return err
		}
		all, err := sourcesOf(tx, p.Part)
		if err != nil {
			return err
		}
		for _, x := range all {
			use, ok := b.uses[x.Slot]
			if !ok { // it was not used
				use = Use{Frame: x.Use.Frame}
			}
			if use == x.Use {
				continue
			}
			if err := writeUse(tx, p.Part, x.Slot, use); err != nil {
				return err
			}
			if x.Video() && use.Frame != x.Use.Frame && use.Frame != 0 {
				x.Use = use
				framed = append(framed, x)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return s.showFrames(framed)
}
