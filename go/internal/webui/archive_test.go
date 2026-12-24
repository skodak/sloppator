package webui

import (
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/store"
)

func TestArchivePages(t *testing.T) {
	s, st := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "Trips")
	p, v, _ := newPrompt(st, f.ID, "a possum chef")
	img := &store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "32x16"}
	if err := st.AddImage(img, pngBytes(t)); err != nil {
		t.Fatal(err)
	}

	// A new one opens; it is an item of the folder.
	must(t, c.act("/archives", url.Values{"folder": {itoa(f.ID)}}), 204)
	arcs, _ := st.Archives(f.ID)
	if len(arcs) != 1 {
		t.Fatalf("archives %v", arcs)
	}
	a := itoa(arcs[0].ID)
	must(t, c.act("/archives/"+a, url.Values{"title": {"Kitchen"}}), 204)
	must(t, c.get("/?folder="+itoa(f.ID)), 200, `data-kind="archive"`, "Kitchen", `0 <span class="w">items<`, "Add archive")
	must(t, c.get("/?folder="+itoa(f.ID)+"&archive="+a), 200, `data-upload="/archives/`+a+`/files" data-multi`, "Nothing here yet")

	// Uploads, one per request; not an image is refused.
	must(t, c.sendFile("/archives/"+a+"/files", "x.txt", []byte("hello")), 400, "not an image")
	must(t, c.sendFile("/archives/"+a+"/files", "pan.png", sized(t, 3000, 1000)), 204)
	must(t, c.sendFile("/archives/"+a+"/files", "pot.png", sized(t, 8, 8)), 204)
	files, _ := st.ArchiveFiles(arcs[0].ID)
	if len(files) != 2 || files[0].Size() != "2048x682" || files[0].Name != "pan.png" {
		t.Fatalf("files %+v", files)
	}
	if !strings.HasPrefix(files[0].File, "archives/"+a+"/") {
		t.Errorf("file %s", files[0].File)
	}

	// Copies of images, from the dialog.
	must(t, c.get("/archive-copy?id="+itoa(img.ID)), 200, "Copy this image to an archive", "<small>Trips / </small>Kitchen", "Copy to new archive")
	rec := c.act("/archive-copy", url.Values{"id": {itoa(img.ID)}, "archive": {a}})
	must(t, rec, 204)
	if h := rec.Header().Get("HX-Trigger"); !strings.Contains(h, "Copied to Kitchen.") {
		t.Errorf("trigger %s", h)
	}
	must(t, c.act("/archive-copy", url.Values{"id": {itoa(img.ID)}, "folder": {itoa(f.ID)}, "title": {"Spare"}}), 204)
	files, _ = st.ArchiveFiles(arcs[0].ID)
	if len(files) != 3 || files[2].SourceImageID.Int64 != img.ID || files[2].UUID == img.UUID {
		t.Fatalf("copy %+v", files)
	}

	// Its page, the files, order, delete and undo.
	page := must(t, c.get("/col/arcstrip?folder="+itoa(f.ID)+"&archive="+a), 200, `data-kind="aimage"`)
	if strings.Count(page, `class="thumb`) != 3 {
		t.Errorf("tiles: %s", page)
	}
	must(t, c.get("/arc/"+files[0].UUID+".thumb"), 200)
	must(t, c.get("/arc/"+files[0].UUID), 200)
	must(t, c.get("/arc/nope"), 404)
	must(t, c.act("/archive-files/"+itoa(files[2].ID)+"/move", url.Values{"index": {"0"}}), 204)
	must(t, c.get("/dlg/archive-file/"+itoa(files[0].ID)+"/delete"), 200, "Delete this picture?", "in the archive Kitchen", `name="file" value="`+itoa(files[0].ID)+`"`)
	must(t, c.get("/col/arcstage?folder="+itoa(f.ID)+"&archive="+a), 200, `hx-get="/dlg/archive-file/`)
	body := must(t, c.act("/archive-files/"+itoa(files[0].ID)+"/delete", nil), 200, "Picture deleted.", "/archive-undo/")
	token := body[strings.Index(body, "/archive-undo/")+len("/archive-undo/"):]
	token = token[:strings.IndexByte(token, '"')]
	must(t, c.get("/undo/"+token+"/0"), 200)
	if n, _ := st.ArchiveFiles(arcs[0].ID); len(n) != 2 {
		t.Fatalf("after delete %d", len(n))
	}
	must(t, c.act("/archive-undo/"+token, nil), 200)
	must(t, c.act("/archive-undo/"+token, nil), 410)
	files, _ = st.ArchiveFiles(arcs[0].ID)
	if len(files) != 3 || files[0].SourceImageID.Int64 != img.ID || files[1].Name != "pan.png" {
		t.Errorf("after undo %+v", files)
	}

	// A delete while the notice shows joins it: one Undo puts both back in their places.
	tokenOf := func(body string) string {
		tok := body[strings.Index(body, "/archive-undo/")+len("/archive-undo/"):]
		return tok[:strings.IndexByte(tok, '"')]
	}
	first := tokenOf(must(t, c.act("/archive-files/"+itoa(files[0].ID)+"/delete", nil), 200, "Picture deleted."))
	body = must(t, c.act("/archive-files/"+itoa(files[2].ID)+"/delete", url.Values{"join": {first}}), 200, "2 pictures deleted.", `data-joinkind="archive"`)
	joined := tokenOf(body)
	must(t, c.get("/undo/"+joined+"/1"), 200)
	must(t, c.act("/archive-undo/"+first, nil), 410)
	must(t, c.act("/archive-undo/"+joined, nil), 200)
	if again, _ := st.ArchiveFiles(arcs[0].ID); len(again) != 3 || again[0].ID != files[0].ID || again[2].ID != files[2].ID {
		t.Errorf("after joined undo %+v", again)
	}

	// Select: many at once.
	two := "file=" + itoa(files[0].ID) + "&file=" + itoa(files[2].ID)
	must(t, c.get("/dlg/archive-files/delete?"+two), 200, "Delete 2 pictures?", "in the archive Kitchen")
	must(t, c.get("/dlg/archive-files/delete"), 404)
	body = must(t, c.act("/archive-files/delete?folder="+itoa(f.ID)+"&archive="+a+"&item="+itoa(files[0].ID), url.Values{"file": {itoa(files[0].ID), itoa(files[2].ID)}}), 200, "2 pictures deleted.", `data-joinkind="archive"`)
	if left, _ := st.ArchiveFiles(arcs[0].ID); len(left) != 1 || left[0].ID != files[1].ID {
		t.Errorf("after deleting two %+v", left)
	}
	must(t, c.act("/archive-undo/"+tokenOf(body), nil), 200)
	if again, _ := st.ArchiveFiles(arcs[0].ID); len(again) != 3 || again[0].ID != files[0].ID || again[2].ID != files[2].ID {
		t.Errorf("after their undo %+v", again)
	}

	// Names: a copy is named after its prompt; any can be renamed, and search finds it.
	if !strings.HasSuffix(files[0].Name, " rev1") {
		t.Errorf("copy named %q", files[0].Name)
	}
	must(t, c.get("/col/arcstrip?folder="+itoa(f.ID)+"&archive="+a), 200, `title="pan.png"`)
	must(t, c.act("/archive-files/"+itoa(files[1].ID)+"/rename", url.Values{"name": {" "}}), 400, "Type a name.")
	must(t, c.act("/archive-files/"+itoa(files[1].ID)+"/rename", url.Values{"name": {"Frying <pan>"}}), 204)
	must(t, c.get("/col/arcstrip?folder="+itoa(f.ID)+"&archive="+a), 200, "Frying &lt;pan&gt;</span>")
	must(t, c.get("/?search=frying"), 200, "Archive items", "item="+itoa(files[1].ID))
	files, _ = st.ArchiveFiles(arcs[0].ID)

	// Last viewed offers it to a new edit, which starts from a copy.
	e, _ := st.CreateEditPrompt(f.ID)
	must(t, c.get("/?folder="+itoa(f.ID)+"&prompt="+itoa(e.ID)), 200, `{"file":"`+itoa(files[1].ID)+`"}`, "/arc/"+files[1].UUID+".thumb")
	must(t, c.act("/prompts/"+itoa(e.ID)+"/start", url.Values{"file": {itoa(files[1].ID)}}), 204)
	if base, err := st.BaseImage(e); err != nil || base.Origin != "start" || base.Size != "2048x682" {
		t.Errorf("start image %+v %v", base, err)
	}
	if rev, err := st.Revisions(e.ID); err != nil || len(rev) != 1 || rev[0].Note != "Frying <pan>" {
		t.Errorf("start %+v %v", rev, err)
	}

	// ✎ on its page makes a new edit of it, last in the folder chosen.
	must(t, c.get("/col/arcstage?folder="+itoa(f.ID)+"&archive="+a+"&item="+itoa(files[1].ID)), 200, "/archive-files/"+itoa(files[1].ID)+"/edit")
	before, _ := st.Prompts(arcs[0].FolderID)
	must(t, c.get("/archive-files/"+itoa(files[1].ID)+"/edit"), 200, "In which folder?", files[1].UUID)
	must(t, c.act("/archive-files/"+itoa(files[1].ID)+"/edit", url.Values{"folder": {itoa(f.ID)}}), 204)
	after, _ := st.Prompts(arcs[0].FolderID)
	if len(after) != len(before)+1 || !after[len(after)-1].Edits() || after[len(after)-1].Images != 1 {
		t.Errorf("edit of an archive item %+v", after)
	}
	must(t, c.act("/archive-files/999999/edit", nil), 404)

	// Deleting the prompt keeps the copies; deleting the archive asks first.
	must(t, c.act("/prompts/"+itoa(p.ID)+"/delete", nil), 204)
	if n, _ := st.ArchiveFiles(arcs[0].ID); len(n) != 3 {
		t.Errorf("copies gone with the prompt: %d", len(n))
	}
	must(t, c.get("/dlg/archive/"+a+"/delete"), 200, "Delete archive Kitchen?", "its 3 items")
	must(t, c.get("/dlg/folder/"+itoa(f.ID)+"/delete"), 200, "2 archives with 4 pictures")
	must(t, c.act("/archives/"+a+"/delete", nil), 204)
	if _, err := st.Archive(arcs[0].ID); err != store.ErrNotFound {
		t.Errorf("still there: %v", err)
	}
}

