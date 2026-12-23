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
	must(t, c.get("/?folder="+itoa(f.ID)), 200, `data-kind="archive"`, "Kitchen", "0 items", "Add archive")
	must(t, c.get("/?folder="+itoa(f.ID)+"&archive="+a), 200, `data-upload="/archives/`+a+`/files" data-multi`, "No pictures yet")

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
	page := must(t, c.get("/col/archive?folder="+itoa(f.ID)+"&archive="+a), 200, `data-kind="aimage"`, "copy of image #"+itoa(img.ID))
	if strings.Count(page, `class="ctile"`) != 3 {
		t.Errorf("tiles: %s", page)
	}
	must(t, c.get("/arc/"+files[0].UUID+".thumb"), 200)
	must(t, c.get("/arc/"+files[0].UUID), 200)
	must(t, c.get("/arc/nope"), 404)
	must(t, c.act("/archive-files/"+itoa(files[2].ID)+"/move", url.Values{"index": {"0"}}), 204)
	must(t, c.get("/dlg/archive-file/"+itoa(files[0].ID)+"/delete"), 200, "Delete this picture?", "in the archive Kitchen", "/archive-files/"+itoa(files[0].ID)+"/delete")
	must(t, c.get("/col/archive?folder="+itoa(f.ID)+"&archive="+a), 200, `hx-get="/dlg/archive-file/`)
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

	// Names: a copy is named after its prompt; any can be renamed, and search finds it.
	if !strings.HasSuffix(files[0].Name, " rev1") {
		t.Errorf("copy named %q", files[0].Name)
	}
	must(t, c.get("/col/archive?folder="+itoa(f.ID)+"&archive="+a), 200, `data-name="pan.png"`)
	must(t, c.act("/archive-files/"+itoa(files[1].ID)+"/rename", url.Values{"name": {" "}}), 400, "Type a name.")
	must(t, c.act("/archive-files/"+itoa(files[1].ID)+"/rename", url.Values{"name": {"Frying <pan>"}}), 204)
	must(t, c.get("/col/archive?folder="+itoa(f.ID)+"&archive="+a), 200, "Frying &lt;pan&gt;</button>")
	must(t, c.get("/?search=frying"), 200, "Archive items", "#arc-"+itoa(files[1].ID))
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
	must(t, c.get("/col/archive?folder="+itoa(f.ID)+"&archive="+a), 200, "/archive-files/"+itoa(files[1].ID)+"/edit")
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
	must(t, c.get("/dlg/archive/"+a+"/delete"), 200, "Delete archive Kitchen?", "its 3 pictures")
	must(t, c.get("/dlg/folder/"+itoa(f.ID)+"/delete"), 200, "2 archives with 4 pictures")
	must(t, c.act("/archives/"+a+"/delete", nil), 204)
	if _, err := st.Archive(arcs[0].ID); err != store.ErrNotFound {
		t.Errorf("still there: %v", err)
	}
}
