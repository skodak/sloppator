package gen

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// What the video models get of the source media: LTX and MiniMax FL2VA the first and the last picture, the others
// pictures with numbers.
func TestVideoPictures(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	f, err := st.CreateFolder(0, "x")
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreatePromptFor(f.ID, store.MediaVideo)
	if err != nil {
		t.Fatal(err)
	}
	rev, _, err := st.SaveText(p.Part, "<Picture 1> eats chips", "edit", "")
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := range 2 {
		m := image.NewGray(image.Rect(0, 0, 64, 64))
		m.SetGray(0, 0, color.Gray{Y: uint8(100 * i)})
		var b bytes.Buffer
		if err := png.Encode(&b, m); err != nil {
			t.Fatal(err)
		}
		img, err := st.AddSource(p.Part, b.Bytes(), "a file", 0, store.Lineage{})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, img.ID)
	}
	cfg := &config.Config{Presets: map[string]config.Preset{}}
	for name, model := range map[string]string{"ltx": "ddalcu/LTX-2.5-MLX-Serve-4bit", "fl": "ddalcu/MiniMax-H3-FL2VA-MLX-Serve-4bit",
		"ref": "ddalcu/MiniMax-H3-REF2VA-MLX-Serve-8bit", "fast": "ddalcu/FastH3-Omni-MLX-Serve-8bit"} {
		cfg.Presets[name] = config.Preset{Model: model, Media: config.Video}
	}
	a, b := ids[0], ids[1]
	for _, c := range []struct {
		preset      string
		first, last int64
		begins      []int64 // first and last
		refs        []int64
		err         string
	}{
		{"ltx", a, b, []int64{a, b}, nil, ""},
		{"fl", a, 0, []int64{a, 0}, nil, ""},
		{"ltx", 0, 0, []int64{0, 0}, nil, ""},
		{"ltx", 0, b, []int64{0, b}, nil, ""},
		{"ltx", a, a, []int64{a, a}, nil, ""},
		{"ref", a, 0, []int64{0, 0}, []int64{a, b}, ""},
		{"ref", 0, 0, []int64{0, 0}, nil, ""},
		{"fast", b, 0, []int64{0, 0}, []int64{b, a}, ""},
		{"fast", 0, 0, nil, nil, "<Picture 1>"},
		{"fast", a, 0, nil, []int64{a, a, a, a, a, a, a, a, a, a}, "9 pictures"},
	} {
		j, err := Prepare(cfg, st, Spec{RevisionID: rev.ID, PresetName: c.preset, Size: "768x512", Seconds: 5, SourceID: c.first, LastSourceID: c.last, Pictures: c.refs})
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%+v: %v", c, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		r := j.Video
		if (r.First != "") != (c.begins[0] != 0) || (r.Last != "") != (c.begins[1] != 0) || len(r.Refs) != len(c.refs) || r.Prompt != "<Picture 1> eats chips" {
			t.Errorf("%+v: sent %v %v %d", c, r.First != "", r.Last != "", len(r.Refs))
		}
		// The lineage has the end too, so that it is found when the source is deleted.
		l := j.Image.Lineage
		for _, id := range append(c.begins, c.refs...) {
			if o := l.Of(id); id != 0 && (o == nil || o.End != (id == c.begins[1] && c.first != id)) {
				t.Errorf("%+v: lineage of %d: %+v", c, id, o)
			}
		}
		if (l.Origin != nil) != (j.Image.SourceID.Valid) || c.preset == "ltx" && len(l.With) > 1 {
			t.Errorf("%+v: lineage %+v", c, l)
		}
		stored, err := r.StoredJSON(c.first, c.last, c.refs, nil, nil, nil)
		if err != nil || !json.Valid(stored) || len(stored) > 400 {
			t.Errorf("%+v: %s %v", c, stored, err)
		}
		followed, _, _ := mlx.VideoRefs(stored)
		if x, y := mlx.VideoImages(stored); x != c.begins[0] || y != c.begins[1] || !slices.Equal(followed, c.refs) {
			t.Errorf("%+v: stored %s", c, stored)
		}
	}
}
