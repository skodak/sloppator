package store

import (
	"errors"
	"testing"
)

// A prompt for a film with parts: texts, revisions and marks are of each, the source media of all.
func TestParts(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreatePromptFor(f.ID, MediaVideo)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	uses := func(part PartID) string {
		t.Helper()
		all, err := st.Sources(part)
		must(err)
		out := ""
		for _, x := range all {
			out += x.Title() + "=" + x.Use.As + " "
		}
		return out
	}
	check := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %q, not %q", what, got, want)
		}
	}
	one := p.Part
	v1, err := st.AddRevision(one, "a possum climbs", "edit", "")
	must(err)
	check("label of the only part", v1.Label(), "rev1")
	a, err := st.AddSource(one, grayPNG(t, 8, 8, 1), "a", 0, Lineage{})
	must(err)
	_, _, err = st.SaveText(one, "a possum climbs higher", "edit", "")
	must(err)

	two, err := st.AddPart(one, true)
	must(err)
	p2, err := st.Prompt(p.ID)
	must(err)
	if p2.Part != two || p2.PartNumber != 2 || p2.Parts != 2 || !p2.Dirty() || p2.DraftText.String != "a possum climbs higher" {
		t.Errorf("%+v", p2)
	}
	check("marks of the new part", uses(two), "a=picture ")
	b, err := st.AddSource(two, grayPNG(t, 8, 8, 2), "b", 0, Lineage{})
	must(err)
	must(st.SetUse(two, a.ID, Use{}))
	check("1", uses(one), "a=picture b= ")
	check("2", uses(two), "a= b=picture ")
	w1, _, err := st.SaveText(two, "it falls", "edit", "")
	must(err)
	check("label", w1.Label(), "2·1")
	if v1, _ = st.Revision(v1.ID); v1.Label() != "1·1" {
		t.Error(v1.Label())
	}
	if w1.PartID != two || w1.Number != 1 || w1.PromptID != p.ID {
		t.Errorf("%+v", w1)
	}
	if q, _ := st.PromptOfPart(one); q.Dirty() || q.PartNumber != 1 {
		t.Errorf("part 1 is dirty: %+v", q)
	}
	if l, _ := st.Revisions(one); len(l) != 2 {
		t.Error(l)
	}

	// The draft and the answer of one do not touch the other.
	if _, err := st.SaveDraft(one, "it sleeps"); err != nil {
		t.Fatal(err)
	}
	must(st.SetProposal(two, "it lands", ProposalMeta{}))
	if q, _ := st.PromptOfPart(two); q.DraftText.Valid || !q.Proposal.Valid {
		t.Errorf("%+v", q)
	}
	if q, _ := st.PromptOfPart(one); q.DraftText.String != "it sleeps" || q.Proposal.Valid {
		t.Errorf("%+v", q)
	}
	must(st.AcceptProposal(two, "it falls", "it lands", "ai", ""))
	if v, _ := st.LatestRevision(two); v.Text != "it lands" || v.Number != 2 {
		t.Errorf("%+v", v)
	}
	if l, err := st.Prompts(f.ID); err != nil || len(l) != 1 || l[0].Part != one || !l[0].Dirty() {
		t.Errorf("%+v %v", l, err)
	}

	// A star for each. The first part gives the tile.
	made := func(v Revision, c byte) Image {
		img := Image{PromptID: p.ID, RevisionID: v.ID, Request: []byte(`{}`)}
		must(st.AddImage(&img, grayPNG(t, 8, 8, c)))
		return img
	}
	i1, i2, i3 := made(v1, 3), made(w1, 4), made(w1, 5)
	for _, id := range []int64{i2.ID, i1.ID, i3.ID} {
		must(st.SetFavorite(id, true))
	}
	stars := func() (out string) {
		for _, i := range []Image{i1, i2, i3} {
			if x, _ := st.Image(i.ID); x.Favorite {
				out += "*"
			} else {
				out += "."
			}
		}
		return out
	}
	check("stars", stars(), "*.*")
	l, _ := st.Prompts(f.ID)
	check("tile", l[0].Thumb, i1.UUID)
	must(st.MovePart(two, 0))
	l, _ = st.Prompts(f.ID)
	check("tile after the move", l[0].Thumb, i3.UUID)
	if w1, _ = st.Revision(w1.ID); w1.Label() != "1·1" {
		t.Error(w1.Label())
	}
	must(st.MovePart(two, 1))

	// The lineage has the part.
	must(st.RenamePart(two, "The burrow"))
	copied, err := st.SourceFromImage(one, i3.ID, 0)
	must(err)
	check("label from the part", copied.Label, "The burrow")
	if copied.Lineage.Origin == nil || copied.Lineage.Origin.Part != two || copied.Lineage.Origin.Rev != 1 {
		t.Errorf("%+v", copied.Lineage.Origin)
	}
	must(st.SetUse(one, copied.ID, Use{}))

	// All parts follow what is replaced, older revisions do not; Undo.
	must(st.SetUse(two, a.ID, Use{As: AsPicture}))
	_, _, err = st.SaveText(two, "it lands", "edit", "")
	must(err)
	x, gone, err := st.ReplaceSource(one, a.ID, func(part PartID) (Source, error) {
		return st.AddSource(part, grayPNG(t, 8, 8, 9), "new", 0, Lineage{})
	})
	must(err)
	used := func(part PartID, id int64) bool {
		v, err := st.LatestRevision(part)
		must(err)
		e := v.Uses.at(a.Slot)
		return e != nil && e.Source == id
	}
	if !used(one, x.ID) || !used(two, x.ID) || x.Slot != a.Slot {
		t.Error("the revisions do not follow")
	}
	if q, _ := st.PromptOfPart(two); q.Dirty() {
		t.Error("part 2 is dirty")
	}
	must(st.UndoSource(gone))
	if !used(one, a.ID) || !used(two, a.ID) {
		t.Error("Undo")
	}

	// A copy has all, with sources of its own.
	must(st.RenamePart(two, "The landing"))
	cp, err := st.CopyPrompt(p.ID)
	must(err)
	parts, _ := st.Parts(cp.ID)
	if len(parts) != 2 || parts[1].Name != "The landing" || parts[1].ID == two {
		t.Fatalf("%+v", parts)
	}
	check("copied 1", uses(parts[0].ID), uses(one))
	check("copied 2", uses(parts[1].ID), uses(two))
	if q, _ := st.PromptOfPart(parts[0].ID); q.DraftText.String != "it sleeps" {
		t.Errorf("%+v", q)
	}
	if v, _ := st.LatestRevision(parts[1].ID); v.Text != "it lands" || len(v.Uses) != 2 || v.Uses[0].Source == a.ID {
		t.Errorf("%+v", v)
	}
	if hits, err := st.Search("landing", 10); err != nil || len(hits.Prompts) != 2 {
		t.Errorf("%+v %v", hits, err)
	}

	// Deleting one takes its own; the sources stay.
	if r, n, _, err := st.PartContents(two); err != nil || r != 3 || n != 2 {
		t.Error(r, n, err)
	}
	must(st.DeletePart(two))
	if there(st, i3.File) || !there(st, i1.File) || !there(st, b.File) {
		t.Error("files")
	}
	if _, err := st.PromptOfPart(two); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
	if err := st.DeletePart(one); err == nil {
		t.Error("the only part was deleted")
	}
	if p, _ = st.Prompt(p.ID); p.Part != one || p.Parts != 1 || p.InPart() != 0 {
		t.Errorf("%+v", p)
	}
	must(st.DeletePrompt(cp.ID))
	if hits, _ := st.Search("landing", 10); len(hits.Prompts) != 0 {
		t.Errorf("%+v", hits)
	}
	if r, err := Examine(st.Dir, func(string) bool { return true }); err != nil || len(r.Problems) > 0 {
		t.Errorf("%+v %v", r, err)
	}
}

