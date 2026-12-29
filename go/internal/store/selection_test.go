package store

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
)

// uses writes a selection or the marks as "place:as", with ! for a file that is not there.
func uses(l Selection, all Sources) string {
	var out []string
	for _, e := range l {
		s := fmt.Sprintf("%d:%s", e.Slot, e.As)
		if _, missing := (Selection{e}).In(all); len(missing) > 0 {
			s += "!"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestSelections(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	from, _ := st.CreatePromptFor(f.ID, MediaImage)
	v0, _ := st.AddRevision(from.Part, "possums", "edit", "")
	img := drawn(t, st, from.ID, v0.ID, "generate")
	p, _ := st.CreatePromptFor(f.ID, MediaImage)
	a, err := st.SourceFromImage(p.Part, img.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := st.AddSource(p.Part, grayPNG(t, 8, 8, 1), "b", 0, Lineage{})
	dirty := func(want bool) {
		t.Helper()
		got, err := st.Prompt(p.ID)
		if err != nil || got.Dirty() != want {
			t.Errorf("unsaved %v, want %v (%v)", got.Dirty(), want, err)
		}
		list, err := st.Prompts(f.ID)
		if err != nil || list[1].Dirty() != want {
			t.Errorf("list: unsaved %v, want %v (%v)", list[1].Dirty(), want, err)
		}
	}
	save := func(text string, made bool) Revision {
		t.Helper()
		v, created, err := st.SaveText(p.Part, text, "edit", "")
		if err != nil || created != made {
			t.Errorf("%q: made %v, want %v (%v)", text, created, made, err)
		}
		dirty(false)
		return v
	}
	now := func(want string) Sources {
		t.Helper()
		all, _ := st.Sources(p.Part)
		if s := uses(all.Selection(), all); s != want {
			t.Errorf("marks %q, want %q", s, want)
		}
		return all
	}
	saved := func(id int64, want string) {
		t.Helper()
		v, _ := st.Revision(id)
		all, _ := st.Sources(p.Part)
		if s := uses(v.Uses, all); s != want || !v.Known {
			t.Errorf("rev%d %q, want %q", v.Number, s, want)
		}
	}
	A, B := itoa(a.ID), itoa(b.ID)

	dirty(false) // no text yet: marks alone are nothing to save
	one := save("hat", true)
	saved(one.ID, A+":picture "+B+":picture")
	_ = st.SetUse(p.Part, b.ID, Use{})
	dirty(true)
	_ = st.SetUse(p.Part, b.ID, Use{As: AsPicture})
	dirty(false)
	save("hat", false)

	// Another mark is another revision of the same text.
	_ = st.SetUse(p.Part, a.ID, Use{})
	two := save("hat", true)
	saved(two.ID, B+":picture")
	saved(one.ID, A+":picture "+B+":picture")

	// Revert, and Undo.
	_ = st.SetUse(p.Part, a.ID, Use{As: AsPicture})
	_, _ = st.SaveDraft(p.Part, "cap")
	v, before, err := st.Revert(p.Part)
	if err != nil || v.ID != two.ID {
		t.Fatal(v, err)
	}
	now(B + ":picture")
	dirty(false)
	if err := st.UndoDraft(before); err != nil {
		t.Fatal(err)
	}
	now(A + ":picture " + B + ":picture")
	if p, _ := st.Prompt(p.ID); p.DraftText.String != "cap" {
		t.Errorf("draft %q", p.DraftText.String)
	}
	_, _, _ = st.Revert(p.Part)

	// The current revision follows what replaces a source, older ones do not.
	c, gone, err := st.ReplaceSource(p.Part, b.ID, func(id PartID) (Source, error) {
		return st.AddSource(id, grayPNG(t, 8, 8, 2), "c", 0, Lineage{})
	})
	if err != nil || c.Slot != b.ID {
		t.Fatal(c.Slot, err)
	}
	dirty(false)
	saved(two.ID, B+":picture")
	saved(one.ID, A+":picture "+B+":picture!")
	if err := st.UndoSource(gone); err != nil {
		t.Fatal(err)
	}
	dirty(false)
	saved(two.ID, B+":picture")
	saved(one.ID, A+":picture "+B+":picture")

	// A deleted one is no change, but the next result is not made from it.
	if _, err := st.DeleteSource(b.ID); err != nil {
		t.Fatal(err)
	}
	dirty(false)
	saved(two.ID, B+":picture!")
	three := save("hat", true)
	saved(three.ID, "")

	// Restore: what was a file of the user is gone, a copy of a result comes back into its place.
	if _, err := st.DeleteSource(a.ID); err != nil {
		t.Fatal(err)
	}
	rev1, _ := st.Revision(one.ID)
	before, lost, err := st.Restore(rev1, false)
	if err != nil || lost != 2 {
		t.Fatal(lost, err)
	}
	now("")
	before, lost, err = st.Restore(rev1, true)
	if err != nil || lost != 1 {
		t.Fatal(lost, err)
	}
	now(A + ":picture")
	saved(one.ID, A+":picture "+B+":picture!")
	dirty(true)
	if _, lost, err = st.Restore(rev1, true); err != nil || lost != 1 || len(now(A+":picture")) != 1 { // again: no other copy
		t.Error(lost, err)
	}
	if err := st.UndoDraft(before); err != nil {
		t.Fatal(err)
	}
	if len(now("")) != 0 {
		t.Error("the copy is still there")
	}

	// Beside what is in its place now.
	_, _, _ = st.Restore(rev1, true)
	all, _ := st.Sources(p.Part)
	_, _, err = st.ReplaceSource(p.Part, all[0].ID, func(id PartID) (Source, error) {
		return st.AddSource(id, grayPNG(t, 8, 8, 3), "d", 0, Lineage{})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.AddEmpty(p.Part)
	if _, _, err = st.Restore(rev1, true); err != nil {
		t.Fatal(err)
	}
	if all, _ = st.Sources(p.Part); len(all) != 3 || all[0].Used() || !all[1].Used() || all[1].Lineage.Origin.UUID != img.UUID || all[2].Used() {
		t.Errorf("%+v", all)
	}

	// Without the current revision the one before is current, with its marks.
	_, _, _ = st.Revert(p.Part)
	_ = st.SetUse(p.Part, all[1].ID, Use{As: AsPicture})
	four := save("scarf", true)
	if _, err := st.DeleteRevision(four.ID); err != nil {
		t.Fatal(err)
	}
	now("")
	dirty(false)
}

func TestSelectionOfCopies(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreatePromptFor(f.ID, MediaVideo)
	a, _ := st.AddSource(p.Part, grayPNG(t, 8, 8, 1), "a", 0, Lineage{})
	e, _ := st.AddEmpty(p.Part)
	v, _, _ := st.SaveText(p.Part, "waves", "edit", "")
	// The current one follows what fills a place.
	x, err := st.AddSource(p.Part, grayPNG(t, 8, 8, 2), "x", e.ID, Lineage{})
	v, _ = st.Revision(v.ID)
	if err != nil || x.Slot != e.ID || v.Uses[1].UUID != x.UUID {
		t.Errorf("%+v %+v %v", x, v.Uses, err)
	}
	// Unsaved marks stay unsaved in a copy.
	_ = st.SetUse(p.Part, a.ID, Use{})
	np, err := st.CopyPrompt(p.ID)
	if err != nil || !np.Dirty() {
		t.Fatal(np, err)
	}
	if _, _, err := st.Revert(np.Part); err != nil {
		t.Fatal(err)
	}
	if all, _ := st.Sources(np.Part); len(all.Pictures()) != 2 {
		t.Errorf("%+v", all)
	}
	// A fork uses what it takes.
	np, err = st.PromptFromRevision(v, Take{Source: x.ID, Use: Use{As: AsPicture}})
	if err != nil || np.Dirty() {
		t.Error(np, err)
	}
	if v, _ := st.LatestRevision(np.Part); len(v.Uses) != 1 || !v.Known {
		t.Errorf("%+v", v)
	}
	// One that is not known has the marks of now, once something is made of it.
	if _, err := st.DB.Exec(`UPDATE prompt_revisions SET usesjson = ? WHERE id = ?`, sql.NullString{}, v.ID); err != nil {
		t.Fatal(err)
	}
	if p, _ := st.Prompt(p.ID); p.Dirty() {
		t.Error("unknown is no change")
	}
	if v, made, err := st.SaveText(p.Part, "waves", "edit", ""); err != nil || made || !v.Known || len(v.Uses) != 1 {
		t.Errorf("%+v %v %v", v, made, err)
	}
}
