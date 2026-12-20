package setup

import (
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
)

func TestChoose(t *testing.T) {
	img := func(id string, gb int64) mlx.Model { return mlx.Model{ID: id, Kind: mlx.KindImage, Bytes: gb << 30} }
	chat := func(id string, gb int64) mlx.Model { return mlx.Model{ID: id, Kind: mlx.KindChat, Bytes: gb << 30} }
	all := []mlx.Model{img(BigImage, 17), chat(BigChat, 60), img(SmallImage, 5), chat(SmallChat, 8), img("x/unknown", 1), {ID: "v", Kind: mlx.KindOther}}
	for _, c := range []struct {
		what      string
		info      mlx.Info
		n         int
		def, chat string
	}{
		{"24 GB", mlx.Info{Models: all, MemoryMiB: 24 << 10}, 2, "flux-klein-4b", SmallChat},
		{"64 GB", mlx.Info{Models: all, MemoryMiB: 64 << 10}, 2, "qwen-8bit", SmallChat},
		{"128 GB", mlx.Info{Models: all, MemoryMiB: 128 << 10}, 2, "qwen-8bit", BigChat},
		{"memory not said", mlx.Info{Models: all}, 2, "flux-klein-4b", SmallChat},
		{"only the big ones", mlx.Info{Models: all[:2], MemoryMiB: 24 << 10}, 1, "qwen-8bit", BigChat},
		{"unknown ones", mlx.Info{Models: []mlx.Model{img("a/pic", 9), img("b/pic", 3), chat("c", 2), chat("d", 10), chat("e", 20)}, MemoryMiB: 24 << 10}, 2, "b-pic", "d"},
		{"nothing", mlx.Info{Models: all[5:]}, 0, "", ""},
	} {
		got := Choose(c.info)
		if len(got.Presets) != c.n || got.Default != c.def || got.Chat != c.chat {
			t.Errorf("%s: %+v", c.what, got)
		}
		if _, ok := got.Presets[got.Default]; !ok && c.n > 0 {
			t.Errorf("%s: the default is not there", c.what)
		}
	}
}

func TestName(t *testing.T) {
	taken := map[string]config.Preset{"PIC": {}, "b-pic": {}, "qwen-8bit": {}}
	for id, want := range map[string]string{
		"a/new": "new", "plain": "plain", SmallImage: "flux-klein-4b",
		"a/pic": "a-pic", "b/pic": "b-pic 2", "pic": "pic 2",
	} {
		if got := Name(id, taken); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}
