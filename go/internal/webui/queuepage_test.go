package webui

import (
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
)

func TestMarked(t *testing.T) {
	s, st := newTestServer(t)
	fake := &fakeMLX{png: pngBytes(t)}
	s.runner.client = fake
	g := 4.0
	s.cfg().Configs = map[string]config.Preset{
		"draft": {Model: "turbo", Steps: 8, LoRAs: []config.LoRA{{Path: "/a", Scale: 0.7}}, Color: "teal"},
		"final": {Model: "full", Steps: 40, GuidanceScale: &g, NegativePrompt: "blurry", Color: "purple"},
	}
	s.cfg().Default = "draft"
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "f")
	p, _, _ := st.CreatePrompt(f.ID, "a cook", "edit")
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	must(t, c.act("/prompts/"+itoa(p.ID)+"/generate"+q, url.Values{"text": {"a cook"}, "config": {"draft"}, "seeds": {"7, 8"}, "size": {"512x384"}}), 200)
	drain(s)
	imgs, _ := st.Images(p.ID)
	a, b := imgs[1], imgs[0]

	// The strip has the boxes and the colour of the model.
	must(t, c.get("/"+q), 200, `class="mstrip mc-teal"`, `<i class="mark" data-mark="`+itoa(a.ID)+`"`)
	must(t, c.act("/images/"+itoa(a.ID)+"/mark", nil), 200, "1")
	must(t, c.act("/images/"+itoa(b.ID)+"/mark", nil), 200, "1")
	must(t, c.act("/images/"+itoa(b.ID)+"/mark", nil), 200, "0")
	must(t, c.act("/images/"+itoa(b.ID)+"/mark", nil), 200, "1")
	must(t, c.get("/"+q), 200, `<i class="mark on" data-mark="`+itoa(a.ID)+`"`)
	must(t, c.get("/col/status"), 200, `title="2 flagged to be made again later"><i class="flagi" aria-hidden="true"></i>2</span>`)
	if n := drain(s); n != 0 {
		t.Fatalf("marked ones ran: %d", n)
	}

	// Deleting an image takes its mark along; Undo brings it back.
	undo, err := st.DeleteImage(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := st.MarkedCount(); n != 1 {
		t.Errorf("after delete %d", n)
	}
	if err := st.UndoDelete(undo); err != nil {
		t.Fatal(err)
	}
	if m, _ := st.MarkedIn(p.ID); !m[a.ID] || !m[b.ID] {
		t.Errorf("after undo %v", m)
	}
	if _, err := st.StartMarked(""); err == nil {
		t.Error("started without a model")
	}

	// The queue page.
	must(t, c.get("/?queue=now"), 200, `id="qlist"`, "Nothing waiting.")
	must(t, c.get("/?queue=flagged"), 200, "Start 2 images", `data-remember="mig.marked"`, `<option>final</option>`, `href="/?folder=`+itoa(f.ID)+`&amp;image=`)
	if rec := c.act("/queue/marked/start", url.Values{"config": {"nope"}}); rec.Code != 400 {
		t.Errorf("unknown model: %d", rec.Code)
	}
	if rec := c.act("/queue/marked/start", url.Values{"config": {"final"}}); !strings.Contains(rec.Header().Get("HX-Trigger"), "Queued 2 images in the background.") {
		t.Errorf("start: %d %v", rec.Code, rec.Header())
	}
	must(t, c.get("/col/marked?queue=flagged"), 200, "Nothing flagged.")
	fake.reqs = nil
	if n := drain(s); n != 2 {
		t.Fatalf("ran %d", n)
	}
	for i, r := range fake.reqs {
		if r.Model != "full" || r.Steps != 40 || r.GuidanceScale == nil || *r.GuidanceScale != 4 || r.NegativePrompt != "blurry" ||
			r.Seed != []int64{7, 8}[i] || r.Size != "512x384" || r.Prompt != "a cook" || len(r.LoRAPaths) != 1 || r.LoRAScales[0] != 0.7 {
			t.Errorf("%d: %+v", i, r)
		}
	}
	imgs, _ = st.Images(p.ID)
	if m := imgs[0]; m.ConfigName != "final" || m.Model != "full" || m.Origin != "replay" || m.VersionID != a.VersionID || m.Steps != 40 {
		t.Errorf("recorded %+v", m)
	}
	must(t, c.get("/"+q), 200, `class="mstrip mc-purple"`)
}
