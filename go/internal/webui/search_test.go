package webui

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/store"
)

func TestSearchPage(t *testing.T) {
	s, st := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	up, _ := st.CreateFolder(0, "Trips")
	f, _ := st.CreateFolder(up.ID, "Kitchen")
	p, v, _ := newPrompt(st, f.ID, "a raccoon chef with a <b>bold</b> hat")
	img := &store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: v.Text, Request: []byte(`{}`), PresetName: "default", Size: "32x16"}
	if err := st.AddImage(img, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	q := func(s string) string { return "/?search=" + url.QueryEscape(s) }

	// The field is on every page, outside the folders' region.
	page := must(t, c.get("/?folder="+itoa(f.ID)), 200, `id="searchq"`, `hx-preserve="true"`)
	if strings.Index(page, `id="searchq"`) > strings.Index(page, `id="folders"`) {
		t.Error("the field is inside or below the folders")
	}

	// Results: the prompt, its revision's image, the text escaped and the words marked.
	page = must(t, c.get(q("racc")), 200, `id="srchpage"`, "Prompts", "Trips/Kitchen", "rev1",
		"/?folder="+itoa(f.ID)+"&amp;image="+itoa(img.ID)+"&amp;prompt="+itoa(p.ID), "/img/"+img.UUID+".thumb",
		"&lt;b&gt;bold&lt;/b&gt;", "<mark>raccoon</mark>")
	if strings.Contains(page, "<b>bold") {
		t.Error("prompt text as markup")
	}
	must(t, c.get(q("kitchen")), 200, "Folders", `href="/?folder=`+itoa(f.ID)+`"`)
	must(t, c.get(q("nothing here")), 200, "Nothing found")
	must(t, c.get(q("")), 200, "All words must be there")
	must(t, c.get(q(`" NEAR( * :`)), 200)
	must(t, c.get("/col/search?search=racc"), 200, `id="srchpage"`, "<mark>raccoon</mark>")

	// An image file name goes to the image; an unknown uuid says so.
	rec := c.get(q("images/x/" + img.UUID + ".png"))
	if rec.Code != 303 || !strings.Contains(rec.Header().Get("Location"), "image="+itoa(img.ID)) {
		t.Errorf("jump %d %s", rec.Code, rec.Header().Get("Location"))
	}
	must(t, c.get(q("01234567-89ab-7def-8123-456789abcdef")), 200, "Nothing has the uuid")

	// From the field: the first search is a new history entry, the next replace it.
	req := httptest.NewRequest("GET", q("chef"), nil)
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Trigger-Name", "search")
	req.Header.Set("HX-Current-URL", "http://localhost/?folder=1")
	rec = c.do(req)
	if rec.Header().Get("HX-Push-Url") != "/?search=chef" || rec.Header().Get("HX-Replace-Url") != "" {
		t.Errorf("push %v", rec.Header())
	}
	req = httptest.NewRequest("GET", q("chef hat"), nil)
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Trigger-Name", "search")
	req.Header.Set("HX-Current-URL", "http://localhost/?search=chef")
	rec = c.do(req)
	if rec.Header().Get("HX-Replace-Url") != "/?search=chef+hat" || rec.Header().Get("HX-Push-Url") != "" {
		t.Errorf("replace %v", rec.Header())
	}
}
