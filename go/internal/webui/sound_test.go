package webui

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/skodak/sloppator/go/internal/clip"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

func TestSound(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	f, _ := st.CreateFolder(0, "F")
	folder := "?folder=" + itoa(f.ID)
	there := func(file string) bool {
		_, err := os.Stat(filepath.Join(st.Dir, filepath.FromSlash(file)))
		return err == nil
	}

	if body := must(t, c.get("/"+folder), 200, "Add image prompt"); strings.Contains(body, "Add sound prompt") {
		t.Error("an audio prompt without a model for it")
	}
	s.models.info = mlx.Info{Models: []mlx.Model{{ID: "x/Stable-Audio-3-Small-SFX-MLX-Serve", Kind: mlx.KindSound}, {ID: "qwen", Kind: mlx.KindImage}}}
	s.models.at, s.models.endpoint, s.models.key = time.Now(), s.cfg().Endpoint, s.cfg().APIKey
	must(t, c.get("/?settings=server"), 200, "Models for sound effects")
	if rec := c.act("/settings/preset/new?settings=server", url.Values{"model": {"x/Stable-Audio-3-Small-SFX-MLX-Serve"}}); rec.Code >= 300 {
		t.Fatalf("+ Use: %d %s", rec.Code, rec.Body)
	}
	const name = "Stable Audio 3 Small SFX"
	if p := s.cfg().Presets[name]; p.Media != config.Audio || p.WorksLike() != config.StableAudio {
		t.Fatalf("preset %+v of %v", p, s.cfg().Presets)
	}
	s.cfg().Web.Listen = "" // read again from the file
	page := must(t, c.get("/?settings=preset&preset="+url.QueryEscape(name)), 200, "Sound model preset", `name="steps"`)
	if strings.Contains(page, `name="guidance"`) || strings.Contains(page, "Add LoRA") {
		t.Error("the page of an audio preset has only steps")
	}

	must(t, c.get("/"+folder), 200, "Add sound prompt")
	c.act("/prompts", url.Values{"folder": {itoa(f.ID)}, "media": {"audio"}})
	ps, _ := st.Prompts(f.ID)
	if len(ps) != 1 || !ps[0].Audio() {
		t.Fatalf("prompts %+v", ps)
	}
	pid := itoa(ps[0].ID)
	q := folder + "&prompt=" + pid
	page = must(t, c.get("/"+q), 200, "Sound:", `<option value="10" selected>10 s`, `<option selected>4</option>`, name+" (inherited)", "No sounds yet.", `name="steps"`)
	for _, no := range []string{`id="aibar"`, `name="guidance"`, `name="size"`, `id="sources"`, "Needs a lot of memory"} {
		if strings.Contains(page, no) {
			t.Errorf("an audio prompt has %s", no)
		}
	}
	must(t, c.act("/prompts/"+pid+"/preset"+q, url.Values{"preset": {""}, "seconds": {"30"}}), 200, `<option value="30" selected>`)

	const text = "A possum hisses.\n It climbs."
	v := url.Values{"text": {text}, "seconds": {"121"}, "asap": {"1"}, "seeds": {"7, 8"}, "steps": {"12"}}
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, v), 400)
	v.Set("seconds", "2")
	if rec := c.act("/parts/"+partOf(pid)+"/generate"+q, v); rec.Code != 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "Queued 2 sounds") {
		t.Fatalf("%d %s %v", rec.Code, rec.Body, rec.Header())
	}
	drain(s)
	if len(fake.sounds) != 2 {
		t.Fatalf("requests %+v", fake.sounds)
	}
	if r := fake.sounds[0]; r.Model != "x/Stable-Audio-3-Small-SFX-MLX-Serve" || r.Seconds != 2 || r.Seed != 7 || r.Steps != 12 || r.Prompt != text {
		t.Errorf("sent %+v", r)
	}
	imgs, _ := st.Images(ps[0].ID)
	if len(imgs) != 2 {
		jobs, _ := st.RecentJobs(5)
		t.Fatalf("no sounds: %+v", jobs)
	}
	img := imgs[1]
	if !img.Audio() || img.Size != "" || img.Length != 2*time.Second || strings.Contains(string(img.Request), "stream") || !strings.HasSuffix(img.File, ".flac") {
		t.Errorf("stored %+v %s", img, img.Request)
	}
	rec := c.get("/aud/" + img.UUID)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "audio/flac" {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	if pcm, rate, ch, err := clip.ReadFLAC(rec.Body.Bytes()); err != nil || rate != 8000 || ch != 2 || len(pcm) != 64000 {
		t.Error("the file:", err, rate, ch, len(pcm))
	}
	at := q + "&image=" + itoa(img.ID)
	page = must(t, c.get("/"+at), 200, `src="/aud/`+img.UUID, `data-wave=`, "data-sound", "<span>2 s</span>", "12 steps", `<option value="2" selected>`, "seed 7", "Copy this sound to an archive")
	for _, no := range []string{"/redraw", "/edit\"", "/continue\"", "data-film", "data-show=", "/collect?", "/start-video"} {
		if strings.Contains(page, no) {
			t.Errorf("the page of a sound has %s", no)
		}
	}
	must(t, c.get("/dlg/image/"+itoa(img.ID)+"/info"), 200, "Length", "2.0 s, 8 kHz", "Steps")
	must(t, c.get("/"+folder+"&all"), 200, `class="ptile tape"`)

	// Refused where only an image makes sense.
	must(t, c.get("/dlg/image/"+itoa(img.ID)+"/redraw"), 400)
	must(t, c.act("/images/"+itoa(img.ID)+"/edit", url.Values{"folder": {itoa(f.ID)}}), 400)
	must(t, c.get("/collect"+at+"&id="+itoa(img.ID)), 400)
	if _, err := st.SourceFromImage(ps[0].Part, img.ID, 0); err == nil {
		t.Error("a sound was made from something")
	}
	pic, _ := st.CreatePromptFor(f.ID, store.MediaImage)
	if _, err := st.SourceFromImage(pic.Part, img.ID, 0); err == nil {
		t.Error("a sound went into the source media of an image")
	}

	// Fork: the same seed, length and steps.
	must(t, c.get("/images/"+itoa(img.ID)+"/like"), 200, "Create prompt")
	rec = c.act("/images/"+itoa(img.ID)+"/like", nil)
	var like likeImage
	if err := json.Unmarshal(rec.Body.Bytes(), &like); err != nil || like.Seed != "7" || like.Seconds != 2 || like.Size != "" || like.Advanced["steps"] != "12" || like.Say != "" {
		t.Errorf("%v %+v %s", err, like, rec.Body)
	}
	if p, _ := st.Prompt(promptOf(like.Part)); !p.Audio() {
		t.Errorf("fork %+v", p)
	}

	// A copy in an archive, and from there among the source media of a video that follows it.
	a, _ := st.CreateArchive(f.ID, "Keep")
	must(t, c.act("/archive-copy", url.Values{"id": {itoa(img.ID)}, "archive": {itoa(a.ID)}}), 204)
	files, _ := st.ArchiveFiles(a.ID)
	if len(files) != 1 || !files[0].Audio() || files[0].Length != 2*time.Second || !there(files[0].File) || files[0].Origin().Seed != 7 {
		t.Fatalf("%+v", files)
	}
	must(t, c.get("/"+folder+"&archive="+itoa(a.ID)), 200, `src="/aud/`+files[0].UUID, "data-sound")
	err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		return c.Update(func(n *config.Config) error {
			n.Presets["film"] = config.Preset{Media: config.Video, Model: "x/LTX-2.5", Family: config.MiniMaxRefs}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	film, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	x, err := st.SourceFromItem(film.Part, files[0].ID, 0)
	if err != nil || !x.Audio() || x.Use.As != store.AsSound || !there(x.File) {
		t.Fatalf("%v %+v", err, x)
	}
	if _, err := st.SourceFromImage(film.Part, img.ID, 0); err != nil {
		t.Fatal(err)
	}
	fq := folder + "&prompt=" + itoa(film.ID)
	must(t, c.get("/"+fq+"&source="+itoa(x.ID)), 200, `src="/aud/`+x.UUID, "&lt;Audio 1&gt;", "&lt;Audio 2&gt;")
	fv := url.Values{"text": {"It hisses as in <Audio 1>."}, "seconds": {"2"}, "seeds": {"1"}}
	must(t, c.act("/parts/"+partOf(itoa(film.ID))+"/generate"+fq, fv), 400) // a sound alone is not enough
	if _, err := st.AddSource(film.Part, pngBytes(t), "possum", 0, store.Lineage{}); err != nil {
		t.Fatal(err)
	}
	must(t, c.act("/parts/"+partOf(itoa(film.ID))+"/generate"+fq, fv), 200)
	drain(s)
	if len(fake.films) != 1 || len(fake.films[0].RefAudios) != 2 || len(fake.films[0].Refs) != 1 || fake.films[0].First != "" {
		t.Fatalf("%+v", fake.films)
	}
	must(t, c.act("/sources/"+itoa(x.ID)+"/use"+fq, url.Values{"use": {"sound"}, "on": {"0"}}), 204)
	if x, _ = st.Source(x.ID); x.Used() {
		t.Error("still used")
	}

	// Deleted with all its files, and back.
	rec = c.act("/images/delete"+q, url.Values{"id": {itoa(img.ID)}})
	page = must(t, rec, 200, "Sound deleted.")
	if there(img.File) || there(img.PNG()) {
		t.Error("files stayed")
	}
	_, token, _ := strings.Cut(page, `hx-post="/undo/`)
	token, _, _ = strings.Cut(token, `"`)
	must(t, c.act("/undo/"+token, nil), 200)
	if !there(img.File) || !there(img.PNG()) || !there(store.ThumbFile(img.File)) {
		t.Error("not all is back")
	}
	if r, err := store.Examine(st.Dir, func(string) bool { return true }); err != nil || len(r.Problems) > 0 {
		t.Errorf("doctor: %v %+v", err, r)
	}
}
