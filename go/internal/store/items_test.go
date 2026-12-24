package store

import (
	"os"
	"path/filepath"
	"testing"
)

// Deleting some items of a folder takes all that is theirs, files and search rows, and nothing else.
func TestDeleteItems(t *testing.T) {
	st := openTest(t)
	there := func(file string) bool {
		_, err := os.Stat(filepath.Join(st.Dir, filepath.FromSlash(file)))
		return err == nil
	}
	f, _ := st.CreateFolder(0, "f")
	p1, v1, _ := newPrompt(st, f.ID, "possum one")
	p2, v2, _ := newPrompt(st, f.ID, "possum two")
	p3, v3, _ := newPrompt(st, f.ID, "possum three")
	i1, i2, i3 := addTestImage(t, st, p1, v1), addTestImage(t, st, p2, v2), addTestImage(t, st, p3, v3)
	gone, _ := st.CreateCollection(f.ID, "gone")
	stays, _ := st.CreateCollection(f.ID, "stays")
	st.AddToCollection(gone.ID, []int64{i1.ID, i3.ID})
	st.AddToCollection(stays.ID, []int64{i2.ID, i3.ID})
	arc, _ := st.CreateArchive(f.ID, "arc")

	it := Items{Prompts: []int64{p1.ID, p2.ID, 999}, Collections: []int64{gone.ID}, Archives: []int64{arc.ID}}
	c, err := st.ItemsContents(it)
	if err != nil || c != (Contents{Prompts: 2, Images: 2, Collections: 1, Archives: 1, Placed: 1}) {
		t.Errorf("contents %+v %v", c, err)
	}
	// Only prompts: the lists left out must not count as anything.
	if c, err := st.ItemsContents(Items{Prompts: []int64{p3.ID}}); err != nil || c != (Contents{Prompts: 1, Images: 1, Placed: 1}) {
		t.Errorf("contents of one %+v %v", c, err)
	}
	if err := st.DeleteItems(it); err != nil {
		t.Fatal(err)
	}
	if there(i1.File) || there(i2.File) || !there(i3.File) {
		t.Error("wrong files left")
	}
	if ps, _ := st.Prompts(f.ID); len(ps) != 1 || ps[0].ID != p3.ID {
		t.Errorf("prompts %+v", ps)
	}
	if cs, _ := st.Collections(f.ID); len(cs) != 1 || cs[0].ID != stays.ID || cs[0].Images != 1 {
		t.Errorf("collections %+v", cs)
	}
	if as, _ := st.Archives(f.ID); len(as) != 0 {
		t.Errorf("archives %+v", as)
	}
	if n := scan[int](t, st.DB, `SELECT count(*) FROM search WHERE kind = 'revision' AND ref_id NOT IN (SELECT id FROM prompt_revisions)
		OR kind = 'title' AND ref_id NOT IN (SELECT id FROM prompts) OR kind = 'drip' AND ref_id NOT IN (SELECT id FROM drips)
		OR kind = 'collection' AND ref_id NOT IN (SELECT id FROM collections) OR kind = 'archive' AND ref_id NOT IN (SELECT id FROM archives)`); n != 0 {
		t.Errorf("%d search rows left behind", n)
	}
	r, err := Examine(st.Dir, func(string) bool { return true })
	if err != nil || len(r.Problems) != 0 {
		t.Errorf("doctor: %+v %v", r, err)
	}
	// All or none: a folder that is not there leaves everything where it was.
	if err := st.MoveItems(Items{Prompts: []int64{p3.ID}, Collections: []int64{stays.ID}}, 999); err != ErrNotFound {
		t.Errorf("moved to nowhere: %v", err)
	}
	if err := st.DeleteItems(Items{}); err != nil {
		t.Error(err)
	}
	if ps, _ := st.Prompts(f.ID); len(ps) != 1 {
		t.Error("deleting nothing deleted something")
	}
}
