package webui

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/store"
)

func TestRadio(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}}
	s.SetClient(&fakeMLX{t: t, png: pngBytes(t)})
	f, _ := st.CreateFolder(0, "Possum hits")
	in, _ := st.CreateFolder(f.ID, "Slow")
	other, _ := st.CreateFolder(0, "Other")
	if strings.Contains(must(t, c.get("/?folder="+itoa(f.ID)), 200), "data-radio") {
		t.Error("a radio without a music model")
	}
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}, "ace": {Media: config.Music, Model: "x/ACE-Step-1.5"},
		"heart": {Media: config.Music, Model: "x/HeartMuLa-3B"}, "mini": {Media: config.Music, Model: "x/MiniMax-Music-2"}}
	must(t, c.get("/?folder="+itoa(f.ID)), 200, "data-radio")

	song := func(folder int64, text string) (store.Prompt, store.Image) {
		p, _ := st.CreatePromptFor(folder, store.MediaMusic)
		q := "?folder=" + itoa(folder) + "&prompt=" + itoa(p.ID)
		must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, url.Values{"text": {text}, "seconds": {"90"}, "preset": {"ace"}, "language": {"cs"}}), 200)
		drain(s)
		imgs, _ := st.Images(p.ID)
		if len(imgs) != 1 {
			t.Fatalf("%d songs", len(imgs))
		}
		return p, imgs[0]
	}
	p, img := song(in.ID, "slow waltz\n\n[verse]\nThe lid came off\nThe bin is mine")
	_, plain := song(other.ID, "surf guitar")

	must(t, c.get("/radio"), 200, "Sell the song to another group!", `<option value="`+itoa(in.ID)+`">Possum hits/Slow</option>`, `data-model="heart"`)
	type answer struct {
		Songs   []radioSong
		Waiting int
	}
	list := func(q string) (a answer) {
		if err := json.Unmarshal([]byte(must(t, c.get("/radio/songs"+q), 200)), &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	if a := list(""); len(a.Songs) != 2 || a.Waiting != 0 {
		t.Fatalf("%+v", a)
	}
	a := list("?folder=" + itoa(f.ID))
	if len(a.Songs) != 1 || a.Songs[0].ID != img.ID || a.Songs[0].Seed != img.Seed || img.Seed == 0 || a.Songs[0].Name != "slow waltz" || a.Songs[0].Model != "ace" || !a.Songs[0].Fresh {
		t.Fatalf("%+v", a)
	}
	must(t, c.act("/radio/"+itoa(img.ID)+"/heard", nil), 204)
	if list("?folder=" + itoa(f.ID)).Songs[0].Fresh {
		t.Error("heard, but still new")
	}
	must(t, c.get("/?folder="+itoa(in.ID)+"&prompt="+itoa(p.ID)), 200, `data-radio="`+itoa(img.ID)+`"`)

	// Sold: the same text by another model, also in an old revision.
	if _, err := st.AddRevision(p.Part, "fast waltz", "edit", ""); err != nil {
		t.Fatal(err)
	}
	sold := func(id int64) (sp gen.Spec) {
		before, _ := st.QueuedJobs()
		must(t, c.act("/radio/"+itoa(id)+"/more", nil), 200, "Sold to ")
		jobs, _ := st.QueuedJobs()
		if len(jobs) != len(before)+1 || jobs[len(jobs)-1].Lane != store.LaneBackground {
			t.Fatalf("%+v", jobs)
		}
		if err := json.Unmarshal(jobs[len(jobs)-1].Params, &sp); err != nil {
			t.Fatal(err)
		}
		return sp
	}
	for range 5 {
		if sp := sold(img.ID); sp.PresetName != "heart" || sp.RevisionID != img.RevisionID || sp.Seconds != 120 || sp.Override != nil {
			t.Fatalf("%+v", sp)
		}
	}
	if n := list("").Waiting; n != 5 {
		t.Error(n)
	}
	// Nobody else can play without lyrics: the same model with another seed, whatever its preset is called now.
	if sp := sold(plain.ID); sp.PresetName != "ace" || sp.Seconds != 90 || *sp.Seed == plain.Seed || sp.Override != nil {
		t.Errorf("%+v", sp)
	}
	s.cfg().Presets["best"] = s.cfg().Presets["ace"]
	delete(s.cfg().Presets, "ace")
	if sp := sold(plain.ID); sp.PresetName != "best" {
		t.Errorf("%+v", sp)
	}
	// One that ended by itself is made as long as it became.
	ended := img
	ended.Model, ended.Length = "x/HeartMuLa-3B", 143*time.Second
	if n := secondsLike(ended, s.cfg().Presets["best"], ""); n != 150 {
		t.Error(n)
	}
	delete(s.cfg().Presets, "best")
	must(t, c.act("/radio/"+itoa(plain.ID)+"/more", nil), 400, "No model preset")
	must(t, c.act("/radio/999/more", nil), 404)
}