// The stage of an archive, its details, copies to another archive, and what is shown after a delete.
func TestArchiveStage(t *testing.T) {
	s, st := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "Trips")
	p, v, _ := newPrompt(st, f.ID, "a possum chef")
	img := &store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "32x16"}
	if err := st.AddImage(img, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	arc, _ := st.CreateArchive(f.ID, "Kitchen")
	other, _ := st.CreateArchive(f.ID, "Shed")
	var ids []int64
	for _, name := range []string{"one", "two", "three"} {
		a, err := st.AddArchiveFile(arc.ID, pngBytes(t), name, 0)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, a.ID)
	}
	cp, err := st.CopyToArchive(arc.ID, *img)
	if err != nil {
		t.Fatal(err)
	}
	q := "folder=" + itoa(f.ID) + "&archive=" + itoa(arc.ID)
	item := func(id int64) string { return q + "&item=" + itoa(id) }

	// The first one is shown, unless another is chosen; one that is gone, or of another archive, is not.
	must(t, c.get("/?"+q), 200, `id="itemname-`+itoa(ids[0]), `class="thumb on" id="arc-`+itoa(ids[0]), "data-infostage", "zoombar")
	must(t, c.get("/col/arcstage?"+item(ids[1])), 200, `id="itemname-`+itoa(ids[1]))
	must(t, c.get("/col/arcstage?"+item(999)), 200, `id="itemname-`+itoa(ids[0]))
	must(t, c.get("/col/arcstage?folder="+itoa(f.ID)+"&archive="+itoa(other.ID)+"&item="+itoa(ids[0])), 200, "Nothing here yet")

	must(t, c.get("/archive-files/"+itoa(ids[0])+"/info"), 200, "<dt>Name</dt><dd>one</dd>", "<dt>Size</dt>", "archives/"+itoa(arc.ID)+"/")
	must(t, c.get("/archive-files/"+itoa(cp.ID)+"/info?with="+itoa(ids[0])), 200, "Copy of", "/img/"+img.UUID+".thumb", `data-toimage="`+itoa(img.ID)+`"`)
	must(t, c.get("/archive-files/999/info"), 404)

	// To another archive, which gets files of its own; the archive they are in is not offered.
	panel := must(t, c.get("/archive-copy?"+item(cp.ID)+"&file="+itoa(cp.ID)), 200, "Copy this image to an archive", `name="file" value="`+itoa(cp.ID)+`"`, "/arc/"+cp.UUID+".thumb", "Shed")
	if strings.Contains(panel, `name="archive" value="`+itoa(arc.ID)+`"`) {
		t.Error("offers its own archive")
	}
	must(t, c.act("/archive-copy", url.Values{"file": {itoa(cp.ID), itoa(ids[1])}, "archive": {itoa(other.ID)}}), 204)
	got, _ := st.ArchiveFiles(other.ID)
	if len(got) != 2 || got[0].Name != cp.Name || got[0].UUID == cp.UUID || got[0].SourceImageID.Int64 != img.ID || got[1].Name != "two" || !strings.HasPrefix(got[1].File, "archives/"+itoa(other.ID)+"/") {
		t.Errorf("%+v", got)
	}

	// The star picks the tile, one at a time; Undo brings it back, unless another one has it.
	tile := func(want int64) {
		t.Helper()
		w, _ := st.ArchiveFile(want)
		arcs, _ := st.Archives(f.ID)
		if arcs[0].Cover != w.UUID {
			t.Errorf("tile %s, want that of %d", arcs[0].Cover, want)
		}
	}
	star := func(id int64, on string) {
		t.Helper()
		must(t, c.act("/archive-files/"+itoa(id)+"/favorite", url.Values{"on": {on}}), 204)
	}
	tile(ids[0])
	star(ids[2], "1")
	star(ids[1], "1")
	tile(ids[1])
	if body := must(t, c.get("/col/arcstrip?"+q), 200); strings.Count(body, "★") != 1 {
		t.Error("not one star")
	}
	must(t, c.get("/col/arcstage?"+item(ids[1])), 200, `class="fav" aria-pressed="true"`)
	for _, other := range []bool{false, true} {
		gone, err := st.DeleteArchiveFile(ids[1])
		if err != nil {
			t.Fatal(err)
		}
		tile(ids[0])
		want := ids[1]
		if other {
			star(ids[2], "1")
			want = ids[2]
		}
		if err := st.UndoArchiveFile(gone); err != nil {
			t.Fatal(err)
		}
		tile(want)
	}
	star(ids[2], "0")
	tile(ids[0])

	// After a delete the next one is shown, after the last one the one before; another one shown stays.
	must(t, c.get("/dlg/archive-file/"+itoa(ids[1])+"/delete?"+item(ids[1])), 200, "delete?archive="+itoa(arc.ID), "item="+itoa(ids[1]))
	for _, x := range []struct{ del, shown, then int64 }{{ids[1], ids[1], ids[2]}, {cp.ID, cp.ID, ids[2]}, {ids[0], ids[2], 0}, {ids[2], ids[2], -1}} {
		rec := c.act("/archive-files/"+itoa(x.del)+"/delete?"+item(x.shown), nil)
		must(t, rec, 200)
		to := rec.Header().Get("HX-Replace-Url")
		switch {
		case x.then == 0 && to != "", x.then > 0 && !strings.Contains(to, "item="+itoa(x.then)), x.then < 0 && (to == "" || strings.Contains(to, "item=")):
			t.Errorf("after %d: %q", x.del, to)
		}
	}
}
