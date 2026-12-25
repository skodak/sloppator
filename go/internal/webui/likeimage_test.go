package webui

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

// A new prompt from an image: generated at once, it asks for that very image again.
func TestPromptLikeImage(t *testing.T) {
	s, st := newTestServer(t)
	g := 3.5
	s.cfg().Presets = map[string]config.Preset{
		"plain":  {Model: "other"},
		"styled": {Model: "qwen", Steps: 20, LoRAs: []config.LoRA{{Path: "/l/a", Scale: 0.8}, {Path: "/l/b", Scale: 1}}}}
	s.cfg().SetDefault(config.Image, "plain")
	s.SetClient(&fakeMLX{t: t, png: pngBytes(t)})
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreateEmptyPrompt(f.ID)
	last, _ := st.CreateEmptyPrompt(f.ID)
	text := " a fox\n\n in snow \n"
	generate := func(id int64, form url.Values) {
		t.Helper()
		form.Set("text", text)
		form.Set("asap", "1")
		must(t, c.act("/prompts/"+itoa(id)+"/generate?folder="+itoa(f.ID)+"&prompt="+itoa(id), form), 200)
		drain(s)
	}
	generate(p.ID, url.Values{"preset": {"styled"}, "seeds": {"7"}, "size": {"512x640"}, "steps": {"9"}, "guidance": {"3.5"}, "negative": {"ugly"},
		"lora": {"/l/a", "/l/b"}, "scale": {"", "0.4"}})
	imgs, _ := st.Images(p.ID)
	like := func(id int64) (l likeImage) {
		t.Helper()
		if err := json.Unmarshal([]byte(must(t, c.act("/images/"+itoa(id)+"/like", nil), 200)), &l); err != nil {
			t.Fatal(err)
		}
		return l
	}
	must(t, c.get("/dlg/image/"+itoa(imgs[0].ID)+"/info"), 200, `data-like="`+itoa(imgs[0].ID)+`"`)
	l := like(imgs[0].ID)
	if l.Seed != "7" || l.Size != "512x640" || l.Advanced["steps"] != "9" || l.Advanced["guidance"] != num(g) || l.Advanced["negative"] != "ugly" ||
		len(l.Scales) != 1 || l.Scales["/l/b"] != "0.4" || l.Say != "" {
		t.Errorf("settings: %+v", l)
	}
	ps, _ := st.Prompts(f.ID)
	if len(ps) != 3 || ps[1].ID != l.Prompt || ps[2].ID != last.ID || ps[1].Latest.Text != text || ps[1].PresetName.String != "styled" {
		t.Fatalf("prompts: %+v", ps)
	}
	generate(l.Prompt, url.Values{"preset": {"styled"}, "seeds": {l.Seed}, "size": {l.Size}, "steps": {l.Advanced["steps"]}, "guidance": {l.Advanced["guidance"]},
		"negative": {l.Advanced["negative"]}, "lora": {"/l/a", "/l/b"}, "scale": {l.Scales["/l/a"], l.Scales["/l/b"]}})
	again, _ := st.Images(l.Prompt)
	if len(again) != 1 || string(again[0].Request) != string(imgs[0].Request) {
		t.Errorf("another request:\n%s\n%s", again[0].Request, imgs[0].Request)
	}

	// The model changed so that the image cannot be had again: it says so.
	s.cfg().Presets["styled"] = config.Preset{Model: "qwen", NegativePrompt: "x", LoRAs: []config.LoRA{{Path: "/l/c", Scale: 1}}}
	if l := like(imgs[0].ID); !strings.Contains(l.Say, "Not kept: the LoRAs.") {
		t.Errorf("says %q", l.Say)
	}
	delete(s.cfg().Presets, "styled")
	l = like(imgs[0].ID)
	if np, _ := st.Prompt(l.Prompt); np.PresetName.Valid || !strings.Contains(l.Say, "styled is not in Settings") {
		t.Errorf("model %v, says %q", np.PresetName, l.Say)
	}

	// Not of an edit: its text does not describe the picture.
	must(t, c.act("/images/"+itoa(imgs[0].ID)+"/edit", url.Values{"folder": {itoa(f.ID)}}), 204)
	ps, _ = st.Prompts(f.ID)
	e := ps[len(ps)-1]
	v, _, _ := st.SaveText(e.ID, "Add a hat.", "edit", "")
	hat := store.Image{PromptID: e.ID, RevisionID: v.ID, Origin: "edit", Prompt: v.Text, Size: "16x16", Request: []byte("{}")}
	if err := st.AddImage(&hat, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	must(t, c.act("/images/"+itoa(hat.ID)+"/like", nil), 400)
	must(t, c.act("/images/999/like", nil), 404)
}
