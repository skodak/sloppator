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
		{"24 GB", mlx.Info{Models: all, MemoryMiB: 24 << 10}, 3, "Qwen-Image 2.1 Turbo 4-bit", ChatModel},
		{"128 GB", mlx.Info{Models: all, MemoryMiB: 128 << 10}, 3, "Qwen-Image 2.1 Turbo 4-bit", ChatModel},
		{"memory not said", mlx.Info{Models: all}, 3, "Qwen-Image 2.1 Turbo 4-bit", ChatModel},
		{"only the bigger Qwen", mlx.Info{Models: all[:3], MemoryMiB: 24 << 10}, 2, "Qwen-Image 2.1 Turbo 8-bit", bigChat},
		{"no Qwen", mlx.Info{Models: all[1:3], MemoryMiB: 128 << 10}, 1, "FLUX.2-klein 4B 4-bit", bigChat},
		{"unknown ones", mlx.Info{Models: []mlx.Model{img("a/pic", 9), img("b/pic", 3), chat("c", 2), chat("d", 10), chat("e", 20)}, MemoryMiB: 24 << 10}, 2, "pic 2", "d"},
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
	taken := map[string]config.Preset{"PIC": {}, "Qwen-Image 2.1 Turbo 8-bit": {}}
	for id, want := range map[string]string{
		"a/new": "new", "plain": "plain", ImageModel: "Qwen-Image 2.1 Turbo 4-bit",
		"a/pic": "pic 2", "pic": "pic 2",
	} {
		if got := Name(id, taken); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}

// A copy keeps the name of the preset as it is, also with a slash.
func TestFree(t *testing.T) {
	taken := map[string]config.Preset{"Krea mixed 4/8-bit copy": {}}
	if got := Free("Krea mixed 4/8-bit copy", taken); got != "Krea mixed 4/8-bit copy 2" {
		t.Errorf("%q", got)
	}
}
