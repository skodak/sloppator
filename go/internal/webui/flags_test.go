package webui

import (
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"

	"github.com/skodak/sloppator/go/internal/store"
)

func TestFlagged(t *testing.T) {
	s, st := newTestServer(t)
	fake := &fakeMLX{png: pngBytes(t)}
	s.runner.client = fake
	g := 4.0
	s.cfg().Presets = map[string]config.Preset{
		"draft": {Model: "turbo", Steps: 8, LoRAs: []config.LoRA{{Path: "/a", Scale: 0.7}}, Color: "teal"},
		"final": {Model: "full", Steps: 40, GuidanceScale: &g, NegativePrompt: "blurry", Color: "purple"},
	}
	s.cfg().SetDefault(config.Image, "draft")
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "f")
	p, _, _ := newPrompt(st, f.ID, "a cook")
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	must(t, c.act("/prompts/"+itoa(p.ID)+"/generate"+q, url.Values{"text": {"a cook"}, "preset": {"draft"}, "seeds": {"7, 8, 9"}, "size": {"512x384"}}), 200)
	drain(s)
	imgs, _ := st.Images(p.ID)
	a, b, x := imgs[2], imgs[1], imgs[0]
	flag := func(id int64, want string) { t.Helper(); must(t, c.act("/images/"+itoa(id)+"/flag", nil), 200, want) }

	// The strip has the flags and the colour of the model.
	must(t, c.get("/"+q), 200, `<span class="src">edited</span>`, `class="mstrip mc-teal"`, `<i class="flag" data-flag="`+itoa(a.ID)+`"`)
	must(t, c.get("/col/status"), 200, `href="/?queue" hx-boost="true">Queue</a>`)
	flag(a.ID, "1")
	flag(b.ID, "1")
	flag(x.ID, "1")
	flag(x.ID, "0")
	flag(x.ID, "1")
	must(t, c.get("/"+q), 200, `<i class="flag on" data-flag="`+itoa(a.ID)+`"`)
	must(t, c.get("/col/stage"+q+"&image="+itoa(a.ID)), 200, `class="sflag on" data-flag="`+itoa(a.ID)+`"`)
	must(t, c.get("/col/status"), 200, `href="/?flagged" hx-boost="true">Flagged<span class="qflags" title="3 flagged images">`)
	if n := drain(s); n != 0 {
		t.Fatalf("flags ran: %d", n)
	}

	// In the order flagged; dragged into another.
	order := func(want ...int64) {
		t.Helper()
		got, _ := st.Flagged()
		ids := make([]int64, len(got))
		for i, g := range got {
			ids[i] = g.ID
		}
		if !eqInts(ids, want) {
			t.Errorf("order %v, want %v", ids, want)
		}
	}
	order(a.ID, b.ID, x.ID)
	// Many at once, as picked: those flagged already keep their places.
	must(t, c.act("/flags/set", url.Values{"id": {itoa(a.ID), itoa(b.ID)}, "on": {"0"}}), 200, "2 images no longer flagged.")
	order(x.ID)
	must(t, c.act("/flags/set", url.Values{"id": {itoa(b.ID), itoa(x.ID), itoa(a.ID), "99999"}, "on": {"1"}}), 200)
	order(x.ID, b.ID, a.ID)
	must(t, c.act("/flags/set", url.Values{"on": {"1"}}), 400)
	must(t, c.act("/flags/set", url.Values{"id": {itoa(b.ID), itoa(x.ID)}, "on": {"0"}}), 200)
	must(t, c.act("/flags/set", url.Values{"id": {itoa(b.ID), itoa(x.ID)}, "on": {"1"}}), 200)
	order(a.ID, b.ID, x.ID)
	must(t, c.act("/flags/move", url.Values{"image": {itoa(x.ID)}, "index": {"0"}}), 204)
	order(x.ID, a.ID, b.ID)

	// Deleting an image takes its flag along; Undo brings it back in its place.
	undo, err := st.DeleteImage(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	order(x.ID, b.ID)
	if err := st.UndoDelete(undo); err != nil {
		t.Fatal(err)
	}
	order(x.ID, a.ID, b.ID)

	// The page.
	body := must(t, c.get("/?flagged"), 200, `id="flagpage"`, `hx-get="/flags/remake"`,
		`hx-get="/collect?flagged=1"`, `href="/?folder=`+itoa(f.ID)+`&amp;image=`)
	if strings.Contains(body, `id="strip"`) {
		t.Error("history on the Flagged page")
	}
	must(t, c.get("/?queue"), 200, `id="qpage"`, "Nothing waiting.")

	// The panel of all flagged images keeps the folder chosen for a new collection.
	other, _ := st.CreateFolder(0, "Other")
	must(t, c.get("/collect?flagged=1&folder="+itoa(other.ID)), 200, "Add 3 images", `id="addfolder" value="`+itoa(other.ID)+`"`, ">Other</button>")

	// Clear all flags, and Undo.
	must(t, c.act("/flags/clear", nil), 200, "Cleared 3 flags, the images stay.", `{"ids":"`+itoa(x.ID)+","+itoa(a.ID)+","+itoa(b.ID)+`"}`)
	order()
	must(t, c.get("/col/flagged?flagged"), 200, "Nothing flagged.")
	must(t, c.act("/flags/restore", url.Values{"ids": {itoa(x.ID) + "," + itoa(a.ID) + "," + itoa(b.ID)}}), 200, "Flagged again.")
	order(x.ID, a.ID, b.ID)

	// Make them again with another model, in their order; the flags stay if asked.
	must(t, c.get("/flags/remake"), 200, "Regenerate 3 flagged images", `data-remember="mig.remake"`, `value="final" data-remember="mig.remake"`, `name="unflag" value="1" checked`, "Queue 3 images")
	if rec := c.act("/flags/remake", url.Values{"preset": {"nope"}}); rec.Code != 400 {
		t.Errorf("unknown model: %d", rec.Code)
	}
	must(t, c.act("/queue/clear", nil), 204)
	must(t, c.act("/flags/remake", url.Values{"preset": {"final"}}), 204)
	order(x.ID, a.ID, b.ID)
	must(t, c.act("/queue/clear", nil), 204)
	if rec := c.act("/flags/remake", url.Values{"preset": {"final"}, "unflag": {"1"}}); !strings.Contains(rec.Header().Get("HX-Trigger"), "Queued 3 images in the background.") {
		t.Errorf("remake: %d %v", rec.Code, rec.Header())
	}
	order()
	fake.reqs = nil
	if n := drain(s); n != 3 {
		t.Fatalf("ran %d", n)
	}
	for i, r := range fake.reqs {
		if r.Model != "full" || r.Steps != 40 || r.GuidanceScale == nil || *r.GuidanceScale != 4 || r.NegativePrompt != "blurry" ||
			r.Seed != []int64{9, 7, 8}[i] || r.Size != "512x384" || r.Prompt != "a cook" || len(r.LoRAPaths) != 1 || r.LoRAScales[0] != 0.7 {
			t.Errorf("%d: %+v", i, r)
		}
	}
	imgs, _ = st.Images(p.ID)
	if m := imgs[0]; m.PresetName != "final" || m.Model != "full" || m.Origin != "regenerate" || m.RevisionID != a.RevisionID || m.Steps != 40 {
		t.Errorf("recorded %+v", m)
	}
	if body := must(t, c.get("/"+q), 200, `class="mstrip mc-purple"`, `<span class="mpill mc-purple">final</span>`); strings.Contains(body, `class="mname"`) {
		t.Error("coloured models named on the tiles")
	}
}

func eqInts(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Who flags an image has looked at it.
func TestFlagEndsNew(t *testing.T) {
	s, st := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "f")
	p, v, _ := newPrompt(st, f.ID, "one")
	var ids []string
	for range 3 {
		img := &store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "16x16"}
		if err := st.AddImage(img, pngBytes(t)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, itoa(img.ID))
	}
	left := func(want int) {
		t.Helper()
		if n, _ := st.UnseenTotal(); n != want {
			t.Errorf("%d new, want %d", n, want)
		}
	}
	must(t, c.act("/images/"+ids[0]+"/flag", nil), 200, "1")
	left(2)
	must(t, c.act("/images/"+ids[0]+"/flag", nil), 200, "0")
	left(2)
	must(t, c.act("/flags/set", url.Values{"id": ids[1:2], "on": {"1"}}), 200)
	left(1)
	must(t, c.act("/flags/set", url.Values{"id": ids[2:], "on": {"0"}}), 200)
	left(1)
	must(t, c.act("/new/restore", url.Values{"ids": {ids[0] + "," + ids[1]}}), 200) // the second is flagged
	left(2)
}
