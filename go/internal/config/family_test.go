package config

import "testing"

func TestFamily(t *testing.T) {
	for _, c := range []struct{ media, model, want string }{
		{"", "ddalcu/Qwen-Image-2.1-Turbo-MLX-Serve-4bit", QwenImage},
		{Image, "mlx-community/flux2-klein-9b-4bit", Flux2},
		{Image, "Runpod/FLUX.2-klein-4B-mflux-4bit", Flux2},
		{Image, "ddalcu/Krea-2-Turbo-MLX-Serve-mixed-4-8", GeneralImage},
		{Image, "x/MiniMax-H3-Image", GeneralImage}, // makes images
		{Video, "ddalcu/LTX-2.5-MLX-Serve-4bit", LTX},
		{Video, "somebody/new-video", LTX},
		{Video, "x/MiniMax-H3-FL2VA-8bit", MiniMaxFrames},
		{Video, "x/MiniMax-H3-REF2VA-8bit", MiniMaxRefs},
		{Video, "FastH3-Omni", FastH3},
	} {
		if got := (Preset{Media: c.media, Model: c.model}).WorksLike(); got != c.want {
			t.Errorf("%s: %s, not %s", c.model, got, c.want)
		}
	}
	if got := (Preset{Media: Video, Model: "x/LTX-2.5", Family: MiniMaxRefs}).WorksLike(); got != MiniMaxRefs {
		t.Error(got)
	}
	if got := (Preset{Model: "x/Qwen-Image", Family: LTX}).WorksLike(); got != QwenImage { // not for images
		t.Error(got)
	}
}
