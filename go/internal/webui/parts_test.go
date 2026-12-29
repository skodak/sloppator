package webui

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/store"
)

// A prompt with two parts: what is typed, made, asked and marked goes into the one that the request names.
func TestPartPages(t *testing.T) {
	s, st, c, fake := aiServer(t)
	f, _ := st.CreateFolder(0, "f")
	p, _, _ := newPrompt(st, f.ID, "A possum.")
	pid, one := itoa(p.ID), p.Part.String()
	base := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	c.sendFile("/parts/"+one+"/sources", "hat.png", sized(t, 64, 64))
	all, _ := st.Sources(p.Part)
	hat := itoa(all[0].ID)
	must(t, c.act("/sources/"+hat+"/use", url.Values{"use": {"picture"}, "on": {"0"}}), 204)
	must(t, c.act("/parts/"+one+"/generate"+base, url.Values{"text": {"A possum."}}), 200)
	drain(s)

	// With one part nothing tells of parts; a new one is made on the page of a revision.
	body := must(t, c.get("/"+base), 200)
	for _, w := range []string{"histpart", "&amp;part=", "Generate part", "Add a part"} {
		if strings.Contains(body, w) {
			t.Error("parts are shown:", w)
		}
	}
	first, _ := st.LatestRevision(p.Part)
	must(t, c.get("/col/diff"+base+"&diff="+itoa(first.ID)), 200, `hx-post="/revisions/`+itoa(first.ID)+`/part`, "Create new part")
	rec := c.act("/revisions/"+itoa(first.ID)+"/part"+base, nil)
	parts, _ := st.Parts(p.ID)
	if len(parts) != 2 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	two := parts[1].ID.String()
	q1, q2 := base+"&part="+one, base+"&part="+two
	// A part opens with no image on the stage, but the history keeps its buttons.
	if body := must(t, c.get("/"+q2), 200, "Generate part 2", `id="editor-`+two+`"`, "\nA possum.</textarea>", `class="histpart on" data-part="`+two+`"`, `data-parts="stars"`, `<a class="partgo" href="/?folder=`+itoa(f.ID)+`&amp;part=`+two+`&amp;prompt=`+pid+`" hx-boost="true" aria-current="true"`, `id="partlabel" hx-get="/col/partlabel" hx-trigger="mig:prompts from:body" hx-target="this" hx-swap="outerHTML">Part 2</span>`); strings.Contains(body, `class="full"`) {
		t.Error("an image on the stage")
	}
	must(t, c.get("/"+q1), 200, "Generate part 1", `id="editor-`+one+`"`)
	must(t, c.get("/"+base), 200, "Generate part 2") // worked on last

	// Each has its text and marks.
	must(t, c.act("/parts/"+two+"/draft"+q2, url.Values{"text": {"It sits."}}), 200)
	must(t, c.act("/sources/"+hat+"/use?"+"part="+two, url.Values{"use": {"picture"}, "on": {"1"}}), 204)
	must(t, c.act("/sources/"+hat+"/use", url.Values{"use": {"picture"}, "on": {"1"}}), 400, "reload the page")
	must(t, c.get("/"+q1), 200, "\nA possum.</textarea>", `aria-checked="false"`)
	if body := must(t, c.get("/"+q2), 200, "\nIt sits.</textarea>", `aria-checked="true"`); strings.Contains(body, "\nA possum.</textarea>") {
		t.Error("the text of the other")
	}
	must(t, c.act("/parts/"+two+"/generate"+q2, url.Values{"text": {"It sits."}}), 200)
	must(t, c.get("/?queue=1"), 200, "<b>2·2</b>", "&amp;part="+two)
	must(t, c.get("/col/strip"+q1), 200, "1 to come")
	drain(s)
	ims, _ := st.Images(p.ID)
	rev, _ := st.Revision(ims[0].RevisionID)
	if len(ims) != 2 || rev.PartID.String() != two || rev.Text != "It sits." || !rev.Known || len(rev.Uses) != 1 {
		t.Fatalf("%+v %+v", rev, ims)
	}
	img := itoa(ims[0].ID)

	// Without a part in the link, that of the image or of the revision.
	_, _ = st.SaveDraft(p.Part, "x")
	_, _ = st.SaveDraft(p.Part, "A possum.")
	must(t, c.get("/"+base), 200, "Generate part 1")
	must(t, c.get("/"+base+"&image="+img), 200, "Request edit part 2")
	must(t, c.get("/"+base+"&diff="+itoa(rev.ID)), 200, "Request edit part 2", rev.Label())

	// The other one shows its star, or all.
	thumb := `data-image="` + img + `"`
	if body := must(t, c.get("/col/strip"+q1), 200, "1 image<"); strings.Contains(body, thumb) {
		t.Error("the other part is shown in full")
	}
	must(t, c.get("/col/strip"+q1+"&parts=all"), 200, thumb)
	if body := must(t, c.get("/col/strip"+q1+"&parts=fold"), 200, `class="histpart on" data-part="`+one+`"`, `aria-current="true"`, "1 image<"); strings.Contains(body, `class="thumb`) || strings.Contains(body, `class="rev`) {
		t.Error("not folded")
	}
	must(t, c.act("/images/"+img+"/favorite"+q1, url.Values{"on": {"1"}}), 200)
	if body := must(t, c.get("/col/strip"+q1), 200, `<img src="/img/`+ims[0].UUID+`.thumb"`); strings.Contains(body, thumb) {
		t.Error("the other part is a row")
	}
	if body := must(t, c.get("/col/strip"+q1+"&parts=stars"), 200, thumb, "data-stars", "part="+two+"&amp;parts=stars", `data-show="1"`); strings.Contains(body, `class="rev`) || strings.Count(body, `class="thumb`) != 1 {
		t.Error("more than the stars")
	}
	if body := must(t, c.get("/"+q2+"&parts=stars"), 200); strings.Contains(body, `class="thumb on"`) || strings.Contains(body, `class="full"`) {
		t.Error("a part opened with its star")
	}
	if body := must(t, c.get("/col/strip"+q1+"&parts=fold"), 200, `<img src="/img/`+ims[0].UUID+`.thumb"`, `&amp;image=`+itoa(ims[0].ID)+`&amp;part=`+two+`&amp;prompt=`+pid+`" hx-boost="true" draggable="false" title="Show the starred`); strings.Count(body, `class="pstar"`) != 2 || strings.Count(body, ".thumb\"") != 1 {
		t.Error("folded: a place for each star, and one star")
	}

	// Ask AI answers in the part that asked, also when another one is open.
	fake.answer = "It sits in a tree."
	must(t, c.act("/parts/"+two+"/ai/ask"+q2, url.Values{"text": {"It sits."}, "request": {"where?"}}), 200)
	drain(s)
	if body := must(t, c.get("/col/aibar"+q1), 200); strings.Contains(body, "in a tree") {
		t.Error("the answer is in the wrong part", body)
	}
	must(t, c.get("/col/aibar"+q2), 200, "tree")
	must(t, c.act("/parts/"+two+"/ai/accept"+q2, url.Values{"text": {"It sits."}}), 200)
	if v, _ := st.LatestRevision(parts[0].ID); v.Text != "A possum." {
		t.Error(v.Text)
	}
	must(t, c.get("/parts/"+two+"/ai/suggest?q=wh"), 200, "where?")

	// Names, order, search.
	must(t, c.get("/dlg/part/"+two+"/rename"), 200, "Rename part 2", `placeholder="Part 2"`)
	must(t, c.act("/parts/"+two+"/rename", url.Values{"name": {"The <burrow>"}}), 204)
	must(t, c.get("/col/strip"+q1), 200, "The &lt;burrow&gt;")
	must(t, c.get("/col/partlabel"+q2), 200, ">Part 2: The &lt;burrow&gt;</span>")
	must(t, c.get("/?search=burrow"), 200, "&amp;part="+two, "<mark>burrow</mark>")
	must(t, c.get("/?search=tree"), 200, "2·3", "diff=")
	must(t, c.act("/parts/"+two+"/move"+q2, url.Values{"by": {"-1"}}), 204)
	must(t, c.get("/"+q2), 200, "Request edit part 1")
	must(t, c.act("/parts/"+two+"/move"+q2, url.Values{"by": {"x"}}), 400)
	// Dragged, the page stays with the part it shows.
	must(t, c.get("/col/strip"+q2), 200, `data-partgrip="`+two+`"`)
	if rec = c.act("/parts/"+two+"/move", url.Values{"index": {"1"}}); rec.Code != 204 || rec.Header().Get("HX-Redirect") != "" {
		t.Error(rec.Code, rec.Header())
	}
	must(t, c.get("/"+q2), 200, "Request edit part 2")
	must(t, c.act("/parts/"+two+"/move"+q2, url.Values{"index": {"x"}}), 400)
	must(t, c.act("/parts/"+two+"/move"+q2, url.Values{"index": {"0"}}), 204)

	// Fork makes a prompt of one part, with the text of the part.
	rec = c.act("/images/"+img+"/like", url.Values{})
	var l likeImage
	if err := json.Unmarshal(rec.Body.Bytes(), &l); err != nil || rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body)
	}
	if n, err := st.PromptOfPart(l.Part); err != nil || n.ID == p.ID || n.Parts != 1 {
		t.Errorf("%+v %v", n, err)
	} else if v, _ := st.LatestRevision(n.Part); v.Text != "It sits." {
		t.Errorf("%q", v.Text)
	}

	// Deleting says what goes; the last one cannot be.
	must(t, c.get("/dlg/part/"+two+"/delete"+q2), 200, "1 image", "The &lt;burrow&gt;")
	must(t, c.act("/parts/"+two+"/delete"+q2, nil), 204)
	if ims, _ = st.Images(p.ID); len(ims) != 1 {
		t.Errorf("%+v", ims)
	}
	must(t, c.act("/parts/"+one+"/delete"+q1, nil), 400)
	if body := must(t, c.get("/"+q2), 200, "\nA possum.</textarea>"); strings.Contains(body, "histpart") {
		t.Error("parts are shown")
	}
	must(t, c.act("/parts/"+two+"/draft", url.Values{"text": {"x"}}), 404)
	if _, err := st.PromptOfPart(parts[1].ID); err != store.ErrNotFound {
		t.Error(err)
	}
}
