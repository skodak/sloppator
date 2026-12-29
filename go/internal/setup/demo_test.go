package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"slices"
	"testing"
	"time"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/store"
)

// The demo with a queue that makes everything at once: each feature has something in it.
func TestDemo(t *testing.T) {
	t.Run("small", func(t *testing.T) { testDemo(t, false, demoSmall) })
	t.Run("big", func(t *testing.T) { testDemo(t, true, demoBig) })
}

func testDemo(t *testing.T, big bool, size demoSizes) {
	dir := t.TempDir()
	cfg, _, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err = cfg.Update(func(c *config.Config) error {
		c.Presets = map[string]config.Preset{"i": {Model: "i"}, "v": {Model: "v", Media: config.Video}, "s": {Model: "s", Media: config.Audio}, "m": {Model: "m", Media: config.Music}, "t": {Model: "t", Media: config.Speech}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	d, err := Demo(cfg, st, big)
	if err != nil || d == nil || d.Queued != size.example+size.beach+1 {
		t.Fatal(d, err)
	}
	chats, err := st.Chats()
	if err != nil || len(chats) != 3 || chats[0].Personality != "support" {
		t.Error(chats, err)
	}
	for _, c := range chats {
		if !slices.ContainsFunc(ai.Regulars(), func(m ai.Mate) bool { return m.ID == c.Personality }) {
			t.Errorf("no mate %q", c.Personality)
		}
		ms, _ := st.ChatMessages(c.ID)
		for i, m := range ms {
			if want := []string{store.RoleUser, store.RoleAssistant}[i%2]; m.Role != want || m.Text == "" {
				t.Errorf("%s, message %d: %s %q", c.Title, i, m.Role, m.Text)
			}
		}
		if len(ms) < 4 || len(ms)%2 != 0 {
			t.Errorf("%s: %d messages", c.Title, len(ms))
		}
	}
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 64, 64))); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	work := func() {
		jobs, err := st.QueuedJobs()
		if err != nil {
			t.Error(err)
		}
		for _, j := range jobs {
			var sp gen.Spec
			if err := json.Unmarshal(j.Params, &sp); err != nil {
				t.Error(err)
			}
			img := store.Image{PromptID: j.PromptID.Int64, RevisionID: sp.RevisionID, Origin: sp.Origin, Model: "m", Size: sp.Size, Seed: *sp.Seed, Request: json.RawMessage("{}")}
			if img.Origin == "" {
				img.Origin = "generate"
			}
			if sp.SourceImageID != 0 {
				src, err := st.Image(sp.SourceImageID)
				if err != nil {
					t.Error(err)
				}
				img.SourceImageID.Int64, img.SourceImageID.Valid = src.ID, true
				if img.RevisionID == 0 {
					img.RevisionID = src.RevisionID
				}
			}
			if sp.PresetName == "v" {
				img.Media = store.MediaVideo
				err = st.AddVideo(&img, []byte("mp4"), pic.Bytes())
			} else if sp.PresetName == "s" {
				err = st.AddSound(&img, []byte("flac"), pic.Bytes())
			} else if sp.PresetName == "t" {
				img.Media = store.MediaSpeech
				err = st.AddSound(&img, []byte("flac"), pic.Bytes())
			} else if sp.PresetName == "m" {
				img.Media = store.MediaMusic
				err = st.AddSound(&img, []byte("flac"), pic.Bytes())
			} else {
				err = st.AddImage(&img, pic.Bytes())
			}
			if err != nil {
				t.Error(err)
			}
			seen[img.Origin+img.Media]++
			if _, err := st.StartJob(j.ID); err != nil {
				t.Error(err)
			}
			if err := st.FinishJob(j.ID, nil); err != nil {
				t.Error(err)
			}
		}
	}
	work()
	demoPoll = time.Millisecond
	d.Album = func(img store.Image) error {
		if img.Music() {
			seen["album"]++
		}
		return nil
	}
	if err := d.Follow(context.Background(), work); err != nil {
		t.Fatal(err)
	}
	redraws := 0
	if size.redraw {
		redraws = 1
	}
	if seen["redrawimage"]+seen["redraw"] != redraws || seen["edit"]+seen["editimage"] != size.edits || seen["generatevideo"] != size.videos || seen["generateaudio"] != 4 || seen["generatemusic"] != 1 || seen["generatespeech"] != 1 || seen["album"] != 1 {
		t.Error(seen)
	}
	fs, _ := st.AllFolders()
	cs, _ := st.Collections(d.folder)
	if len(fs) != 2 || len(cs) != 1 {
		t.Fatal(fs, cs)
	}
	if in, err := st.CollectionImages(cs[0].ID); err != nil || len(in) != len(size.scenes) {
		t.Error("collection", len(in), err)
	}
	ps, err := st.Prompts(d.folder)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.Title != "Final possum" {
			continue
		}
		seen["final"]++
		if all, err := st.Sources(p.Part); err != nil || len(all) != 1 || all.First() == nil {
			t.Error("the last one has nothing to begin with", err)
		}
		if imgs, _ := st.Images(p.ID); len(imgs) != 0 {
			t.Error("the last one is made", len(imgs))
		}
		if p.Parts != 2 || p.PartNumber != 1 || p.PartName != "The salute" {
			t.Errorf("not at its first part: %+v", p)
		}
		parts, _ := st.Parts(p.ID)
		if all, err := st.Sources(parts[len(parts)-1].ID); err != nil || all.First() == nil {
			t.Error("its second part has nothing to begin with", err)
		}
	}
	if seen["final"] != 1 {
		t.Error("no last one")
	}
	if ps, _ := st.Prompts(fs[1].ID); fs[1].Name != "Do not open" || len(ps) != 1 || ps[0].Images != 1 {
		t.Error("nobody in the shower", ps)
	}
	as, err := st.Archives(fs[1].ID)
	if err != nil || len(as) != 1 {
		t.Fatal(as, err)
	}
	if in, err := st.ArchiveFiles(as[0].ID); err != nil || len(in) != 3 {
		t.Error("archive", len(in), err)
	}
	if n, _ := st.FlaggedCount(); n != 3 {
		t.Error("flags", n)
	}
	if d, err := Demo(cfg, st, big); d != nil || err != nil {
		t.Error("a second time", d, err)
	}
}
