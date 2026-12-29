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
	f, _ := st.CreateFolder(0, "Comic")
	g, _ := st.CreateFolder(f.ID, "Story")
	p, v, _ := newPrompt(st, f.ID, "a hero")
	st.UpdatePrompt(p.ID, "Hero")
	var ids []string
	for range 3 {
		img := &store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "32x16"}
		if err := st.AddImage(img, pngBytes(t)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, itoa(img.ID))
	}
	trig := func(rec interface{ Get(string) string }) string { return rec.Get("HX-Trigger") }

	// The first one is made while adding; the next time it is offered.
	must(t, c.get("/collect?id="+ids[0]), 200, "Add this image to a collection", `id="addfolder" value="`+itoa(f.ID)+`"`, `title="Choose another folder">Comic</button>`)
	rec := c.act("/collect", url.Values{"id": {ids[2], ids[0]}, "folder": {itoa(g.ID)}, "title": {"Night — one"}})
	must(t, rec, 204)
	if h := trig(rec.Header()); !strings.Contains(h, `Added 2 to Night \u2014 one.`) || !strings.Contains(h, "mig:dlgclose") {
		t.Errorf("trigger %s", h)
	}
	must(t, c.get("/collect?id="+ids[0]+"&id="+ids[1]), 200, "Add 2 images", `name="collection" value="1" autofocus><span><small>Comic/Story / </small>Night — one</span><small class="count">2</small>`)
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
	must(t, c.get("/?folder="+itoa(g.ID)+"&collection=99"), 200, "Select a prompt, collection or archive")
	must(t, c.get("/col/collection?collection=99"), 200, "This collection is gone.")

	// A prompt beside it, chosen from a tree of those with images.
	img := &store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "8x8"}
	if err := st.AddImage(img, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	none, _ := st.CreateEmptyPrompt(g.ID)
	body = must(t, c.get("/collections/1/source"), 200, "<details open><summary>Comic</summary>", `class="nfrow srcrow on"`, "collection=1", "from="+itoa(p.ID), ">Hero</span>", ">3 of 4</small>")
	if strings.Contains(body, "from="+itoa(none.ID)+"&") || strings.Contains(body, "Story") {
		t.Error("offers what has no images")
	}
	must(t, c.get("/collections/9/source"), 404)
	body = must(t, c.get("/?collection=1&from="+itoa(p.ID)), 200, `id="collection"`, `data-from="`+itoa(p.ID)+`"`, "End editing", `<span class="srcname">Hero</span>`, `data-kind="simage" data-id="`+itoa(img.ID)+`"`)
	if strings.Count(body, "stile in") != 3 || strings.Count(body, `data-kind="simage"`) != 1 {
		t.Error("does not mark the three it has")
	}
	if body := must(t, c.get("/?collection=1&from=99"), 200, "Add images…"); strings.Contains(body, `id="source"`) {
		t.Error("shows a prompt that is gone")
	}
	must(t, c.act("/collections/1/images/put", url.Values{"image": {itoa(img.ID)}, "index": {"1"}}), 204)
	if order() != ids[2]+itoa(img.ID)+ids[0]+ids[1] {
		t.Errorf("put: order %s", order())
	}
	if rec := c.act("/collections/1/images/put", url.Values{"image": {"99"}, "index": {"0"}}); rec.Code != 404 {
		t.Errorf("put a missing image: %d", rec.Code)
	}
	// Add all: those not in yet, at the end, oldest first.
	var more []string
	var moreIDs []int64
	for range 2 {
		m := &store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "8x8"}
		if err := st.AddImage(m, pngBytes(t)); err != nil {
			t.Fatal(err)
		}
		more, moreIDs = append(more, itoa(m.ID)), append(moreIDs, m.ID)
	}
	must(t, c.get("/?collection=1&from="+itoa(p.ID)), 200, ">Add all 2</button>", `"from":"`+itoa(p.ID)+`"`)
	rec = c.act("/collections/1/images/addall", url.Values{"from": {itoa(p.ID)}})
	if must(t, rec, 204); !strings.Contains(rec.Header().Get("HX-Trigger"), "Added 2 to") {
		t.Errorf("toast %q", rec.Header().Get("HX-Trigger"))
	}
	if order() != ids[2]+itoa(img.ID)+ids[0]+ids[1]+more[0]+more[1] {
		t.Errorf("add all: order %s", order())
	}
	if body := must(t, c.get("/?collection=1&from="+itoa(p.ID)), 200); strings.Contains(body, "Add all") {
		t.Error("offers Add all with nothing to add")
	}
	for _, id := range moreIDs {
		if _, err := st.DeleteImage(id); err != nil {
			t.Fatal(err)
		}
	}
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
	if strings.Contains(must(t, c.get("/dlg/revision/1/delete"), 200, "3 of them in collections"), "autofocus") {
		t.Error("Delete has the focus, with images")
	}
	must(t, c.get("/dlg/folder/"+itoa(g.ID)+"/delete"), 200, "1 collection ", "0 images")
	must(t, c.get("/dlg/collection/1/delete"), 200, "Its 3 images stay with their prompts.")

	// The item in the column.
	must(t, c.act("/collections", url.Values{"folder": {itoa(f.ID)}}), 204)
	must(t, c.act("/collections/2", url.Values{"title": {" Covers "}}), 204)
	must(t, c.act("/collections/2/move", url.Values{"folder": {itoa(f.ID)}, "index": {"0"}}), 204)
	body = must(t, c.get("/col/prompts?folder="+itoa(f.ID)), 200, "Covers", `0 <span class="w">images<`)
	if strings.Index(body, "Covers") > strings.Index(body, ">Hero<") {
		t.Error("not moved before the prompt")
	}
	must(t, c.get("/collections/2/move"), 200, "Move collection Covers", "/collections/2/move")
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
