package setup

import "testing"

func TestLabel(t *testing.T) {
	for id, want := range map[string]string{
		ImageModel:                                    "Qwen-Image 2.1 Turbo 4-bit", // as in README.md
		ChatModel:                                     "Bonsai 2 27B 2-bit",
		"ddalcu/Qwen-Image-2.1-MLX-Serve-8bit":        "Qwen-Image 2.1 8-bit",
		"Runpod/FLUX.2-klein-4B-mflux-4bit":           "FLUX.2-klein 4B 4-bit",
		"mlx-community/flux2-klein-9b-4bit":           "FLUX.2-klein 9B 4-bit",
		"ddalcu/Krea-2-Turbo-MLX-Serve-mixed-4-8":     "Krea 2 Turbo mixed-4/8",
		"ddalcu/MOSS-Image-SFT-MLX-Serve-8bit":        "MOSS-Image SFT 8-bit",
		"ddalcu/LTX-2.5-MLX-Serve-4bit":               "LTX-Video 2.5 4-bit",
		"dgrauet/ltx-2.3-mlx-q4":                      "LTX-Video 2.3 4-bit",
		"ddalcu/Qwen4-35B-A3B-MLX-Serve-8bit":         "Qwen4 35B-A3B 8-bit",
		"mlx-community/Qwen3-TTS-12Hz-1.7B-Base-bf16": "Qwen3-TTS 1.7B Base bf16",
		"LiquidAI/LFM3-1.7B-MLX-8bit":                 "LFM3 1.7B 8-bit",
		"me/Qwen_Image_2.1_Turbo_Possum_4bit":         "Qwen-Image 2.1 Turbo Possum 4-bit",
		"qwen-image":                                  "Qwen-Image",
		"x/FLUX.2-klein-base-9B-4bit":                 "FLUX.2-klein Base 9B 4-bit",
		"x/Mage-Flow-Edit-Turbo-8bit":                 "Mage-Flow Edit Turbo 8-bit",
		"x/FLUX.1-schnell-4bit":                       "FLUX.1 schnell 4-bit",
		"x/Ming-Image-0.2-Design-8bit":                "Ming-Image 0.2 Design 8-bit",
		"ddalcu/FastH3-Omni-MLX-Serve-8bit":           "FastH3 Omni 8-bit",
		"ddalcu/MiniMax-H3-FL2VA-MLX-Serve-8bit":      "MiniMax-H3 FL2VA 8-bit",
		SoundModel:                                    "Stable Audio 3 Small SFX",
		"ddalcu/ACE-Step-1.5-XL-Turbo-MLX-Serve-4bit": "ACE-Step 1.5 XL Turbo 4-bit",
		"ACE-Music/ACE-Music-V1-Flash":                "ACE-Music V1 Flash",
		"x/MiniMax-Music-3-MLX-Serve-8bit":            "MiniMax Music 3 8-bit",
		"mlx-community/Ming-3.0-tts-0.5B-8bit":        "Ming-3.0-tts 0.5B 8-bit",
		"mlx-community/Ming-3.0-tts-0.5B-bf16":        "Ming-3.0-tts 0.5B bf16",
		"mlx-community/Qwen3-TTS-12Hz-0.6B-Base-8bit": "Qwen3-TTS 0.6B Base 8-bit",
		"ddalcu/Kokoro-82M-MLX-Serve":                 "Kokoro 82M",
		"x/Idol-MLX-Serve-8bit":                       "Idol 8-bit",
		"ddalcu/HeartMuLa-3B-MLX-Serve-8bit":          "HeartMuLa 3B 8-bit",
		"ddalcu/YuE2-3B-MLX-Serve-8bit":               "YuE2 3B 8-bit",
		"x/unknown-4bit":                              "",
		"":                                            "",
	} {
		if got := Label(id); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}
