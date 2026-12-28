package gen

import (
	"reflect"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

// The same marks for all models: what each makes of them, what it is called, and what it refuses.
func TestCheckSources(t *testing.T) {
	family := func(media, f string) config.Preset { return config.Preset{Model: "m", Media: media, Family: f} }
	ltx, fl := family(config.Video, config.LTX), family(config.Video, config.MiniMaxFrames)
	ref, fast := family(config.Video, config.MiniMaxRefs), family(config.Video, config.FastH3)
	flux := family(config.Image, config.Flux2)
	// p a picture, v a video, s a sound, - unused; capitals are empty places.
	list := func(marks string) (out store.Sources) {
		for i, m := range marks {
			x := store.Source{ID: int64(i + 1), UUID: "x", Use: store.Use{As: map[rune]string{'p': store.AsPicture, 'v': store.AsVideo, 's': store.AsSound}[m|0x20]}}
			if m < 'a' && m != '-' {
				x.UUID = ""
			}
			out = append(out, x)
		}
		return out
	}
	for _, c := range []struct {
		p     config.Preset
		marks string
		names string
		err   string
		spec  Spec
	}{
		{ltx, "", "", "", Spec{}},
		{ltx, "-p", "Start", "", Spec{SourceID: 2}},
		{ltx, "p-p", "Start End", "", Spec{SourceID: 1, LastSourceID: 3}},
		{ltx, "Pp", "No start,End", "", Spec{LastSourceID: 2}},
		{ltx, "P", "No start", "", Spec{}},
		{ltx, "pP", "Start,End", "End is still empty", Spec{}},
		{ltx, "psp", "Start,Sound,End", "", Spec{SourceID: 1, LastSourceID: 3, Audios: []int64{2}}},
		{ltx, "ppp", "Start,End,<Picture 3>", "two pictures", Spec{}},
		{ltx, "pv", "Start,<Video 1>", "LTX cannot follow a whole video: use it as Picture or Sound", Spec{}},
		{ltx, "ss", "Sound,<Audio 2>", "one sound", Spec{}},
		{ltx, "S", "Sound", "Sound is still empty", Spec{}},
		{fl, "pp", "Start,End", "", Spec{SourceID: 1, LastSourceID: 2}},
		{fl, "s", "Sound", "to a sound", Spec{}},
		{fl, "v", "<Video 1>", "use it as Picture", Spec{}},
		{ref, "vpps", "<Video 1>,<Picture 1>,<Picture 2>,<Audio 1>", "", Spec{SourceID: 2, Pictures: []int64{2, 3}, Videos: []int64{1}, Audios: []int64{4}}},
		{ref, "pP", "<Picture 1>,<Picture 2>", "<Picture 2> is still empty", Spec{}},
		{ref, "vvvv", "<Video 1>,<Video 2>,<Video 3>,<Video 4>", "3 videos", Spec{}},
		{fast, "--", "", "add one", Spec{}},
		{flux, "p-p", "<Picture 1>,<Picture 2>", "", Spec{Origin: Edit, SourceID: 1, Pictures: []int64{1, 3}}},
		{flux, "p", "<Picture 1>", "", Spec{Origin: Edit, SourceID: 1}},
		{flux, "P", "<Picture 1>", "still empty", Spec{}},
		{flux, "ppppp", "<Picture 1>,<Picture 2>,<Picture 3>,<Picture 4>,<Picture 5>", "4 images", Spec{}},
		{family(config.Speech, config.QwenTTS), "-s", "Voice", "", Spec{SourceID: 2, Audios: []int64{2}}},
		{family(config.Speech, config.Kokoro), "s", "Voice", "cannot copy a voice", Spec{}},
		{family(config.Music, config.AceStep), "s", "Cover", "", Spec{SourceID: 1, Audios: []int64{1}}},
		{family(config.Music, config.YuE), "s", "Cover", "cannot make covers", Spec{}},
	} {
		all := list(c.marks)
		names := CallNames(c.p, c.p.Media, all)
		var got []string
		for _, x := range all {
			if n := names[x.ID]; n != "" {
				got = append(got, n)
			}
		}
		if s := strings.Join(got, ","); s != strings.ReplaceAll(c.names, "Start End", "Start,End") {
			t.Errorf("%s %q: called %s", c.p.Family, c.marks, s)
		}
		var sp Spec
		err := sp.UseSources(c.p, c.p.Media, all)
		if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s %q: %v", c.p.Family, c.marks, err)
		}
		if !reflect.DeepEqual(sp, c.spec) {
			t.Errorf("%s %q: %+v", c.p.Family, c.marks, sp)
		}
	}
}
