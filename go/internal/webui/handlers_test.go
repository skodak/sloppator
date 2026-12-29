package webui

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

// act posts like htmx does: CSRF header, same origin.
func (c *client) act(path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	req.Header.Set("X-CSRF-Token", c.cookies[csrfCookie])
	req.Header.Set("Origin", "https://"+c.host)
	return c.do(req)
}

func must(t *testing.T, rec *httptest.ResponseRecorder, code int, contains ...string) string {
	t.Helper()
	body := rec.Body.String()
	if rec.Code != code {
		t.Fatalf("status %d, want %d: %s", rec.Code, code, body)
	}
	for _, s := range contains { // messages over the page are in the header
		if !strings.Contains(body, s) && !strings.Contains(rec.Header().Get("HX-Trigger"), s) {
			t.Fatalf("response lacks %q:\n%s", s, body)
		}
	}
	return body
}

func pngBytes(t *testing.T) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestBrowseAndEdit(t *testing.T) {
	s, st := newTestServer(t)
	s.cfg().Presets = map[string]config.Preset{"default": {}, "fast": {}}
	c := newClient(t, s.Handler())
	c.login(t)

	// Folders: the field, create (a bad name gives a message), nested create.
	must(t, c.get("/?tree"), 200, `id="newfolder"`)
	must(t, c.act("/folders", url.Values{"name": {"bad/name"}, "parent": {"0"}}), 200, "no slash")
	rec := c.act("/folders", url.Values{"name": {"Comic"}, "parent": {"0"}})
	if rec.Code != 204 || !strings.Contains(rec.Header().Get("HX-Trigger"), "mig:newfolder") {
		t.Fatalf("create folder: %d %v", rec.Code, rec.Header())
	}
	folder := func(name string) store.Folder {
		fs, _ := st.AllFolders()
		i := slices.IndexFunc(fs, func(f store.Folder) bool { return f.Name == name })
		if i < 0 {
			t.Fatalf("no folder %q", name)
		}
		return fs[i]
	}
	comic := folder("Comic")
	must(t, c.act("/folders", url.Values{"name": {"ch1"}, "parent": {itoa(comic.ID)}}), 204)
	ch1 := folder("ch1")
	must(t, c.get("/?tree"), 200, `data-addfolder="`+itoa(ch1.ID)+`"`)
	// Rename + preset, in the side panel.
	set := "/folders/" + itoa(ch1.ID) + "/settings"
	must(t, c.get(set), 200, "Settings of folder ch1", `value="" checked`, "The default one (default)")
	must(t, c.act("/folders", url.Values{"id": {itoa(comic.ID)}, "name": {"Comic"}, "preset_image": {"fast"}}), 204)
	must(t, c.get(set), 200, "Same as folder Comic (fast)")
	must(t, c.act("/folders", url.Values{"id": {itoa(comic.ID)}, "name": {"Comic"}, "preset_image": {""}}), 204)
	must(t, c.act("/folders", url.Values{"id": {itoa(ch1.ID)}, "name": {"a/b"}, "preset_image": {"fast"}}), 200, "of folder ch1", `value="a/b"`, "no slash", `value="fast" checked`)
	must(t, c.get("/folders/999/settings"), 404)
	must(t, c.act("/folders", url.Values{"id": {itoa(ch1.ID)}, "name": {"Ch1"}, "preset_image": {"fast"}}), 204)
	if f, _ := st.Folder(ch1.ID); f.Name != "Ch1" || f.Presets["image"] != "fast" {
		t.Errorf("folder update: %+v", f)
	}

	// Prompt: new, draft, save twice, title/preset/needs-work.
	rec = c.act("/prompts", url.Values{"folder": {itoa(ch1.ID)}})
	if rec.Code != 204 {
		t.Fatalf("new prompt: %d %s", rec.Code, rec.Body)
	}
	ps, _ := st.Prompts(ch1.ID)
	pid := itoa(ps[0].ID)
	q := "?folder=" + itoa(ch1.ID) + "&prompt=" + pid
	body := must(t, c.get("/"+q), 200, "No text yet", `id="editor-`+partOf(pid)+`"`, "fast (inherited)")
	if !strings.Contains(body, "<textarea") || !strings.Contains(body, "\n</textarea>") {
		t.Error("textarea must start with a newline")
	}
	must(t, c.act("/parts/"+partOf(pid)+"/draft"+q, url.Values{"text": {"\nA cat\r\n on a roof"}}), 200, "Unsaved changes")
	must(t, c.act("/parts/"+partOf(pid)+"/save"+q, url.Values{"text": {"\nA cat\r\n on a roof"}}), 200, "rev1 saved")
	if v, _ := st.LatestRevision(ps[0].Part); v.Text != "\nA cat\n on a roof" {
		t.Errorf("stored %q", v.Text)
	}
	must(t, c.act("/parts/"+partOf(pid)+"/save"+q, url.Values{"text": {"\nA black cat\n on a roof"}}), 200, "rev2 saved")
	body = must(t, c.get("/"+q), 200, "\n\nA black cat\n on a roof</textarea>", ">rev2<", ">rev1<", `2 <span class="w">revisions</span>`)
	_ = body
	must(t, c.act("/prompts/"+pid+q, url.Values{"title": {" Cat "}}), 200, `value="Cat"`)
	must(t, c.act("/prompts/"+pid+"/preset"+q, url.Values{"preset": {"default"}}), 200, `id="runcfg"`, `value="default" selected`)
	if rec := c.act("/prompts/"+pid+"/preset"+q, url.Values{"preset": {"nope"}}); rec.Code != 400 {
		t.Errorf("unknown preset: %d", rec.Code)
	}

	// The page of a revision: an old one begins with its changes up to the current
	// one, the current one with its text. Nothing of that is remembered.
	v1, _ := st.Revisions(ps[0].Part)
	v1id, v2id := itoa(v1[1].ID), itoa(v1[0].ID)
	old, raw := "/col/diff"+q+"&diff="+v1id, "\nA cat\n on a roof</div>"
	must(t, c.get(old), 200, "<h2>rev1</h2>", "selected>rev2 (current)", "<ins>black </ins>", `value="changes" checked`, "data-copytext", `<div class="copytext" hidden>`+raw)
	must(t, c.get(old+"&view=changes&spaces=1"), 200, `<span class="ws">·</span>`)
	rec = c.get(old + "&view=raw")
	if body := must(t, rec, 200, `data-view="raw">`+raw, `value="raw" checked`); strings.Contains(body, "<ins>") {
		t.Error("changes in the raw text")
	}
	if ck := rec.Result().Cookies(); len(ck) != 0 {
		t.Errorf("cookies: %v", ck)
	}
	must(t, c.get("/"+q+"&view=raw&diff="+v1id), 200, `value="raw" checked`)
	must(t, c.get(old+"&view=read"), 200, "<p>A cat<br> on a roof</p>")
	must(t, c.get("/col/diff"+q+"&diff="+v2id), 200, "rev2 <small>current</small>", `value="read" checked`, "<p>A black cat<br>")
	must(t, c.get("/col/diff"+q+"&diff="+v2id+"&view=changes"), 200, "since <select", "<ins>black </ins>")

	// Images: listed new once, then seen; favorite; delete + undo; files.
	vs, _ := st.Revisions(ps[0].Part)
	img := &store.Image{PromptID: ps[0].ID, RevisionID: vs[0].ID, Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "16x16", Seed: 77}
	if err := st.AddImage(img, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	img2 := &store.Image{PromptID: ps[0].ID, RevisionID: vs[0].ID, Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "16x16", Seed: 78}
	if err := st.AddImage(img2, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	// The prompt opens at its oldest new image.
	must(t, c.get("/col/prompts?folder="+itoa(ch1.ID)), 200, `title="New images"><span class="splash"><svg`, "<b>2</b>", "2 img", "/img/"+img2.UUID+".thumb",
		"&amp;prompt="+itoa(ps[0].ID)+"&amp;image="+itoa(img.ID)+`"`)
	// The page shows the newest image: only that one is seen.
	if body := c.get("/" + q).Body.String(); strings.Count(body, `class="slopdrip"`) != 2 || strings.Count(body, `data-new="`) != 1 || !strings.Contains(body, "seed 78") {
		t.Errorf("page: want one new image, in the history and in the row under it, and seed 78:\n%s", body)
	}
	if n, _ := st.UnseenTotal(); n != 1 {
		t.Errorf("unseen after page = %d, want 1", n)
	}
	// Showing the other on the stage sees it too.
	must(t, c.get("/col/stage"+q+"&image="+itoa(img.ID)), 200, "seed 77")
	if body := c.get("/col/strip" + q).Body.String(); strings.Contains(body, `class="slopdrip"`) {
		t.Error("still new after showing both")
	}
	if _, err := st.DeleteImage(img2.ID); err != nil {
		t.Fatal(err)
	}
	if rec := c.get("/img/" + img.UUID); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("png: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec := c.get("/img/" + img.UUID + ".thumb"); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("thumb: %d", rec.Code)
	}
	for _, bad := range []string{"../database.sqlite", "01234567-89ab-cdef-0123-456789abcdef"} {
		if rec := c.get("/img/" + url.PathEscape(bad)); rec.Code != 404 {
			t.Errorf("img %q: %d", bad, rec.Code)
		}
	}
	iq := q + "&image=" + itoa(img.ID)
	must(t, c.act("/images/"+itoa(img.ID)+"/favorite"+iq, url.Values{"on": {"1"}}), 200, `aria-pressed="true"`, `class="ico"`)
	must(t, c.get("/"+iq), 200, `hx-get="/dlg/images/delete?`, "&amp;id="+itoa(img.ID))
	must(t, c.get("/dlg/images/delete"+iq+"&id="+itoa(img.ID)), 200, "Delete this image?", `name="id" value="`+itoa(img.ID)+`"`)
	rec = c.act("/images/delete"+iq, url.Values{"id": {itoa(img.ID)}})
	body = must(t, rec, 200, "Image deleted.", "Undo")
	if rec.Header().Get("HX-Replace-Url") != "/"+q || !strings.Contains(rec.Header().Get("HX-Trigger"), "mig:seldone") {
		t.Errorf("delete headers: %v", rec.Header())
	}
	must(t, c.get("/col/stage"+q), 200, "No images yet.")
	token := body[strings.Index(body, `hx-post="/undo/`)+15:]
	token = token[:strings.Index(token, `"`)]
	// The notice shows what it can bring back, from where it is parked.
	must(t, c.get("/undo/"+token+"/0"), 200)
	must(t, c.get("/undo/"+token+"/1"), 404)
	must(t, c.act("/undo/"+token, nil), 200)
	must(t, c.get("/undo/"+token+"/0"), 404)
	if back, err := st.Image(img.ID); err != nil || !back.Favorite {
		t.Errorf("undo: %+v %v", back, err)
	}
	if rec := c.act("/undo/"+token, nil); rec.Code != http.StatusGone {
		t.Errorf("second undo: %d", rec.Code)
	}

	// Copy, move, reorder.
	rec = c.act("/prompts/"+pid+"/copy", nil)
	if rec.Code != 204 {
		t.Fatalf("copy: %d", rec.Code)
	}
	ps, _ = st.Prompts(ch1.ID)
	if len(ps) != 2 || ps[1].Latest.Source != "copy" || ps[1].Images != 0 {
		t.Fatalf("after copy: %+v", ps)
	}
	must(t, c.act("/prompts/"+itoa(ps[1].ID)+"/move", url.Values{"folder": {itoa(comic.ID)}, "index": {"0"}}), 204)
	// The same from the dialog, back and forth: last in the folder, and opened there.
	moved := ps[1].ID
	must(t, c.get("/prompts/"+itoa(moved)+"/move"), 200, "Move prompt #"+itoa(moved), "<span>Comic</span><small class=\"count\">here now", `name="folder" value="`+itoa(ch1.ID)+`">`)
	for _, to := range []int64{ch1.ID, comic.ID} {
		rec := c.act("/prompts/"+itoa(moved)+"/move", url.Values{"folder": {itoa(to)}, "open": {"1"}})
		if in, _ := st.Prompts(to); rec.Code != 204 || in[len(in)-1].ID != moved ||
			rec.Header().Get("HX-Redirect") != "/?folder="+itoa(to)+"&prompt="+itoa(moved) {
			t.Errorf("moved to %d: %d %v", to, rec.Code, rec.Header())
		}
	}
	must(t, c.act("/folders/"+itoa(ch1.ID)+"/move", url.Values{"parent": {"0"}, "index": {"0"}}), 204)
	if rec := c.act("/folders/"+itoa(comic.ID)+"/move", url.Values{"parent": {itoa(comic.ID)}}); rec.Code != 400 {
		t.Errorf("folder into itself: %d", rec.Code)
	}
	if names := c.get("/col/folders").Body.String(); strings.Index(names, ">Ch1<") > strings.Index(names, ">Comic<") {
		t.Error("Ch1 not first")
	}

	// Delete prompt and folder with their confirmations.
	if body := must(t, c.get("/dlg/prompt/"+pid+"/delete"), 200, "2 revisions", "1 image "); strings.Contains(body, "autofocus") {
		t.Error("Delete has the focus, with an image")
	}
	empty, _ := st.CreateEmptyPrompt(ch1.ID)
	must(t, c.get("/dlg/prompt/"+itoa(empty.ID)+"/delete"), 200, "0 images", `<button class="danger" autofocus>Delete</button>`)
	rec = c.act("/prompts/"+pid+"/delete", nil)
	if rec.Code != 204 || rec.Header().Get("HX-Redirect") != "/?folder="+itoa(ch1.ID) {
		t.Fatalf("delete prompt: %d %v", rec.Code, rec.Header())
	}
	must(t, c.get("/dlg/folder/"+itoa(comic.ID)+"/delete"), 200, "0 folders", "1 prompt<")
	must(t, c.act("/folders/"+itoa(comic.ID)+"/delete", nil), 204)
	// A selection naming deleted things falls back instead of failing.
	must(t, c.get("/?folder="+itoa(comic.ID)+"&prompt="+pid), 200, "Select a folder")
}

func TestSelectionURLsNotEscaped(t *testing.T) {
	s, st := newTestServer(t)
	f, _ := st.CreateFolder(0, "A")
	p, _, _ := newPrompt(st, f.ID, "one")
	st.SaveText(p.Part, "two", "edit", "")
	c := newClient(t, s.Handler())
	c.login(t)
	body := c.get("/?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)).Body.String()
	if strings.Contains(body, "%3d") || strings.Contains(body, "%26") {
		t.Errorf("selection query percent-encoded in page")
	}
	if !strings.Contains(body, `hx-get="/col/diff?diff=`) {
		t.Errorf("no plain query")
	}
}

func TestDeleteRevision(t *testing.T) {
	s, st := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "f")
	p, v1, _ := newPrompt(st, f.ID, "one")
	must(t, c.get("/dlg/revision/"+itoa(v1.ID)+"/delete"), 200, "The prompt stays and is empty then.", `<button class="danger" autofocus>Delete rev1</button>`)
	if rec := c.act("/revisions/"+itoa(v1.ID)+"/delete", nil); rec.Code != 204 {
		t.Errorf("deleting the only revision: %d", rec.Code)
	}
	must(t, c.get("/?folder="+itoa(f.ID)+"&prompt="+itoa(p.ID)), 200, "No revisions yet")
	v1, _, _ = st.SaveText(p.Part, "one", "edit", "")
	_, _ = st.SaveDraft(p.Part, "unsaved")
	must(t, c.get("/dlg/revision/"+itoa(v1.ID)+"/delete"), 200, "with your unsaved text in the editor")
	_, _, _ = st.Revert(p.Part)
	v2, _, _ := st.SaveText(p.Part, "two", "edit", "")
	img := &store.Image{PromptID: p.ID, RevisionID: v2.ID, Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "16x16", Seed: 1}
	if err := st.AddImage(img, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	must(t, c.get("/"+q), 200, "/dlg/revision/"+itoa(v2.ID)+"/delete", "/dlg/revision/"+itoa(v1.ID)+"/delete")
	must(t, c.get("/dlg/revision/"+itoa(v2.ID)+"/delete"), 200, "Delete rev2?", "the current revision", "1 image made")
	rec := c.act("/revisions/"+itoa(v2.ID)+"/delete", nil)
	if rec.Code != 204 || rec.Header().Get("HX-Redirect") != "/"+q {
		t.Fatalf("delete: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if cur, _ := st.LatestRevision(p.Part); cur.ID != v1.ID {
		t.Errorf("current is v%d", cur.Number)
	}
	if _, err := st.Image(img.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("image: %v", err)
	}
	must(t, c.get("/"+q+"&diff="+itoa(v2.ID)+"&image="+itoa(img.ID)), 200, "\none</textarea>")
}

func TestBulkImageDelete(t *testing.T) {
	s, st := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "f")
	p, v, _ := newPrompt(st, f.ID, "one")
	var ids []string
	for i := 0; i < 3; i++ {
		img := &store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "16x16", Seed: int64(i)}
		if err := st.AddImage(img, pngBytes(t)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, itoa(img.ID))
	}
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	lo := &store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "16x16",
		LoRAs: []store.LoRA{{Path: "/l/a", Scale: 1}, {Path: "/l/b", Scale: 0.8}}}
	if err := st.AddImage(lo, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	must(t, c.get("/col/stage"+q+"&image="+itoa(lo.ID)), 200, `(/l/a ×1, /l/b ×0.8)">LoRA ×1×0.8</button>`)
	if _, err := st.DeleteImage(lo.ID); err != nil {
		t.Fatal(err)
	}
	must(t, c.get("/col/strip"+q), 200, "data-select", "data-seldelete")
	must(t, c.get("/dlg/images/delete"+q+"&id="+ids[0]+"&id="+ids[2]+"&id=99999"), 200, "Delete 2 images?", "<b>0</b><br>rev1 default<br>16x16", "<b>2</b><br>rev1 default<br>16x16")
	must(t, c.get("/dlg/images/delete"+q+"&id="+ids[2]), 200, "seed <b>2</b>", "Prompt #"+itoa(p.ID)+" <b>rev1</b>", "<b>default</b>", "<div>16x16</div>")
	if rec := c.get("/dlg/images/delete" + q); rec.Code != 400 {
		t.Errorf("nothing picked: %d", rec.Code)
	}
	body := must(t, c.act("/images/delete"+q, url.Values{"id": {ids[0], ids[2]}}), 200, "2 images deleted.")
	if imgs, _ := st.Images(p.ID); len(imgs) != 1 || itoa(imgs[0].ID) != ids[1] {
		t.Fatalf("left: %+v", imgs)
	}
	token := body[strings.Index(body, `hx-post="/undo/`)+15:]
	token = token[:strings.Index(token, `"`)]
	// The notice shows what it can bring back, from where it is parked.
	must(t, c.get("/undo/"+token+"/0"), 200)
	must(t, c.get("/undo/"+token+"/2"), 404)
	// A delete while that notice shows joins it: one Undo, the newest first.
	body = must(t, c.act("/images/delete"+q, url.Values{"id": {ids[1]}, "join": {token}}), 200, "3 images deleted.")
	must(t, c.get("/undo/"+token+"/0"), 404) // the old token is gone
	token = body[strings.Index(body, `hx-post="/undo/`)+15:]
	token = token[:strings.Index(token, `"`)]
	must(t, c.get("/undo/"+token+"/2"), 200)
	must(t, c.act("/undo/"+token, nil), 200)
	must(t, c.get("/undo/"+token+"/0"), 404)
	if imgs, _ := st.Images(p.ID); len(imgs) != 3 {
		t.Errorf("after undo: %d images", len(imgs))
	}
	// × on the notice ends the Undo at once, with the parked files.
	body = must(t, c.act("/images/delete"+q, url.Values{"id": {ids[0]}}), 200, `/forget"`)
	token = body[strings.Index(body, `hx-post="/undo/`)+15:]
	token = token[:strings.Index(token, `"`)]
	must(t, c.act("/undo/"+token+"/forget", nil), 200)
	must(t, c.act("/undo/"+token, nil), http.StatusGone)
	if n := s.undo.count(); n != 0 {
		t.Errorf("still parked: %d", n)
	}
}

func TestDiscardDraft(t *testing.T) {
	s, st := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "f")
	p, _, _ := newPrompt(st, f.ID, "saved text")
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/draft"+q, url.Values{"text": {"edited"}}), 200, `class="edstatus dirty"`, "Unsaved changes")
	// The panel compares the editor's text, not the draft; whitespace counts.
	show := "/parts/" + partOf(itoa(p.ID)) + "/changes" + q
	must(t, c.act(show, url.Values{"text": {"saved text\n"}}), 200, "since rev1</small>", `<ins><span class="ws">↵</span>`, "Revert changes")
	if b := must(t, c.act(show, url.Values{"text": {"saved text"}}), 200, "No changes."); strings.Contains(b, "Revert changes") {
		t.Error("revert offered without changes")
	}
	empty, _ := st.CreateEmptyPrompt(f.ID)
	if rec := c.act("/parts/"+partOf(itoa(empty.ID))+"/changes"+q, url.Values{"text": {"x"}}); rec.Code != 404 {
		t.Errorf("changes of a prompt without revisions: %d", rec.Code)
	}
	rec := c.act("/parts/"+partOf(itoa(p.ID))+"/discard"+q, nil)
	body := must(t, rec, 200, `class="edstatus"`, "rev1 saved")
	if strings.Contains(body, "dirty") || !strings.Contains(rec.Header().Get("HX-Trigger"), `"text":"saved text"`) {
		t.Errorf("discard: %s %v", body, rec.Header())
	}
	if pr, _ := st.Prompt(p.ID); pr.DraftText.Valid {
		t.Error("draft kept")
	}
}

func TestDeleteMovesToNextImage(t *testing.T) {
	s, st := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "f")
	p, v1, _ := newPrompt(st, f.ID, "one")
	v2, _, _ := st.SaveText(p.Part, "two", "edit", "")
	add := func(v int64) string {
		img := &store.Image{PromptID: p.ID, RevisionID: v, Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "16x16"}
		if err := st.AddImage(img, pngBytes(t)); err != nil {
			t.Fatal(err)
		}
		return itoa(img.ID)
	}
	c1, b, a, old := add(v2.ID), add(v2.ID), add(v2.ID), add(v1.ID) // History: a b c1 | old
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	del := func(shown string, ids ...string) string {
		return c.act("/images/delete"+q+"&image="+shown, url.Values{"id": ids}).Header().Get("HX-Replace-Url")
	}
	if u := del(c1, c1, b); !strings.Contains(u, "image="+a) {
		t.Errorf("the newer one, past another deleted: %q", u)
	}
	b = add(v2.ID) // b a | old
	if u := del(old, old); !strings.Contains(u, "image="+a) {
		t.Errorf("the newer one, of the next revision: %q", u)
	}
	if u := del(b, b); !strings.Contains(u, "image="+a) {
		t.Errorf("the newest has only older ones: %q", u)
	}
	if u := del(a, a); u == "" || strings.Contains(u, "image=") {
		t.Errorf("after the only one: %q", u)
	}
}

