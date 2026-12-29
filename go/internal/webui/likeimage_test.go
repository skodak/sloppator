package webui

import (
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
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
		must(t, c.act("/parts/"+partOf(itoa(id))+"/generate?folder="+itoa(f.ID)+"&prompt="+itoa(id), form), 200)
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
	must(t, c.get("/dlg/image/"+itoa(imgs[0].ID)+"/info"), 200, `hx-get="/images/`+itoa(imgs[0].ID)+`/like"`)
	l := like(imgs[0].ID)
	if l.Seed != "7" || l.Size != "512x640" || l.Advanced["steps"] != "9" || l.Advanced["guidance"] != num(g) || l.Advanced["negative"] != "ugly" ||
		len(l.Scales) != 1 || l.Scales["/l/b"] != "0.4" || l.Say != "" {
		t.Errorf("settings: %+v", l)
	}
	ps, _ := st.Prompts(f.ID)
	if len(ps) != 3 || ps[1].ID != promptOf(l.Part) || ps[2].ID != last.ID || ps[1].Latest.Text != text || ps[1].PresetName.String != "styled" {
		t.Fatalf("prompts: %+v", ps)
	}
	generate(promptOf(l.Part), url.Values{"preset": {"styled"}, "seeds": {l.Seed}, "size": {l.Size}, "steps": {l.Advanced["steps"]}, "guidance": {l.Advanced["guidance"]},
		"negative": {l.Advanced["negative"]}, "lora": {"/l/a", "/l/b"}, "scale": {l.Scales["/l/a"], l.Scales["/l/b"]}})
	again, _ := st.Images(promptOf(l.Part))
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
	if np, _ := st.Prompt(promptOf(l.Part)); np.PresetName.Valid || !strings.Contains(l.Say, "styled is not in Settings") {
		t.Errorf("model %v, says %q", np.PresetName, l.Say)
	}

	must(t, c.act("/images/999/like", nil), 404)
}

// What a new prompt takes along: ticked are the sources an image was made from, others and results can be added.
func TestPromptLikeEdit(t *testing.T) {
	s, st := newTestServer(t)
	s.cfg().Presets = map[string]config.Preset{"qwen": {Model: "x/Qwen-Image-2.1"}}
	s.cfg().SetDefault(config.Image, "qwen")
	s.SetClient(&fakeMLX{t: t, png: pngBytes(t)})
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreateEmptyPrompt(f.ID)
	var ids []string
	for i := range 3 {
		x, err := st.AddSource(p.Part, pngBytes(t), "file "+itoa(int64(i)), 0, store.Lineage{})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, itoa(x.ID))
	}
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	must(t, c.act("/sources/"+ids[2]+"/use", url.Values{"use": {"picture"}, "on": {"0"}}), 204)
	must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, url.Values{"text": {"The hat from <Picture 2>."}, "seeds": {"5"}}), 200)
	drain(s)
	imgs, _ := st.Images(p.ID)
	img := itoa(imgs[0].ID)
	page := must(t, c.get("/images/"+img+"/like"), 200, `value="s`+ids[0]+`" checked`, `value="s`+ids[1]+`" checked`, `value="s`+ids[2]+`" auto`, `value="i`+img+`" auto`, "&lt;Picture 2&gt;")
	if strings.Contains(page, "deleted") {
		t.Error("something is gone")
	}
	like := func(takes ...string) (store.Prompt, store.Sources) {
		t.Helper()
		var l likeImage
		if err := json.Unmarshal([]byte(must(t, c.act("/images/"+img+"/like", url.Values{"take": takes}), 200)), &l); err != nil {
			t.Fatal(err)
		}
		if l.Seed != "5" {
			t.Errorf("%+v", l)
		}
		np, err := st.Prompt(promptOf(l.Part))
		if err != nil {
			t.Fatal(err)
		}
		all, _ := st.Sources(np.Part)
		return np, all
	}
	// The order of the names stays, whatever the order now.
	id, _ := strconv.ParseInt(ids[1], 10, 64)
	if err := st.MoveSource(id, 0); err != nil {
		t.Fatal(err)
	}
	np, all := like("s"+ids[1], "s"+ids[0], "i"+img)
	if !np.Edits() || len(all) != 3 || all[0].Name != "file 0" || all[1].Name != "file 1" || all[2].Lineage.Origin.Drip != imgs[0].ID || len(all.Pictures()) != 3 {
		t.Errorf("%+v", all)
	}
	if np, all = like(); np.Edits() || len(all) != 0 {
		t.Errorf("nothing ticked: %+v", all)
	}
	// A foreign or invented key is nothing.
	if _, all = like("s999", "i999", "x", "s"+ids[2]); len(all) != 1 || !all[0].Used() {
		t.Errorf("%+v", all)
	}
	if _, err := st.DeleteSource(id); err != nil {
		t.Fatal(err)
	}
	must(t, c.get("/images/"+img+"/like"), 200, "One of them is deleted.")
}