// Sounds have one part.
func TestNoPartsForSounds(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	for _, media := range []string{MediaAudio, MediaMusic, MediaSpeech} {
		p, _ := st.CreatePromptFor(f.ID, media)
		if _, err := st.AddPart(p.Part, true); err == nil {
			t.Error(media)
		}
	}
}

// A part made from an old revision has its text and what it used, at the end; the draft there stays.
func TestPartFromRevision(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreatePromptFor(f.ID, MediaVideo)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	one := p.Part
	a, err := st.AddSource(one, grayPNG(t, 8, 8, 1), "a", 0, Lineage{})
	must(err)
	v1, err := st.AddRevision(one, "a possum climbs", "edit", "")
	must(err)
	must(st.SetUse(one, a.ID, Use{}))
	_, _, err = st.SaveText(one, "a possum sleeps", "edit", "")
	must(err)
	_, err = st.SaveDraft(one, "a possum dreams")
	must(err)
	last, err := st.AddPart(one, true)
	must(err)

	two, err := st.PartFromRevision(v1.ID)
	must(err)
	parts, err := st.Parts(p.ID)
	must(err)
	if len(parts) != 3 || parts[1].ID != last || parts[2].ID != two {
		t.Fatalf("%+v", parts)
	}
	v, err := st.LatestRevision(two)
	must(err)
	if v.Number != 1 || v.Text != "a possum climbs" || v.Source != "copy" || v.Note != "copy of 1·1" || len(v.Uses) != 1 || v.Uses[0].As != AsPicture {
		t.Errorf("%+v", v)
	}
	all, err := st.Sources(two)
	must(err)
	if all[0].Use.As != AsPicture {
		t.Errorf("marks: %+v", all[0].Use)
	}
	if q, _ := st.PromptOfPart(two); q.Dirty() {
		t.Error("the new part has a draft")
	}
	if q, _ := st.PromptOfPart(one); q.DraftText.String != "a possum dreams" {
		t.Errorf("draft: %+v", q.DraftText)
	}
	if all, _ := st.Sources(one); all[0].Use.As != "" {
		t.Error("the marks of the first part changed")
	}
}
