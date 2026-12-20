package setup

import (
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
)

func TestChoose(t *testing.T) {
	img := func(id string, gb int64) mlx.Model { return mlx.Model{ID: id, Kind: mlx.KindImage, Bytes: gb << 30} }
	chat := func(id string, gb int64) mlx.Model { return mlx.Model{ID: id, Kind: mlx.KindChat, Bytes: gb << 30} }
	const big, klein, bigChat = "ddalcu/Qwen-Image-2.1-Turbo-MLX-Serve-8bit", "Runpod/FLUX.2-klein-4B-mflux-4bit", "x/big-chat"
	all := []mlx.Model{img(big, 17), chat(bigChat, 60), img(klein, 5), img(ImageModel, 10), chat(ChatModel, 8), img("x/unknown", 1), {ID: "v", Kind: mlx.KindOther}}
	for _, c := range []struct {
		what      string
		info      mlx.Info
		n         int
		def, chat string
	}{
		{"24 GB", mlx.Info{Models: all, MemoryMiB: 24 << 10}, 3, "qwen-4bit", ChatModel},
		{"128 GB", mlx.Info{Models: all, MemoryMiB: 128 << 10}, 3, "qwen-4bit", ChatModel},
		{"memory not said", mlx.Info{Models: all}, 3, "qwen-4bit", ChatModel},
		{"only the bigger Qwen", mlx.Info{Models: all[:3], MemoryMiB: 24 << 10}, 2, "qwen-8bit", bigChat},
		{"no Qwen", mlx.Info{Models: all[1:3], MemoryMiB: 128 << 10}, 1, "flux-klein-4b", bigChat},
		{"unknown ones", mlx.Info{Models: []mlx.Model{img("a/pic", 9), img("b/pic", 3), chat("c", 2), chat("d", 10), chat("e", 20)}, MemoryMiB: 24 << 10}, 2, "b-pic", "d"},
		{"nothing", mlx.Info{Models: all[6:]}, 0, "", ""},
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
		"a/new": "new", "plain": "plain", ImageModel: "qwen-4bit",
		"a/pic": "a-pic", "b/pic": "b-pic 2", "pic": "pic 2",
	} {
		if got := Name(id, taken); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}
