package webui

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

func TestMusic(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}, "ace": {Media: config.Music, Model: "x/ACE-Step-1.5"}, "heart": {Media: config.Music, Model: "x/HeartMuLa-3B"},
		"sfx": {Media: config.Audio, Model: "x/Stable-Audio-3"}}
	s.cfg().Defaults = map[string]string{config.Music: "ace"}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	f, _ := st.CreateFolder(0, "F")
	folder := "?folder=" + itoa(f.ID)
	must(t, c.get("/"+folder), 200, "Add sound prompt", "Add music prompt")
	c.act("/prompts", url.Values{"folder": {itoa(f.ID)}, "media": {"music"}})
	ps, _ := st.Prompts(f.ID)
	if len(ps) != 1 || !ps[0].Music() || !ps[0].Audio() {
		t.Fatalf("%+v", ps)
	}
	pid := itoa(ps[0].ID)
	q, path := folder+"&prompt="+pid, "/parts/"+partOf(pid)
	page := must(t, c.get("/"+q), 200, "Music:", `id="editor-`+pid, "ace (inherited)", `<option value="60" selected>60 s`, `<option value="600"`, "No songs yet.", "<option selected>1</option>")
	if strings.Contains(page, ">sfx<") || strings.Contains(page, `name="steps"`) || strings.Contains(page, `<option value="5"`) {
		t.Error("what only other models have")
	}

	// One text: the style, then the lyrics.
	const style, lyrics = "slow country,\n harmonica", "[verse]\nThe lid came off  so easy\n\n[chorus]\nOh\n"
	const whole = style + "\n \n\n" + lyrics
	song := func(text string) url.Values {
		return url.Values{"text": {text}, "seeds": {"7"}, "seconds": {"60"}}
	}
	must(t, c.act(path+"/draft"+q, url.Values{"text": {strings.ReplaceAll(whole, "\n", "\r\n")}}), 200, "Unsaved changes")
	must(t, c.get("/"+q), 200, "\n"+whole+"</textarea>", `id="songsum"`, `id="aibar"`, "what the song is about")
	must(t, c.act(path+"/generate"+q, song(whole)), 200)
	drain(s)
	if r := fake.sounds[0]; len(fake.sounds) != 1 || r.Kind != mlx.KindMusic || r.Prompt != style || r.Lyrics != lyrics || r.Instrumental || r.Seconds != 60 || r.Steps != 0 {
		t.Fatalf("%+v", fake.sounds)
	}
	in := song(whole)
	in.Set("language", "cs")
	must(t, c.act(path+"/generate"+q, in), 200)
	drain(s)
	if fake.sounds[0].Language != "" || fake.sounds[1].Language != "cs" {
		t.Errorf("%+v", fake.sounds)
	}
	cs, _ := st.Images(ps[0].ID)
	var like likeImage
	if rec := c.act("/images/"+itoa(cs[0].ID)+"/like", nil); json.Unmarshal(rec.Body.Bytes(), &like) != nil || like.Advanced["language"] != "cs" || like.Seconds != 60 {
		t.Errorf("%+v", like)
	}
	must(t, c.get("/dlg/image/"+itoa(cs[0].ID)+"/info"), 200, "Czech")
	fake.sounds = fake.sounds[:1]

	// Without lyrics it is told so: another revision.
	must(t, c.act(path+"/generate"+q, song(style)), 200)
	drain(s)
	if r := fake.sounds[1]; r.Lyrics != "" || !r.Instrumental {
		t.Fatalf("%+v", r)
	}
	vs, _ := st.Revisions(ps[0].Part)
	if len(vs) != 2 || vs[0].Text != style || vs[1].Text != whole {
		t.Fatalf("%+v", vs)
	}
	must(t, c.get("/"+q+"&diff="+itoa(vs[1].ID)+"&view=raw"), 200, "[verse]", "The lid came off  so easy")

	// One that only sings refuses, and an older revision has its own lyrics.
	bad := song(style + "\n\n")
	bad.Set("preset", "heart")
	must(t, c.act(path+"/generate"+q, bad), 400, "always sings")
	old := song("other")
	old.Set("preset", "heart")
	old.Set("revision", itoa(vs[1].ID))
	must(t, c.act(path+"/generate"+q, old), 200)
	drain(s)
	if r := fake.sounds[2]; r.Lyrics != lyrics || r.Prompt != style || r.Model != "x/HeartMuLa-3B" {
		t.Fatalf("%+v", r)
	}
	imgs, _ := st.Images(ps[0].ID)
	if len(imgs) != 4 || imgs[0].Media != store.MediaMusic || !imgs[0].Audio() || !strings.HasSuffix(imgs[0].File, ".flac") {
		t.Fatalf("%+v", imgs)
	}
	must(t, c.get("/"+q+"&image="+itoa(imgs[3].ID)), 200, `src="/aud/`+imgs[3].UUID, "Copy this song to an archive")

	must(t, c.act(path+"/generate"+q, song(lyrics)), 400, "The style is missing")

	// Ask AI knows that it is a song.
	s.cfg().Chat.Model = "talker"
	must(t, c.act(path+"/ai/ask"+q, url.Values{"text": {whole}, "request": {"A funnier chorus"}}), 200)
	jobs, _ := st.QueuedJobs()
	var sp ai.Spec
	for _, j := range jobs {
		if j.Lane == store.LaneChat {
			_ = json.Unmarshal(j.Params, &sp)
		}
	}
	if !sp.Song || sp.Family != config.HeartMuLa || sp.Task != ai.Improve || sp.BaseText != whole {
		t.Errorf("%+v", sp)
	}
	must(t, c.act(path+"/ai/describe"+q, url.Values{}), 400, "cannot be made from an image")
	page = must(t, c.get("/"+q), 200)
	if strings.Contains(page, "Fix contradictions") || strings.Contains(page, "Describe image") {
		t.Error("requests about images")
	}

	// Copy and fork.
	p2, err := st.PromptFromImage(imgs[3], "ace")
	if err != nil || !p2.Music() {
		t.Fatal(err)
	}
	p3, err := st.CopyPrompt(p2.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{p2.ID, p3.ID} {
		if v, _ := st.LatestRevision(partID(id)); v.Text != whole {
			t.Errorf("%+v", v)
		}
	}
	must(t, c.get("/?q=lid&search"), 200)
	if r, err := store.Examine(st.Dir, func(string) bool { return true }); err != nil || len(r.Problems) > 0 {
		t.Errorf("doctor: %v %+v", err, r)
	}
}
