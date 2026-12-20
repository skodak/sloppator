package webui

import (
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/store"
)

func TestCollectionPages(t *testing.T) {
	s, st := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.MakeFolderPath("Comic")
	g, _ := st.MakeFolderPath("Comic/Story")
	p, v, _ := st.CreatePrompt(f.ID, "a hero", "edit")
	st.UpdatePrompt(p.ID, "Hero", false)
	var ids []string
	for range 3 {
		img := &store.Image{PromptID: p.ID, VersionID: v.ID, Prompt: "x", Request: []byte(`{}`), ConfigName: "default", Size: "32x16"}
		if err := st.AddImage(img, pngBytes(t)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, itoa(img.ID))
	}
	trig := func(rec interface{ Get(string) string }) string { return rec.Get("HX-Trigger") }

	// The first one is made while adding; the next time it is offered.
	must(t, c.get("/dlg/collect?id="+ids[0]), 200, "Add this image to a collection", `name="folder" value="`+itoa(f.ID)+`"`, "Name of the new collection, in folder Comic")
	rec := c.act("/collect", url.Values{"id": {ids[2], ids[0]}, "folder": {itoa(g.ID)}, "title": {"Night — one"}})
	must(t, rec, 204)
	if h := trig(rec.Header()); !strings.Contains(h, `Added 2 to Night \u2014 one.`) || !strings.Contains(h, "mig:dlgclose") {
		t.Errorf("trigger %s", h)
	}
	must(t, c.get("/dlg/collect?id="+ids[0]+"&id="+ids[1]), 200, "Add 2 images", `<option value="1" selected>Comic/Story: Night — one (2)</option>`)
	rec = c.act("/collect", url.Values{"id": {ids[0], ids[1]}, "collection": {"1"}})
	if h := trig(rec.Header()); !strings.Contains(h, "Added 1 to") || !strings.Contains(h, "1 there already") {
		t.Errorf("trigger %s", h)
	}
	if rec := c.act("/collect", url.Values{"id": {ids[0]}, "collection": {"9"}}); rec.Code != 404 {
		t.Errorf("into a missing one: %d", rec.Code)
	}

	// Its page takes the place of the prompt and the history.
	order := func() (out string) {
		pages, err := st.CollectionImages(1)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range pages {
			out += itoa(p.ID)
			if p.Cover {
				out += "*"
			}
		}
		return
	}
	if order() != ids[2]+ids[0]+ids[1] {
		t.Errorf("order %s", order())
	}
	body := must(t, c.get("/?collection=1"), 200, `value="Night — one"`, "3 images.", `class="pitem coll on"`, `width="32" height="16"`,
		`href="/?folder=`+itoa(f.ID)+`&amp;prompt=1&amp;image=`+ids[0]+`"`, "Hero rev1")
	if strings.Contains(body, `id="strip"`) || strings.Contains(body, `id="editor-`) {
		t.Error("the prompt shows too")
	}
	must(t, c.get("/?folder="+itoa(g.ID)+"&collection=99"), 200, "Select a prompt or collection")
	must(t, c.get("/col/collection?collection=99"), 200, "This collection is gone.")

	// Its own dialog offers the images by folder, without those it has.
	img := &store.Image{PromptID: p.ID, VersionID: v.ID, Prompt: "x", Request: []byte(`{}`), ConfigName: "default", Size: "8x8"}
	if err := st.AddImage(img, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	body = must(t, c.get("/dlg/collection/1/add"), 200, "Add images to Night — one", `" selected>Comic (4)`, "<h3>Hero</h3>",
		`class="addthumb" data-addimg="`+itoa(img.ID)+`" aria-pressed="false"`)
	if strings.Count(body, "addthumb in") != 3 {
		t.Error("does not mark the three it has")
	}
	if body := must(t, c.get("/dlg/collection/1/add?folder="+itoa(g.ID)), 200, "No images in this folder."); strings.Contains(body, "<form") {
		t.Error("another folder replaces the whole dialog")
	}
	must(t, c.get("/dlg/collection/9/add"), 404)
	if _, err := st.DeleteImage(img.ID); err != nil {
		t.Fatal(err)
	}

	act := func(what string, form url.Values, want string) {
		t.Helper()
		rec := c.act("/collections/1/images/"+what, form)
		if rec.Code >= 300 || order() != want {
			t.Errorf("%s: %d, order %s, want %s", what, rec.Code, order(), want)
		}
	}
	act("move", url.Values{"image": {ids[1]}, "index": {"0"}}, "231")
	act("cover", url.Values{"image": {ids[0]}, "on": {"1"}}, "231*")
	rec = c.act("/collections/1/images/remove", url.Values{"image": {ids[0]}})
	must(t, rec, 200, "Undo", "/collections/1/images/restore", "&#34;position&#34;:&#34;2&#34;", "&#34;cover&#34;:&#34;1&#34;")
	act("restore", url.Values{"image": {ids[0]}, "position": {"2"}, "cover": {"1"}}, "231*")
	for what, form := range map[string]url.Values{"move": {"image": {"9"}, "index": {"0"}}, "cover": {"image": {"9"}}, "remove": {"image": {"9"}}} {
		if rec := c.act("/collections/1/images/"+what, form); rec.Code != 404 {
			t.Errorf("%s of a missing image: %d", what, rec.Code)
		}
	}

	// What deleting says.
	must(t, c.get("/dlg/images/delete?id="+ids[0]), 200, "It is in a collection and goes from there too.")
	must(t, c.get("/dlg/images/delete?id="+ids[0]+"&id="+ids[1]), 200, "2 of them are in collections and go from there too.")
	must(t, c.get("/dlg/prompt/1/delete"), 200, "3 of them in collections")
	must(t, c.get("/dlg/version/1/delete"), 200, "3 of them in collections")
	must(t, c.get("/dlg/folder/"+itoa(g.ID)+"/delete"), 200, "1 collection ", "0 images")
	must(t, c.get("/dlg/collection/1/delete"), 200, "Its 3 images stay with their prompts.")

	// The item in the column.
	must(t, c.act("/collections", url.Values{"folder": {itoa(f.ID)}}), 204)
	must(t, c.act("/collections/2", url.Values{"title": {" Covers "}}), 204)
	must(t, c.act("/collections/2/move", url.Values{"folder": {itoa(f.ID)}, "index": {"0"}}), 204)
	body = must(t, c.get("/col/prompts?folder="+itoa(f.ID)), 200, "Covers", "0 images")
	if strings.Index(body, "Covers") > strings.Index(body, ">Hero<") {
		t.Error("not moved before the prompt")
	}
	must(t, c.get("/dlg/collection/2/move"), 200, "Move collection Covers", "/collections/2/move")
	rec = c.act("/collections/2/move", url.Values{"folder": {itoa(g.ID)}, "open": {"1"}})
	if to := rec.Header().Get("HX-Redirect"); !strings.Contains(to, "collection=2") || !strings.Contains(to, "folder="+itoa(g.ID)) {
		t.Errorf("moved to %q", to)
	}
	rec = c.act("/collections/1/delete", nil)
	if to := rec.Header().Get("HX-Redirect"); to != "/?folder="+itoa(g.ID) {
		t.Errorf("after the delete: %q", to)
	}
	if imgs, _ := st.Images(p.ID); len(imgs) != 3 {
		t.Errorf("%d images left", len(imgs))
	}
}