// From a revision, also when nothing was made from it yet.
func TestPromptLikeRevision(t *testing.T) {
	s, st := newTestServer(t)
	s.cfg().Presets = map[string]config.Preset{"ltx": {Model: "x/LTX-2.5", Media: config.Video}}
	s.cfg().SetDefault(config.Video, "ltx")
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	old, _, err := st.SaveText(p.Part, " A possum\n climbs. ", "edit", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.SaveText(p.Part, "Something else", "edit", ""); err != nil {
		t.Fatal(err)
	}
	path := "/revisions/" + itoa(old.ID) + "/like"
	like := func(takes ...string) (store.PromptSummary, store.Sources) {
		t.Helper()
		var l likeImage
		if err := json.Unmarshal([]byte(must(t, c.act(path, url.Values{"take": takes}), 200)), &l); err != nil {
			t.Fatal(err)
		}
		ps, _ := st.Prompts(f.ID)
		if ps[1].ID != promptOf(l.Part) || l.Seed != "" {
			t.Fatalf("%+v", l)
		}
		all, _ := st.Sources(l.Part)
		return ps[1], all
	}
	must(t, c.get("/?folder="+itoa(f.ID)+"&prompt="+itoa(p.ID)+"&diff="+itoa(old.ID)), 200, `hx-get="`+path+`"`)
	if page := must(t, c.get(path), 200, "the text of rev1"); strings.Contains(page, "History") || strings.Contains(page, "Tick") {
		t.Error("offers what is not there")
	}
	if np, all := like(); np.Latest.Text != old.Text || np.Latest.Note != "copy of #"+itoa(p.ID)+" rev1" || !np.Video() || len(all) != 0 {
		t.Errorf("%+v %+v", np.Latest, all)
	}
	var keys []string
	for i := range 3 {
		x, err := st.AddSource(p.Part, pngBytes(t), "file "+itoa(int64(i)), 0, store.Lineage{})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetUse(x.Part, x.ID, store.Use{As: []string{store.AsPicture, store.AsPicture, ""}[i]}); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, "s"+itoa(x.ID))
	}
	if page := must(t, c.get(path), 200, `value="`+keys[0]+`"`); strings.Contains(page, keys[0]+`" checked`) {
		t.Error("ticked what the revision does not use")
	}
	if _, err := st.DB.Exec(`UPDATE prompt_revisions SET usesjson = NULL WHERE id = ?`, old.ID); err != nil { // not known: the marks of now
		t.Fatal(err)
	}
	must(t, c.get(path), 200, `value="`+keys[0]+`" checked`, `value="`+keys[1]+`" checked`, `value="`+keys[2]+`" auto`, ">Start<", ">End<")
	if _, all := like(keys...); len(all) != 3 || all.First().Name != "file 0" || all.Last().Name != "file 1" || all[2].Used() {
		t.Errorf("%+v", all)
	}
	// Without the start an empty place says that there is none.
	if _, all := like(keys[1]); len(all) != 2 || !all[0].Empty() || !all[0].Used() || all.Last() == nil || all.Last().Name != "file 1" {
		t.Errorf("%+v", all)
	}
	must(t, c.get("/revisions/999/like"), 404)
}

