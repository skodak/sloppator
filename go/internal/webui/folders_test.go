package webui

import (
	"database/sql"
	"testing"

	"github.com/skodak/sloppator/go/internal/store"
)

// A folder counts what is new in it alone, for when it is open in the tree, and with all below, for
// when it is folded.
func TestFolderCounts(t *testing.T) {
	f := func(id, parent int64) store.Folder {
		return store.Folder{ID: id, ParentID: sql.NullInt64{Int64: parent, Valid: parent != 0}}
	}
	rows := flattenFolders([]store.Folder{f(1, 0), f(2, 1), f(3, 2), f(4, 0)},
		map[int64]store.FolderCounts{1: {Unseen: 1, Oldest: 9, Prompt: 7}, 3: {Unseen: 5, Oldest: 4, Prompt: 6}}, 0)
	want := []struct {
		id         int64
		own, total int
		kids       bool
	}{{1, 1, 6, true}, {2, 0, 5, true}, {3, 5, 5, false}, {4, 0, 0, false}}
	if len(rows) != len(want) {
		t.Fatalf("%d rows", len(rows))
	}
	for i, w := range want {
		if r := rows[i]; r.ID != w.id || r.Own != w.own || r.Unseen != w.total || r.Kids != w.kids {
			t.Errorf("row %d: %+v, want %+v", i, r, w)
		}
	}
}

// The number of new images beside a folder leads to the oldest of them, folded also to those in the folders inside.
func TestFolderFirstNew(t *testing.T) {
	_, st, c, _ := aiServer(t)
	top, _ := st.CreateFolder(0, "Top")
	sub, _ := st.CreateFolder(top.ID, "Sub")
	add := func(folder int64) store.Image {
		p, _ := st.CreateEmptyPrompt(folder)
		v, _ := st.AddRevision(p.Part, "a possum", "edit", "")
		img := store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "a possum", Request: []byte(`{}`), Size: "16x16"}
		if err := st.AddImage(&img, pngBytes(t)); err != nil {
			t.Fatal(err)
		}
		return img
	}
	link := func(class string, folder int64, img store.Image) string {
		return `<a class="` + class + `" href="/?folder=` + itoa(folder) + `&amp;image=` + itoa(img.ID) + `&amp;prompt=` + itoa(img.PromptID) + `"`
	}
	old, mid, last := add(sub.ID), add(top.ID), add(top.ID)
	must(t, c.get("/col/folders"), 200, link("own", top.ID, mid), link("total", sub.ID, old), link("own", sub.ID, old))
	must(t, c.get("/?folder="+itoa(top.ID)+"&prompt="+itoa(mid.PromptID)+"&image="+itoa(mid.ID)), 200) // seen
	must(t, c.get("/col/folders"), 200, link("own", top.ID, last))
}
