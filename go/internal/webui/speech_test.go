package webui

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/clip"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

func TestSpeech(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}, "koko": {Media: config.Speech, Model: "x/Kokoro-82M"}, "ming": {Media: config.Speech, Model: "x/Ming-3.0-tts-0.5B-8bit"},
		"clone": {Media: config.Speech, Model: "x/Qwen3-TTS-12Hz-1.7B-Base"}}
	s.cfg().Defaults = map[string]string{config.Speech: "koko"}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	f, _ := st.CreateFolder(0, "F")
	folder := "?folder=" + itoa(f.ID)
	must(t, c.get("/"+folder), 200, "Add speech prompt")
	c.act("/prompts", url.Values{"folder": {itoa(f.ID)}, "media": {"speech"}})
	ps, _ := st.Prompts(f.ID)
	if len(ps) != 1 || !ps[0].Speech() {
		t.Fatalf("%+v", ps)
	}
	pid := itoa(ps[0].ID)
	q, path := folder+"&prompt="+pid, "/parts/"+partOf(pid)
	page := must(t, c.get("/"+q), 200, "Speech:", `<option value="af_heart" selected>Heart, woman`, "British English", `id="sources"`, "No recordings yet.")
	for _, no := range []string{`name="seconds"`, `name="steps"`, `name="language"`, `id="lyrics-`, `id="aibar"`} {
		if strings.Contains(page, no) {
			t.Errorf("a speech prompt has %s", no)
		}
	}
	const text = "Good evening.\n\nThe  biscuits are gone."
	gen := func(v url.Values) url.Values {
		v.Set("text", text)
		v.Set("seeds", "7")
		return v
	}
	must(t, c.act(path+"/generate"+q, gen(url.Values{"voice": {"bm_george"}})), 200)
	drain(s)
	if r := fake.sounds[0]; r.Kind != mlx.KindSpeech || r.Input != text || r.Prompt != "" || r.Voice != "bm_george" || r.Seconds != 0 || r.Steps != 0 || r.RefAudio != "" || r.Seed != 7 {
		t.Fatalf("%+v", r)
	}
	must(t, c.get("/?queue=1"), 200, "koko George seed 7")
	imgs, _ := st.Images(ps[0].ID)
	george := imgs[0]
	if george.Media != store.MediaSpeech || !george.Audio() {
		t.Fatalf("%+v", george)
	}
	must(t, c.get("/"+q), 200, `<option value="bm_george" selected>`, "Copy this recording to an archive")
	must(t, c.get("/dlg/image/"+itoa(george.ID)+"/info"), 200, "George, man, British English")

	// The voice of it for a model that can copy. Kokoro cannot, and goes on with its own.
	must(t, c.get(path+"/sources"), 200, "copied from the first 20 seconds", `"image":"`+itoa(george.ID)+`"`)
	if body := c.get(path + "/sources").Body.String(); strings.Contains(body, "data-aifile") {
		t.Error("a file from outside is offered")
	}
	must(t, c.act(path+"/sources", url.Values{"image": {itoa(george.ID)}, "stay": {"1"}}), 204)
	xs, _ := st.Sources(ps[0].Part)
	if len(xs) != 1 || !xs[0].Used() || !xs[0].Audio() {
		t.Fatalf("%+v", xs)
	}
	must(t, c.get("/"+q), 200, `name="voice"`, `data-use="sound"`)
	must(t, c.act("/prompts/"+pid+"/preset"+q, url.Values{"preset": {"clone"}}), 200, "Copied voice")
	page = must(t, c.get("/"+q), 200, `data-use="sound"`, `"was":"copyvoice"`)
	if strings.Contains(page, `name="voice"`) {
		t.Error("a voice to choose beside a copied one")
	}
	must(t, c.act(path+"/generate"+q, gen(url.Values{"preset": {"clone"}})), 200)
	drain(s)
	if len(fake.sounds) != 1 { // the fake makes sounds of no length for speech: too short to copy
		t.Fatalf("%+v", fake.sounds)
	}
	fake.speech = 3
	must(t, c.act(path+"/generate"+q, gen(url.Values{"preset": {"koko"}, "voice": {"af_sky"}})), 400, "cannot copy a voice")
	must(t, c.act("/sources/"+itoa(xs[0].ID)+"/use"+q, url.Values{"use": {"sound"}, "on": {"0"}}), 204)
	must(t, c.act(path+"/generate"+q, gen(url.Values{"preset": {"koko"}, "voice": {"af_sky"}})), 200)
	drain(s)
	imgs, _ = st.Images(ps[0].ID)
	must(t, c.act(path+"/sources", url.Values{"image": {itoa(imgs[0].ID)}, "stay": {"1"}}), 204)
	if xs, _ = st.Sources(ps[0].Part); len(xs) != 2 || xs[0].Used() || !xs[1].Used() {
		t.Fatalf("one voice at a time: %+v", xs)
	}
	must(t, c.act(path+"/generate"+q, gen(url.Values{"preset": {"clone"}})), 200)
	drain(s)
	r := fake.sounds[len(fake.sounds)-1]
	wav, _ := base64.StdEncoding.DecodeString(r.RefAudio)
	if pcm, rate, ch, err := clip.ReadWAV(wav); err != nil || rate != 24000 || ch != 1 || len(pcm) != 3*24000*2 || r.Voice != "" {
		t.Fatalf("%v %d %d %d %+v", err, rate, ch, len(pcm), r.Voice)
	}
	imgs, _ = st.Images(ps[0].ID)
	copied := imgs[0]
	if strings.Contains(string(copied.Request), "UklGR") || mlx.SoundSource(copied.Request) != xs[1].ID || copied.SourceID.Int64 != xs[1].ID || copied.Lineage.Of(xs[1].ID) == nil {
		t.Errorf("%s %+v", copied.Request, copied.Lineage)
	}
	must(t, c.get("/dlg/image/"+itoa(copied.ID)+"/info"), 200, "Voice copied from")
	must(t, c.get("/images/"+itoa(copied.ID)+"/like"), 200, "Voice", "Tick one to copy its voice")
	rec := c.act("/images/"+itoa(copied.ID)+"/like", url.Values{"take": {"s" + itoa(xs[1].ID)}})
	var like likeImage
	if err := json.Unmarshal(rec.Body.Bytes(), &like); err != nil || like.Seed != "7" {
		t.Fatal(err, rec.Body)
	}
	if fs, _ := st.Sources(like.Part); len(fs) != 1 || !fs[0].Used() {
		t.Errorf("fork %+v", fs)
	}

	// Without one marked: its own voice. Images are no voices.
	must(t, c.act("/sources/"+itoa(xs[1].ID)+"/use"+q, url.Values{"use": {"sound"}, "on": {"0"}}), 204)
	must(t, c.act(path+"/generate"+q, gen(url.Values{"preset": {"clone"}})), 200)
	drain(s)
	if r := fake.sounds[len(fake.sounds)-1]; r.RefAudio != "" || r.Voice != "" {
		t.Errorf("%+v", r.Voice)
	}
	if _, err := st.AddSource(ps[0].Part, pngBytes(t), "possum", 0, store.Lineage{}); err == nil {
		t.Error("the voice of a picture")
	}
	must(t, c.act(path+"/generate"+q, gen(url.Values{"preset": {"ming"}, "voice": {"UK_George"}})), 200)
	drain(s)
	if r := fake.sounds[len(fake.sounds)-1]; r.Voice != "UK_George" {
		t.Errorf("%+v", r)
	}
	// Each model goes on with its own last voice.
	must(t, c.act("/prompts/"+pid+"/preset"+q, url.Values{"preset": {"koko"}, "voice": {"UK_George"}}), 200, `<option value="af_sky" selected>`)
	must(t, c.act("/prompts/"+pid+"/preset"+q, url.Values{"preset": {"ming"}, "voice": {"af_sky"}}), 200, `<option value="UK_George" selected>`)
	// The voice of somebody in a video.
	s.cfg().Presets["film"] = config.Preset{Media: config.Video, Model: "x/LTX-2.5"}
	s.cfg().Defaults[config.Video] = "film"
	c.act("/prompts", url.Values{"folder": {itoa(f.ID)}, "media": {"video"}})
	ps, _ = st.Prompts(f.ID)
	film := ps[slices.IndexFunc(ps, func(p store.PromptSummary) bool { return p.Video() })]
	must(t, c.act("/parts/"+partOf(itoa(film.ID))+"/generate"+folder+"&prompt="+itoa(film.ID), url.Values{"text": {"A possum talks."}, "seeds": {"1"}, "size": {"768x448"}, "seconds": {"2"}}), 200)
	drain(s)
	films, _ := st.Images(film.ID)
	if len(films) != 1 {
		t.Fatal("no video")
	}
	must(t, c.act(path+"/sources", url.Values{"image": {itoa(films[0].ID)}, "stay": {"1"}}), 204)
	must(t, c.act(path+"/generate"+q, gen(url.Values{"preset": {"clone"}})), 200)
	drain(s)
	wav, _ = base64.StdEncoding.DecodeString(fake.sounds[len(fake.sounds)-1].RefAudio)
	if pcm, rate, ch, err := clip.ReadWAV(wav); err != nil || rate != 24000 || ch != 1 || len(pcm) < 24000*2 {
		t.Fatalf("%v %d %d %d", err, rate, ch, len(pcm))
	}
	xs, _ = st.Sources(partID(xs[0].PromptID))
	must(t, c.get("/"+q+"&image="+itoa(xs[len(xs)-1].ID)), 200)
	if r, err := store.Examine(st.Dir, func(string) bool { return true }); err != nil || len(r.Problems) > 0 {
		t.Errorf("doctor: %v %+v", err, r)
	}
}
