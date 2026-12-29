package webui

import (
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/setup"
	"github.com/skodak/sloppator/go/internal/store"
)

func TestAlbum(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Chat.Model = "chatty"
	s.models.info = mlx.Info{Models: []mlx.Model{{ID: "chatty", Kind: mlx.KindChat}}}
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}, "heart": {Media: config.Music, Model: "x/HeartMuLa-3B"}}
	fake := &fakeMLX{t: t, png: pngBytes(t), answer: "sad polka, loud, tuba, male voice\n\n[verse]\nThe bus is late\n\n[chorus]\nOh no, the bus"}
	s.SetClient(fake)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreatePromptFor(f.ID, store.MediaMusic)
	after, _ := st.CreatePromptFor(f.ID, store.MediaMusic)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	const old = "sad polka, male voice\n\n[verse]\nThe lid came off\nThe secret biscuits\n\n[chorus]\nOh"
	must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, url.Values{"text": {old}, "seconds": {"30"}}), 200)
	drain(s)
	imgs, _ := st.Images(p.ID)
	if len(imgs) != 1 {
		t.Fatal("no song")
	}
	path := "/radio/" + itoa(imgs[0].ID) + "/album"
	must(t, c.act(path, nil), 400, "Download it")
	s.models.info.Models = append(s.models.info.Models, mlx.Model{ID: setup.MusicModel, Kind: mlx.KindMusic})
	s.models.at, s.models.endpoint, s.models.key = time.Now(), s.cfg().Endpoint, s.cfg().APIKey
	must(t, c.act(path, nil), 400, "You have it")
	s.cfg().Presets["ace"] = config.Preset{Media: config.Music, Model: setup.MusicModel}
	must(t, c.get("/radio"), 200, "Listen to their new album!")

	var ans struct{ Prompt int64 }
	if err := json.Unmarshal([]byte(must(t, c.act(path, nil), 200)), &ans); err != nil {
		t.Fatal(err)
	}
	ps, _ := st.Prompts(f.ID)
	if len(ps) != 3 || ps[1].ID != ans.Prompt || ps[2].ID != after.ID || !ps[1].Music() || ps[1].Title != "Album: sad polka, male voice" || ps[1].PresetName.String != "ace" {
		t.Fatalf("%+v", ps)
	}
	fake.sounds = nil
	for range 3 { // the chats bring the songs
		drain(s)
	}
	revs, _ := st.Revisions(partID(ans.Prompt))
	xs, _ := st.Sources(partID(ans.Prompt))
	if len(revs) != 8 || len(xs) != 1 || !xs[0].Used() || len(fake.sounds) != 8 || len(fake.chats) != 8 {
		t.Fatalf("%d revisions, %d sources, %d songs, %d chats", len(revs), len(xs), len(fake.sounds), len(fake.chats))
	}
	if revs[7].Text != fake.answer || revs[7].Note != "song 1 of 8" || revs[7].Source != "ai" {
		t.Errorf("%+v", revs[7])
	}
	asked := fake.chats[7].Messages[1].Content.(string)
	if strings.Contains(asked, "biscuits") || !strings.Contains(asked, "sad polka") || !strings.Contains(asked, "The new song is about: ") || !strings.Contains(asked, "The new song sounds: ") || !strings.Contains(asked, "[verse] 2 lines, 4 words") || strings.Count(asked, "- The bus is late / Oh no, the bus") != 7 {
		t.Error(asked)
	}
	r := fake.sounds[0]
	if r.Task != mlx.Cover || !strings.HasPrefix(r.SrcAudio, "UklGR") || r.Strength != 0.9 || r.Seconds != 30 || r.Prompt != "sad polka, loud, tuba, male voice" || !strings.HasPrefix(r.Lyrics, "[verse]") || r.Model != setup.MusicModel {
		r.SrcAudio = ""
		t.Errorf("%+v", r)
	}
	songs, _ := st.Images(ans.Prompt)
	first := songs[len(songs)-1]
	if strings.Contains(string(first.Request), "UklGR") || mlx.SoundSource(first.Request) != xs[0].ID || first.Lineage.Origin == nil || first.Lineage.Of(xs[0].ID) == nil {
		t.Errorf("%s %+v", first.Request, first.Lineage)
	}
	must(t, c.get("/dlg/image/"+itoa(first.ID)+"/info"), 200, "Cover of", "90%")

	// The prompt goes on so by hand; somebody else sings it without the old song, and a model that cannot do it says so while the old song is marked.
	aq := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(ans.Prompt)
	must(t, c.get("/"+aq), 200, `id="sources"`, ">Cover</span>", `data-use="sound"`)
	fake.sounds = nil
	must(t, c.act("/radio/"+itoa(first.ID)+"/more", nil), 200)
	must(t, c.act("/parts/"+partOf(itoa(ans.Prompt))+"/generate"+aq, url.Values{"text": {"slow polka"}}), 200)
	must(t, c.act("/parts/"+partOf(itoa(ans.Prompt))+"/generate"+aq, url.Values{"text": {old}, "seconds": {"60"}, "preset": {"heart"}}), 400, "cannot make covers")
	if err := st.SetUse(xs[0].Part, xs[0].ID, store.Use{}); err != nil {
		t.Fatal(err)
	}
	must(t, c.act("/parts/"+partOf(itoa(ans.Prompt))+"/generate"+aq, url.Values{"text": {old}, "seconds": {"60"}, "preset": {"heart"}}), 200)
	drain(s)
	var strengths []float64
	for _, r := range fake.sounds {
		strengths = append(strengths, r.Strength)
	}
	slices.Sort(strengths)
	if !slices.Equal(strengths, []float64{0, 0, 1}) { // one sold to another group, one of a model that cannot, one by hand
		t.Errorf("%v", strengths)
	}
	must(t, c.get("/images/"+itoa(first.ID)+"/like"), 200, "Cover", "make a cover of it")

	if code, _ := songLanguage(config.Preset{}, store.Image{}, "[verse]\nBoom 지붕 위"); code != "ko" {
		t.Error(code)
	}
	if code, _ := songLanguage(config.Preset{}, store.Image{}, "[verse]\n屋根の上"); code != "ja" {
		t.Error(code)
	}
}

