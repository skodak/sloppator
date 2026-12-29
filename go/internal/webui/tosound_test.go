package webui

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/clip"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// LTX makes a video to a sound, or to that of another video.
func TestVideoToSound(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}, "say": {Media: config.Speech, Model: "x/Kokoro-82M"},
		"ltx": {Media: config.Video, Model: "x/LTX-2.5"}, "hq": {Media: config.Video, Model: "x/LTX-2.5", Mode: config.TwoStageHQ}, "other": {Media: config.Video, Model: "x/MiniMax-H3"}}
	s.cfg().Defaults = map[string]string{config.Speech: "say", config.Video: "ltx"}
	fake := &fakeMLX{t: t, png: pngBytes(t), speech: 3}
	s.SetClient(fake)
	f, _ := st.CreateFolder(0, "F")
	folder := "?folder=" + itoa(f.ID)
	make := func(media string) (string, string, int64) {
		c.act("/prompts", url.Values{"folder": {itoa(f.ID)}, "media": {media}})
		ps, _ := st.Prompts(f.ID)
		id := ps[len(ps)-1].ID
		for _, p := range ps {
			id = max(id, p.ID)
		}
		return "/parts/" + partOf(itoa(id)), folder + "&prompt=" + itoa(id), id
	}
	path, q, say := make("speech")
	must(t, c.act(path+"/generate"+q, url.Values{"text": {"The biscuits are gone."}, "seeds": {"1"}}), 200)
	drain(s)
	said, _ := st.Images(say)

	path, q, id := make("video")
	must(t, c.get("/"+q), 200, `<option value="4" selected>`, `<option value="one_stage" selected>`, `"was":"generate"`)
	must(t, c.get(path+"/sources"), 200, "to speak, sing or move to", `"image":"`+itoa(said[0].ID)+`"`)
	must(t, c.act(path+"/sources", url.Values{"image": {itoa(said[0].ID)}, "stay": {"1"}}), 204)
	xs, _ := st.Sources(partID(id))
	if len(xs) != 1 || xs[0].Use.As != store.AsSound {
		t.Fatalf("%+v", xs)
	}
	page := must(t, c.get("/"+q), 200, `<option value="3" selected>`, `<option value="two_stage" selected>`, `data-own="two_stage"`, `"was":"tosound3"`, `data-fitsecs="3"`, "What is seen while the sound plays:", `calmly: &#34;The biscuits are gone.&#34;"`, `data-use="sound"`)
	if strings.Contains(page, `value="one_stage"`) {
		t.Error("a mode that cannot do it")
	}
	must(t, c.get("/col/sources"+q+"&was=generate"), 200, `id="runcfg" class="runcfg" hx-swap-oob="true"`, `id="runadv" class="runadv" hx-swap-oob="true"`)
	gen := func(v url.Values) mlx.VideoRequest {
		t.Helper()
		v.Set("text", "He talks.")
		v.Set("seeds", "7")
		v.Set("size", "768x512")
		must(t, c.act(path+"/generate"+q, v), 200)
		drain(s)
		return fake.films[len(fake.films)-1]
	}
	// Longer than the sound: silence at the end.
	r := gen(url.Values{"seconds": {"5"}, "mode": {"one_stage"}})
	wav, _ := base64.StdEncoding.DecodeString(r.Audio)
	pcm, rate, ch, err := clip.ReadWAV(wav)
	if err != nil || rate != 8000 || ch != 2 || len(pcm) != 121*8000/24*4 || r.Pipeline != "two_stage" || r.STG != 1 || len(r.RefAudios) != 0 || r.First != "" {
		t.Fatalf("%v %d %d %d %q", err, rate, ch, len(pcm), r.Pipeline)
	}
	if strings.Trim(string(pcm[3*8000*4:]), "\x00") != "" || strings.Trim(string(pcm[:3*8000*4]), "\x00") == "" {
		t.Error("no silence, or nothing else")
	}
	r = gen(url.Values{"seconds": {"2"}, "preset": {"hq"}})
	if wav, _ = base64.StdEncoding.DecodeString(r.Audio); r.Pipeline != "two_stage_hq" {
		t.Error(r.Pipeline)
	} else if pcm, _, _, _ = clip.ReadWAV(wav); len(pcm) != 49*8000/24*4 {
		t.Error(len(pcm))
	}
	films, _ := st.Images(id)
	film := films[0]
	if strings.Contains(string(film.Request), "UklGR") || mlx.VideoSound(film.Request) != xs[0].ID || film.Lineage.Of(xs[0].ID) == nil || cutFrom(film) != nil {
		t.Errorf("%s %+v", film.Request, film.Lineage)
	}
	must(t, c.get("/dlg/image/"+itoa(film.ID)+"/info"), 200, "Made to the sound of", "2-stage")
	must(t, c.get("/?queue=1"), 200, "to a sound")
	must(t, c.act("/prompts/"+itoa(id)+"/preset"+q, url.Values{"preset": {"other"}}), 200)
	must(t, c.get("/"+q), 200, `"was":"generate"`)
	must(t, c.act(path+"/generate"+q, url.Values{"text": {"He talks."}, "seconds": {"2"}, "preset": {"other"}}), 400, "cannot make a video to a sound")
	must(t, c.act("/prompts/"+itoa(id)+"/preset"+q, url.Values{"preset": {""}}), 200)

	// A video for its frame and its sound: it is there twice, and only one sound is taken.
	for range 2 {
		must(t, c.act(path+"/sources", url.Values{"image": {itoa(film.ID)}, "stay": {"1"}}), 204)
	}
	xs, _ = st.Sources(partID(id))
	v, heard := xs[1], xs[2]
	if v.Use.As != store.AsPicture || xs[0].Use.As != store.AsSound || heard.Use.As != store.AsPicture {
		t.Fatalf("%+v", xs)
	}
	if _, err := st.SetFrame(v.Part, v.ID, 3, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	must(t, c.act("/sources/"+itoa(heard.ID)+"/use"+q, url.Values{"use": {"sound"}, "on": {"1"}}), 204)
	must(t, c.act(path+"/generate"+q, url.Values{"text": {"He talks."}, "seconds": {"2"}}), 400, "LTX makes a video to one sound")
	must(t, c.act("/sources/"+itoa(xs[0].ID)+"/use"+q, url.Values{"use": {"sound"}, "on": {"0"}}), 204)
	if r = gen(url.Values{"seconds": {"2"}}); r.First == "" || r.Audio == "" {
		t.Error("not both")
	}
	films, _ = st.Images(id)
	both := films[0]
	if cut := cutFrom(both); cut == nil || cut.Video != film.ID || cut.At != 3 || len(both.Lineage.With) != 1 || both.Lineage.With[0].As != store.MediaAudio {
		t.Errorf("%+v %+v", cut, both.Lineage)
	}
	must(t, c.get("/images/"+itoa(both.ID)+"/like"), 200, ">Start<", ">Sound<", "Frame 3 of a video")
	rec := c.act("/images/"+itoa(both.ID)+"/like", url.Values{"take": {"s" + itoa(v.ID), "s" + itoa(heard.ID)}})
	var like likeImage
	if err := json.Unmarshal(rec.Body.Bytes(), &like); err != nil || like.Advanced["mode"] != "two_stage" {
		t.Error(err, rec.Body)
	}
	if fs, _ := st.Sources(like.Part); len(fs) != 2 || fs[0].Use != (store.Use{As: store.AsPicture, Frame: 3}) || fs[1].Use.As != store.AsSound {
		t.Errorf("fork %+v", fs)
	}
	// Deleting it and Undo.
	d, err := st.DeleteSource(heard.ID)
	if err == nil {
		err = st.UndoSource(d)
	}
	if xs, _ = st.Sources(partID(id)); err != nil || xs[2].Use.As != store.AsSound {
		t.Errorf("%v %+v", err, xs)
	}
	if r, err := store.Examine(st.Dir, func(string) bool { return true }); err != nil || len(r.Problems) > 0 {
		t.Errorf("doctor: %v %+v", err, r)
	}
}