func TestAutoShownImageStaysNew(t *testing.T) {
	s, st := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "f")
	p, v, _ := newPrompt(st, f.ID, "one")
	img := &store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "16x16"}
	if err := st.AddImage(img, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	look := func(url, trigger string) int {
		t.Helper()
		r := httptest.NewRequest("GET", url, nil)
		if trigger != "" {
			r.Header.Set("HX-Trigger", trigger)
		}
		must(t, c.do(r), 200, img.UUID)
		n, _ := st.UnseenTotal()
		return n
	}
	if n := look("/col/stage"+q, "stage"); n != 1 {
		t.Errorf("a refresh marked the newest image seen")
	}
	if n := look("/col/stage"+q+"&image="+itoa(img.ID), ""); n != 0 {
		t.Errorf("opening the image left it new")
	}
}

// Any two revisions can be compared; an unusable second one is replaced.
func TestDiffAny(t *testing.T) {
	s, st := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "f")
	p, v1, _ := newPrompt(st, f.ID, "one")
	v2, _, _ := st.SaveText(p.Part, "two", "edit", "")
	v3, _, _ := st.SaveText(p.Part, "three", "edit", "")
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	get := func(from, to int64) string {
		return must(t, c.get("/col/diff"+q+"&diff="+itoa(from)+"&to="+itoa(to)), 200)
	}
	for _, x := range []struct {
		from, to int64
		want     []string // none: no comparison
	}{
		{v1.ID, v2.ID, []string{"<h2>rev1<", "up to <select", "selected>rev2<", "one", "two"}},
		{v3.ID, v1.ID, []string{"<h2>rev3 ", "since <select", "selected>rev1<"}},
		{v1.ID, v3.ID, []string{"selected>rev3 (current)"}},
		{v1.ID, 9999, []string{"selected>rev3 (current)"}},
		{v2.ID, v2.ID, []string{"selected>rev3 (current)"}},
		{v3.ID, 0, []string{"since <select", "selected>rev2<"}},
		{9999, v1.ID, nil},
	} {
		body := get(x.from, x.to)
		if strings.Contains(body, "diffhead") != (x.want != nil) {
			t.Errorf("%d to %d: %s", x.from, x.to, body)
		}
		for _, w := range x.want {
			if !strings.Contains(body, w) {
				t.Errorf("%d to %d lacks %q: %s", x.from, x.to, w, body)
			}
		}
	}
}

func TestHeaderJSON(t *testing.T) {
	const text = "one — two, café, 日本 🐿\n\"<b>\""
	h := headerJSON(map[string]string{"text": text})
	if strings.ContainsFunc(h, func(r rune) bool { return r < ' ' || r > '~' }) {
		t.Errorf("not plain ASCII: %s", h)
	}
	var back map[string]string
	if err := json.Unmarshal([]byte(h), &back); err != nil || back["text"] != text {
		t.Errorf("%q %v", back["text"], err)
	}
}
