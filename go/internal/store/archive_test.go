package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func archiveOrder(t *testing.T, st *Store, id int64) []int64 {
	t.Helper()
	fs, err := st.ArchiveFiles(id)
	if err != nil {
		t.Fatal(err)
	}
	var out []int64
	for _, f := range fs {
		out = append(out, f.ID)
	}
	return out
}

func exists(st *Store, file string) bool {
	_, err := os.Stat(filepath.Join(st.Dir, filepath.FromSlash(file)))
	return err == nil
}

func TestArchive(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, v, _ := st.CreatePrompt(f.ID, "one", "edit")
	c, _ := st.CreateCollection(f.ID, "story")
	a, err := st.CreateArchive(f.ID, " Photos ")
	if err != nil || a.Title != "Photos" || a.Position != 2 {
		t.Fatalf("%+v %v", a, err)
	}
	// One row of positions with prompts and collections.
	items, _ := folderItems(st.DB, f.ID, item{})
	if len(items) != 3 || items[0] != (item{"prompts", p.ID}) || items[1] != (item{"collections", c.ID}) || items[2] != (item{"archives", a.ID}) {
		t.Errorf("items %+v", items)
	}
	if err := st.MoveArchive(a.ID, f.ID, 0); err != nil {
		t.Fatal(err)
	}
	if items, _ := folderItems(st.DB, f.ID, item{}); items[0] != (item{"archives", a.ID}) {
		t.Errorf("moved %+v", items)
	}

	// An upload and a copy: files of their own, without metadata.
	up, err := st.AddArchiveFile(a.ID, testPNG(t, 30, 20), "holiday.png", 0)
	if err != nil || up.Size() != "30x20" || up.Name != "holiday.png" || up.SourceImageID.Valid || !strings.HasPrefix(up.File, "archive/") {
		t.Fatalf("%+v %v", up, err)
	}
	img := addTestImage(t, st, p, v)
	cp, err := st.AddArchiveFile(a.ID, testPNG(t, 8, 8), "", img.ID)
	if err != nil || cp.SourceImageID.Int64 != img.ID || cp.UUID == img.UUID {
		t.Fatalf("%+v %v", cp, err)
	}
	if !exists(st, cp.File) || !exists(st, ThumbFile(cp.File)) {
		t.Error("files not written")
	}
	if _, err := st.AddArchiveFile(a.ID, []byte("not a png"), "x", 0); err == nil {
		t.Error("not a PNG taken")
	}
	if got := archiveOrder(t, st, a.ID); len(got) != 2 || got[0] != up.ID {
		t.Errorf("order %v", got)
	}
	if err := st.MoveArchiveFile(cp.ID, 0); err != nil {
		t.Fatal(err)
	}
	if got := archiveOrder(t, st, a.ID); got[0] != cp.ID {
		t.Errorf("moved %v", got)
	}
	list, _ := st.Archives(f.ID)
	if len(list) != 1 || list[0].Files != 2 || list[0].Cover != cp.UUID {
		t.Errorf("summary %+v", list)
	}

	// Deleting the prompt keeps the copy; its source is forgotten.
	if err := st.DeletePrompt(p.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := st.ArchiveFile(cp.ID); err != nil || got.SourceImageID.Valid || !exists(st, got.File) {
		t.Errorf("copy after the prompt went: %+v %v", got, err)
	}

	// Delete a file, and Undo puts it back in its place.
	d, err := st.DeleteArchiveFile(cp.ID)
	if err != nil || exists(st, cp.File) {
		t.Fatalf("%v", err)
	}
	if err := st.UndoArchiveFile(d); err != nil {
		t.Fatal(err)
	}
	if got := archiveOrder(t, st, a.ID); len(got) != 2 || got[0] != cp.ID || !exists(st, cp.File) {
		t.Errorf("after undo %v", got)
	}

	// Last viewed mixes images and archive files.
	p2, v2, _ := st.CreatePrompt(f.ID, "two", "edit")
	img2 := addTestImage(t, st, p2, v2)
	st.MarkViewed(img2.ID)
	st.MarkArchiveViewed(up.ID)
	pics, err := st.LastViewedPictures(10)
	if err != nil || len(pics) != 3 || !pics[0].Archive || pics[0].ID != up.ID || pics[1].Archive || pics[1].ID != img2.ID {
		t.Errorf("last viewed %+v %v", pics, err)
	}

	// The doctor knows archive files.
	r, err := Examine(st.Dir, func(string) bool { return true })
	if err != nil || len(r.Problems) != 0 {
		t.Errorf("doctor: %+v %v", r, err)
	}

	// Deleting the folder takes the archive and its files.
	cnt, _ := st.FolderContents(f.ID)
	if cnt.Archives != 1 || cnt.ArchiveFiles != 2 {
		t.Errorf("contents %+v", cnt)
	}
	if err := st.DeleteFolder(f.ID); err != nil {
		t.Fatal(err)
	}
	if exists(st, up.File) || exists(st, cp.File) {
		t.Error("files left")
	}
	if _, err := st.Archive(a.ID); err != ErrNotFound {
		t.Errorf("archive left: %v", err)
	}
}

func TestDeleteArchive(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	a, _ := st.CreateArchive(f.ID, "")
	up, _ := st.AddArchiveFile(a.ID, testPNG(t, 4, 4), "", 0)
	if err := st.DeleteArchive(a.ID); err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("archive/%d/%s.png", a.ID, up.UUID); up.File != want {
		t.Errorf("file %s, want %s", up.File, want)
	}
	if exists(st, up.File) || exists(st, fmt.Sprintf("archive/%d", a.ID)) {
		t.Error("file or its folder left")
	}
	if _, err := st.ArchiveFile(up.ID); err != ErrNotFound {
		t.Errorf("row left: %v", err)
	}
}

// Names of items: a copy is named after its prompt and revision, the same in Go and in
// the upgrade to 12; any can be renamed, and search finds them until deleted.
func TestArchiveFileNames(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	a, _ := st.CreateArchive(f.ID, "Bikes")
	long := "A red motorbike on a wet mountain road at dusk, rain\nmore"
	for _, c := range []struct{ title, text, want string }{
		{"Hero", "x", "Hero rev1"},
		{"", "A raccoon chef\nin a kitchen", "A raccoon chef rev1"},
		{"", long, "A red motorbike on a wet mountain road a… rev1"},
	} {
		p, v, _ := st.CreatePrompt(f.ID, c.text, "edit")
		if c.title != "" {
			st.UpdatePrompt(p.ID, c.title)
		}
		img := addTestImage(t, st, p, v)
		got, err := st.ImageLabel(img.ID)
		if err != nil || got != c.want {
			t.Errorf("ImageLabel = %q %v, want %q", got, err, c.want)
		}
		// The upgrade's SQL names an unnamed copy the same.
		cp, err := st.AddArchiveFile(a.ID, testPNG(t, 8, 8), "", img.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB.Exec(upgrades[12-firstVersion-1]); err != nil {
			t.Fatal(err)
		}
		if again, _ := st.ArchiveFile(cp.ID); again.Name != c.want {
			t.Errorf("upgrade named it %q, want %q", again.Name, c.want)
		}
		st.DB.Exec(`DELETE FROM search WHERE kind = 'archivefile'`) // the step indexes all again
	}

	up, _ := st.AddArchiveFile(a.ID, testPNG(t, 8, 8), "kawasaki.png", 0)
	found := func(q string) int {
		t.Helper()
		res, err := st.Search(q, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(res.ArchiveFiles)
	}
	if found("kawasaki") != 1 {
		t.Error("an upload's name is not found")
	}
	if err := st.RenameArchiveFile(up.ID, "  "); err == nil {
		t.Error("renamed to nothing")
	}
	if err := st.RenameArchiveFile(up.ID, " Green ninja "); err != nil {
		t.Fatal(err)
	}
	if found("kawasaki") != 0 || found("ninja") != 1 {
		t.Error("search does not follow the rename")
	}
	if res, _ := st.Search("ninja", 10); res.ArchiveFiles[0].Path != "f/Bikes" || res.ArchiveFiles[0].ArchiveID != a.ID || res.ArchiveFiles[0].Title != "Green ninja" {
		t.Errorf("hit %+v", res.ArchiveFiles[0])
	}
	d, err := st.DeleteArchiveFile(up.ID)
	if err != nil {
		t.Fatal(err)
	}
	if found("ninja") != 0 {
		t.Error("found after delete")
	}
	if err := st.UndoArchiveFile(d); err != nil {
		t.Fatal(err)
	}
	if found("ninja") != 1 {
		t.Error("not found after undo")
	}
	if err := st.DeleteFolder(f.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	st.DB.QueryRow(`SELECT count(*) FROM search WHERE kind = 'archivefile'`).Scan(&n)
	if n != 0 {
		t.Errorf("%d names left in the index", n)
	}
}