// When no song can be sung the radio says why, and does not wait for ever.
func TestAlbumFails(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Chat.Model = "chatty"
	s.models.info = mlx.Info{Models: []mlx.Model{{ID: "chatty", Kind: mlx.KindChat}}}
	s.models.at, s.models.endpoint, s.models.key = time.Now(), s.cfg().Endpoint, s.cfg().APIKey
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}, "ace": {Media: config.Music, Model: setup.MusicModel}}
	fake := &fakeMLX{t: t, png: pngBytes(t), answer: "polka\n\n[verse]\nThe bus is late"}
	s.SetClient(fake)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreatePromptFor(f.ID, store.MediaMusic)
	must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate?folder="+itoa(f.ID)+"&prompt="+itoa(p.ID), url.Values{"text": {"polka\n\n[verse]\nThe lid"}, "seconds": {"30"}}), 200)
	drain(s)
	imgs, _ := st.Images(p.ID)
	var a struct{ Prompt int64 }
	if err := json.Unmarshal([]byte(must(t, c.act("/radio/"+itoa(imgs[0].ID)+"/album", nil), 200)), &a); err != nil {
		t.Fatal(err)
	}
	ask := "/radio/songs?album=" + itoa(a.Prompt)
	if strings.Contains(must(t, c.get(ask), 200), "failed") {
		t.Error("failed before it began")
	}
	j, _ := s.chatRunner.next()
	s.chatRunner.runJob(t.Context(), j)
	if j, _ = s.runner.next(); !strings.Contains(s.jobItems([]store.Job{j})[0].What(), "as a cover") {
		t.Error(s.jobItems([]store.Job{j})[0].What())
	}
	fake.fail = errors.New("fsq.safetensors is missing")
	s.runner.runJob(t.Context(), j)
	must(t, c.get(ask), 200, `"failed":"Fsq.safetensors is missing"`)
}

func TestAlbumSong(t *testing.T) {
	sp := ai.Spec{Style: "sad polka", BaseText: "[verse]\nThe lid\n[chorus]\nOh"}
	for answer, want := range map[string]string{
		"fast polka\n\n[verse]\nLa\n\n[chorus]\nLo\n\n[verse]\nLi": "fast polka\n\n[verse]\nLa\n\n[chorus]\nLo",
		"[verse]\nLa":                     "sad polka\n\n[verse]\nLa",
		"fast polka":                      "",
		"fast polka\n\n[verse]\n[chorus]": "",
	} {
		style, lyrics := gen.SplitSong(answer)
		if got, err := ai.AlbumSong(sp, style, lyrics); got != want || (err != nil) != (want == "") {
			t.Errorf("%q: %q %v", answer, got, err)
		}
	}
	// It is the same band, whatever the chat model makes of the mood.
	sp.Style = "Very slow sad polka, tuba"
	if got, err := ai.AlbumSong(sp, "proud march, brass", "[verse]\nLa"); err != nil || got != "sad polka, proud march, brass\n\n[verse]\nLa" {
		t.Error(got, err)
	}
	if code, name := songLanguage(config.Preset{}, store.Image{}, "[verse]\nPříšerně žluťoučký kůň"); code != "cs" || name != "Czech" {
		t.Error(code, name)
	}
	if code, name := songLanguage(config.Preset{}, store.Image{}, "[verse]\nThe lid"); code != "" || name != "English" {
		t.Error(code, name)
	}
}
