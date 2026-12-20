package store

import (
	"errors"
	"strings"
	"testing"
)

// order lists a folder's items as the column shows them: p1 c2 …
func order(t *testing.T, st *Store, folder int64) string {
	t.Helper()
	items, err := folderItems(st.DB, folder, item{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range items {
		out = append(out, it.table[:1]+itoa(it.id))
	}
	return strings.Join(out, " ")
}

func TestCollectionsBesidePrompts(t *testing.T) {
	st := openTest(t)
	f, _ := st.MakeFolderPath("F")
	g, _ := st.MakeFolderPath("G")
	st.CreatePrompt(f.ID, "one", "edit")
	c1, err := st.CreateCollection(f.ID, "  Story ")
	if err != nil || c1.Title != "Story" {
		t.Fatalf("%+v %v", c1, err)
	}
	st.CreateEmptyPrompt(f.ID)
	st.CreatePrompt(f.ID, "three", "edit")
	want := func(when string, folder int64, s string) {
		t.Helper()
		if got := order(t, st, folder); got != s {
			t.Errorf("%s: %s, want %s", when, got, s)
		}
	}
	want("appended", f.ID, "p1 c1 p2 p3")
	st.MoveCollection(c1.ID, f.ID, 3)
	want("collection last", f.ID, "p1 p2 p3 c1")
	st.MovePrompt(3, f.ID, 0)
	want("prompt first", f.ID, "p3 p1 p2 c1")
	st.MoveCollection(c1.ID, f.ID, 1)
	st.CopyPrompt(3)
	want("copy beside its original", f.ID, "p3 p4 c1 p1 p2")
	st.MoveCollection(c1.ID, g.ID, 99)
	want("left", f.ID, "p3 p4 p1 p2")
	want("arrived", g.ID, "c1")
	if err := st.MoveCollection(c1.ID, 99, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("into no folder: %v", err)
	}
	if _, err := st.CreateCollection(99, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("in no folder: %v", err)
	}
}

func TestCollectionImages(t *testing.T) {
	st := openTest(t)
	f, _ := st.MakeFolderPath("F")
	g, _ := st.MakeFolderPath("G")
	p, v, _ := st.CreatePrompt(f.ID, "one", "edit")
	c, _ := st.CreateCollection(g.ID, "Story")
	var ids []int64
	byID := map[int64]string{}
	for range 4 {
		img := addTestImage(t, st, p, v)
		ids = append(ids, img.ID)
		byID[img.ID] = img.UUID
	}
	check := func(when, want string, cover int64) {
		t.Helper()
		imgs, err := st.CollectionImages(c.ID)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, i := range imgs {
			s := itoa(i.ID)
			if i.Cover {
				s += "*"
			}
			got = append(got, s)
			if i.Ver != 1 || i.FolderID != f.ID || i.UUID != byID[i.ID] {
				t.Errorf("%s: %+v", when, i)
			}
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%s: %q, want %q", when, s, want)
		}
		list, _ := st.Collections(g.ID)
		if len(list) != 1 || list[0].Images != len(imgs) || list[0].Cover != byID[cover] {
			t.Errorf("%s: listed as %+v", when, list)
		}
	}
	check("empty", "", 0)
	before, _ := st.Stamp()
	if n, err := st.AddToCollection(c.ID, []int64{3, 1, 3, 99}); n != 2 || err != nil {
		t.Fatalf("added %d %v", n, err)
	}
	if after, _ := st.Stamp(); after == before {
		t.Error("adding does not change the stamp")
	}
	if n, _ := st.AddToCollection(c.ID, []int64{1, 2, 4}); n != 2 {
		t.Errorf("added %d more", n)
	}
	check("in the order given", "3 1 2 4", 3)
	st.MoveInCollection(c.ID, 4, 1)
	check("moved", "3 4 1 2", 3)
	st.SetCover(c.ID, 1, true)
	st.SetCover(c.ID, 4, true)
	check("one front page", "3 4* 1 2", 4)

	at, err := st.RemoveFromCollection(c.ID, 4)
	if err != nil {
		t.Fatal(err)
	}
	check("removed: the first again", "3 1 2", 3)
	if err := st.PutBack(4, at); err != nil {
		t.Fatal(err)
	}
	check("put back", "3 4* 1 2", 4)

	// A deleted image leaves; Undo brings it back to its place.
	d, err := st.DeleteImage(4)
	if err != nil {
		t.Fatal(err)
	}
	check("image deleted", "3 1 2", 3)
	st.SetCover(c.ID, 2, true)
	if err := st.UndoDelete(d); err != nil {
		t.Fatal(err)
	}
	check("undone, with a newer front page", "3 4 1 2*", 2)
	st.SetCover(c.ID, 2, false)
	check("no pick", "3 4 1 2", 3)

	for name, err := range map[string]error{
		"move":   st.MoveInCollection(c.ID, 99, 0),
		"cover":  st.SetCover(c.ID, 99, true),
		"rename": st.RenameCollection(99, "x"),
		"delete": st.DeleteCollection(99),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s of nothing: %v", name, err)
		}
	}

	if n, _ := st.InCollections(ByPrompt, p.ID); n != 4 {
		t.Errorf("%d of the prompt's images in collections", n)
	}
	if n, _ := st.InCollections(ByVersion, v.ID); n != 4 {
		t.Errorf("%d of the version's images in collections", n)
	}
	own, _ := st.CreateCollection(f.ID, "")
	st.AddToCollection(own.ID, ids)
	if k, _ := st.FolderContents(f.ID); k.Collections != 1 || k.Placed != 4 {
		t.Errorf("folder with the images: %+v", k)
	}
	if k, _ := st.FolderContents(g.ID); k.Collections != 1 || k.Placed != 0 || k.Images != 0 {
		t.Errorf("folder with the story: %+v", k)
	}

	// Deleting a collection, also with its folder, keeps the images.
	if err := st.DeleteCollection(own.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteFolder(g.ID); err != nil {
		t.Fatal(err)
	}
	if imgs, _ := st.Images(p.ID); len(imgs) != 4 {
		t.Errorf("%d images left", len(imgs))
	}
	if n := scan[int](t, st.DB, `SELECT (SELECT count(*) FROM collections) + (SELECT count(*) FROM collection_images)
		+ (SELECT count(*) FROM search WHERE kind = 'collection')`); n != 0 {
		t.Errorf("%d rows left behind", n)
	}
}