// A video: with what it began with, or going on from one of the history.
func TestPromptLikeVideo(t *testing.T) {
	s, st := newTestServer(t)
	s.cfg().Presets = map[string]config.Preset{"ltx": {Model: "x/LTX-2.5", Media: config.Video}, "refs": {Model: "x/LTX", Media: config.Video, Family: config.MiniMaxRefs}}
	s.cfg().SetDefault(config.Video, "ltx")
	s.SetClient(&fakeMLX{t: t, png: pngBytes(t)})
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	pic, err := st.AddSource(p.Part, pngBytes(t), "a", 0, store.Lineage{})
	if err != nil {
		t.Fatal(err)
	}
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	generate := func(form url.Values) store.Image {
		t.Helper()
		form.Set("text", "A possum climbs.")
		form.Set("seconds", "3")
		must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, form), 200)
		drain(s)
		imgs, _ := st.Images(p.ID)
		return imgs[0]
	}
	like := func(img store.Image, takes ...string) (l likeImage, all store.Sources) {
		t.Helper()
		if err := json.Unmarshal([]byte(must(t, c.act("/images/"+itoa(img.ID)+"/like", url.Values{"take": takes}), 200)), &l); err != nil {
			t.Fatal(err)
		}
		all, _ = st.Sources(l.Part)
		return l, all
	}
	film := generate(url.Values{"mode": {"two_stage"}})
	if strings.Contains(must(t, c.get("/"+q+"&image="+itoa(film.ID)), 200), `hx-get="/images/`+itoa(film.ID)+`/like"`) {
		t.Error("a fork icon on the stage")
	}
	must(t, c.get("/dlg/image/"+itoa(film.ID)+"/info"), 200, `hx-get="/images/`+itoa(film.ID)+`/like"`)
	must(t, c.get("/images/"+itoa(film.ID)+"/like"), 200, `value="s`+itoa(pic.ID)+`" checked`, ">Start<", "This one", "To go on from a video")
	l, all := like(film, "s"+itoa(pic.ID))
	if l.Seconds != 3 || l.Advanced["mode"] != "two_stage" || l.Say != "" || len(all) != 1 || !all[0].Used() {
		t.Errorf("%+v %+v", l, all)
	}
	// Going on: the video is there instead of the image.
	_, all = like(film, "s"+itoa(pic.ID), "i"+itoa(film.ID))
	if len(all) != 2 || !all[0].Used() || all[1].Used() || !all[0].Video() || all[0].Use.Frame != 73-store.Overlap {
		t.Errorf("%+v", all)
	}
	// A deleted source is found again by what it was a copy of, with its frame.
	if err := st.SetUse(pic.Part, pic.ID, store.Use{}); err != nil {
		t.Fatal(err)
	}
	x, err := st.SourceFromImage(p.Part, film.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if x, err = st.SetFrame(x.Part, x.ID, 20, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	next := generate(url.Values{})
	if _, all = like(next, "s"+itoa(x.ID)); len(all) != 1 || all[0].Use.Frame != 20 || !st.HasFrame(all[0]) {
		t.Errorf("%+v", all)
	}
	if _, err := st.DeleteSource(x.ID); err != nil {
		t.Fatal(err)
	}
	must(t, c.get("/images/"+itoa(next.ID)+"/like"), 200, `value="i`+itoa(film.ID)+`" checked`, "Frame 20 of a video")
	if _, all = like(next, "i"+itoa(film.ID)); len(all) != 1 || all[0].Use.Frame != 20 || !all[0].Used() {
		t.Errorf("%+v", all)
	}
	// The same with what a video only ends with, and its details tell it; it goes on from nothing.
	if _, err = st.AddEmpty(p.Part); err == nil {
		x, err = st.SourceFromImage(p.Part, film.ID, 0)
	}
	if err == nil {
		x, err = st.SetFrame(x.Part, x.ID, 20, pngBytes(t))
	}
	if err != nil {
		t.Fatal(err)
	}
	end := generate(url.Values{})
	if _, err := st.DeleteSource(x.ID); err != nil {
		t.Fatal(err)
	}
	if _, all = like(end, "i"+itoa(film.ID)); len(all) != 2 || !all[0].Empty() || all[1].Use.Frame != 20 || all.Last() == nil {
		t.Errorf("%+v", all)
	}
	if cut := cutFrom(end); cut != nil {
		t.Errorf("goes on from %+v", cut)
	}
	a, err := st.CreateArchive(f.ID, "A")
	if err != nil {
		t.Fatal(err)
	}
	item, err := st.CopyToArchive(a.ID, end)
	if err != nil {
		t.Fatal(err)
	}
	must(t, c.get("/archive-files/"+itoa(item.ID)+"/info"), 200, "Ends with")
	// One that follows: each as it was used.
	if err := st.SetPromptPreset(p.ID, "refs"); err != nil {
		t.Fatal(err)
	}
	for _, as := range []string{store.AsSound, store.AsVideo} {
		x, err := st.SourceFromImage(p.Part, film.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetUse(x.Part, x.ID, store.Use{As: as, Frame: 9}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AddSource(p.Part, pngBytes(t), "b", 0, store.Lineage{}); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"text": {"x"}, "seconds": {"3"}}
	must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, form), 400, "<Picture 1> is still empty")
	all, _ = st.Sources(p.Part)
	if _, err := st.DeleteSource(all[slices.IndexFunc(all, store.Source.Empty)].ID); err != nil {
		t.Fatal(err)
	}
	made := generate(url.Values{"detail": {"max"}})
	must(t, c.get("/images/"+itoa(made.ID)+"/like"), 200, "&lt;Picture 1&gt;", "&lt;Video 1&gt;", "&lt;Audio 1&gt;")
	d, err := s.likeOf(made)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, it := range d.Used {
		keys = append(keys, it.Key)
	}
	l, all = like(made, keys...)
	if len(all) != 3 || all[0].Video() || all[1].Use.As != store.AsVideo || all[2].Use.As != store.AsSound || all[2].Use.Frame != 9 || l.Advanced["detail"] != "max" {
		t.Errorf("%+v %+v", l, all)
	}
}
